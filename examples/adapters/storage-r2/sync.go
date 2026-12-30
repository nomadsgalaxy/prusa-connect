package r2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/storageapi"
)

const (
	passEvery  = time.Minute
	cleanEvery = time.Hour
	// askAgain is how long a bucket that did not answer is not asked for a file.
	askAgain = 15 * time.Second

	onlyThere = "This file is stored only in Cloudflare, and Cloudflare can't be reached"
)

// start runs the background copy until Close.
func (p *Provider) start() {
	ctx, stop := context.WithCancel(context.Background())
	p.stop, p.done = stop, make(chan struct{})

	go func() {
		defer close(p.done)

		var (
			held    map[string]bool // the objects known to be in the bucket
			cleaned time.Time
			down    bool
		)

		for ctx.Err() == nil {
			var err error

			if held == nil || time.Since(cleaned) > cleanEvery {
				if held, err = p.clean(ctx); err == nil {
					cleaned = time.Now()
				}
			}

			if err == nil {
				err = p.pass(ctx, held)
			}

			// Said once when it starts and once when it is over.
			if err != nil && !down && ctx.Err() == nil {
				p.log.Warn("files wait to be copied to the bucket", "error", err.Error())
			} else if err == nil && down {
				p.log.Info("the bucket is reachable again and holds every file")
			}

			down = err != nil

			select {
			case <-ctx.Done():
			case <-p.wake:
			case <-time.After(passEvery):
			}
		}
	}()
}

// poke starts the next pass now.
func (p *Provider) poke() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// entry is one file of the folder. at is nil when the file itself is there.
type entry struct {
	storageapi.FileInfo

	at *pointer
}

// walk reads every name in the folder. The caller holds mu, so no file moves
// from a folder still to be read into one that was read already.
func (p *Provider) walk(ctx context.Context, dir string) ([]entry, error) {
	found, err := p.disk.List(ctx, dir)
	if err != nil {
		return nil, fmt.Errorf("list %q: %w", dir, err)
	}

	var all []entry

	for _, info := range found {
		if info.IsDir {
			inside, err := p.walk(ctx, info.Path)
			if err != nil {
				return nil, err
			}

			all = append(all, inside...)

			continue
		}

		info, at, err := p.described(ctx, info)
		if err != nil {
			return nil, err
		}

		all = append(all, entry{FileInfo: info, at: at})
	}

	return all, nil
}

func (p *Provider) names(ctx context.Context) ([]entry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.walk(ctx, "")
}

// key is where a file of the folder goes in the bucket. The digest names it,
// so a file that was renamed or sent twice is not uploaded again.
func (p *Provider) key(file entry) string { return p.prefix + file.SHA256 }

// clean deletes the objects no name in the folder leads to, and answers what
// is left. It is the only thing that deletes from the bucket. An object younger
// than settle stays, because its name may be about to be written.
func (p *Provider) clean(ctx context.Context) (map[string]bool, error) {
	objects, err := p.bucket.list(ctx, p.prefix)
	if err != nil {
		return nil, err
	}

	files, err := p.names(ctx)
	if err != nil {
		return nil, err
	}

	wanted := map[string]bool{}

	for _, file := range files {
		if file.at != nil {
			wanted[file.at.Key] = true
		} else {
			wanted[p.key(file)] = true
		}
	}

	// A file somebody deleted does not live on in the cache either.
	cached, err := os.ReadDir(filepath.Join(p.state, "cache"))
	if err != nil {
		return nil, err
	}

	for _, item := range cached {
		if !wanted[p.prefix+item.Name()] {
			_ = os.Remove(filepath.Join(p.state, "cache", item.Name()))
		}
	}

	held := map[string]bool{}

	for _, object := range objects {
		if wanted[object.Key] || time.Since(object.LastModified) < p.settle {
			held[object.Key] = true
		} else if err = p.bucket.remove(ctx, object.Key); err != nil {
			return nil, err
		}
	}

	return held, nil
}

// pass copies what the bucket does not hold yet, and then makes room.
func (p *Provider) pass(ctx context.Context, held map[string]bool) error {
	files, err := p.names(ctx)
	if err != nil {
		return err
	}

	// A file without a digest was put there by hand, and stays in the folder.
	// A temporary copy is gone in minutes.
	files = slices.DeleteFunc(files, func(file entry) bool {
		return file.at != nil || file.SHA256 == "" || file.Size <= pointerMax ||
			strings.HasPrefix(file.Path, ".pcl-incoming/")
	})

	var failed error

	for _, file := range files {
		if held[p.key(file)] {
			continue
		}

		stored, err := p.copyUp(ctx, file)
		if err != nil {
			// Offline, each of the others would only wait for the same answer.
			failed = err

			break
		}

		if stored {
			held[p.key(file)] = true
		}
	}

	return errors.Join(failed, p.makeRoom(ctx, files, held))
}

// copyUp uploads one file, and answers false for one that is no longer the
// file the walk saw.
func (p *Provider) copyUp(ctx context.Context, file entry) (bool, error) {
	body, err := p.disk.Open(ctx, file.Path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	defer func() { _ = body.Close() }()

	// Read again, so a file replaced since the walk is not stored under the
	// digest of the one before it.
	digest := storageapi.NewDigest()
	size, err := io.Copy(digest, body)

	if err != nil || storageapi.Sum(digest) != file.SHA256 {
		return false, err
	}

	if _, err = body.(io.Seeker).Seek(0, io.SeekStart); err != nil {
		return false, err
	}

	err = p.bucket.put(ctx, p.key(file), body, size)

	return err == nil, err
}

// makeRoom takes files out of the cache and then out of the folder, the ones
// not used for longest first, until both are inside the limit. A file used
// within settle stays, and so does one the bucket does not hold.
func (p *Provider) makeRoom(ctx context.Context, files []entry, held map[string]bool) error {
	cached, err := os.ReadDir(filepath.Join(p.state, "cache"))
	if err != nil {
		return err
	}

	total := int64(0)
	for _, file := range files {
		total += file.Size
	}

	type aged struct {
		name string
		size int64
		used time.Time
	}

	old := make([]aged, 0, len(cached))

	for _, item := range cached {
		if info, infoErr := item.Info(); infoErr == nil {
			old = append(old, aged{name: item.Name(), size: info.Size(), used: info.ModTime()})
			total += info.Size()
		}
	}

	slices.SortFunc(old, func(a, b aged) int { return a.used.Compare(b.used) })

	for _, item := range old {
		if total <= p.maxLocal || time.Since(item.used) < p.settle {
			break
		}

		if err = os.Remove(filepath.Join(p.state, "cache", item.name)); err != nil {
			return err
		}

		total -= item.size
	}

	slices.SortFunc(files, func(a, b entry) int { return p.lastUse(a).Compare(p.lastUse(b)) })

	for _, file := range files {
		if total <= p.maxLocal || time.Since(p.lastUse(file)) < p.settle {
			break
		}

		if !held[p.key(file)] {
			continue
		}

		// The only copy left is about to be the one in the bucket, so ask.
		if size, err := p.bucket.size(ctx, p.key(file)); err != nil || size != file.Size {
			delete(held, p.key(file))

			return errors.Join(err, fmt.Errorf("r2: %d of %d bytes are in the bucket", size, file.Size))
		}

		if err = p.moveOut(ctx, file); err != nil {
			return err
		}

		total -= file.Size
	}

	return nil
}

func (p *Provider) lastUse(file entry) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()

	if used, ok := p.used[file.Path]; ok {
		return used
	}

	return time.Unix(file.MTime, 0)
}

// moveOut replaces one file with its pointer, unless it changed or somebody
// opened it since.
func (p *Provider) moveOut(ctx context.Context, file entry) error {
	text, err := json.Marshal(pointer{Key: p.key(file), Size: file.Size, SHA256: file.SHA256, MTime: file.MTime})
	if err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	now, err := p.disk.Stat(ctx, file.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil || now.SHA256 != file.SHA256 || time.Since(p.used[file.Path]) < p.settle {
		return err
	}

	delete(p.used, file.Path)

	_, err = storageapi.Save(ctx, p.disk, file.Path, strings.NewReader(string(text)))

	return err
}

var errBroken = errors.New("r2: the object is not the file that was stored")

// fetch is one file on its way back. done is closed when it is over.
type fetch struct {
	done chan struct{}
	err  error
}

// openRemote reads a file that is only in the bucket: from the cache, after a
// short wait for it, or else from the bucket itself.
func (p *Provider) openRemote(ctx context.Context, at *pointer, offset, length int64) (io.ReadCloser, error) {
	if offset >= at.Size || length == 0 {
		return io.NopCloser(strings.NewReader("")), nil
	}

	name := filepath.Join(p.state, "cache", filepath.Base(at.Key))

	if file := fromCache(name, offset); file != nil {
		return cut(file, length), nil
	}

	// The host lets a few calls into a storage at once. Without this, a page of
	// old files would hold all of them while each waits for the same answer.
	if until := p.downUntil.Load(); time.Now().UnixNano() < until {
		return nil, unreachable(onlyThere, errors.New("r2: it did not answer a moment ago"))
	}

	if at.Size <= p.maxLocal/2 && p.free() > keepFree+at.Size {
		running := p.fetch(at, name)

		select {
		case <-running.done:
			if file := fromCache(name, offset); file != nil {
				return cut(file, length), nil
			}

			// It was tried three times already, and a caller waits 5 seconds or
			// so. Bytes that failed their checksum must not be read either.
			if running.err != nil {
				return nil, p.refused(running.err)
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(fetchWait):
		}
	}

	// Under what is left of the host's 10 seconds for this call.
	opening, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	body, err := p.bucket.get(opening, at.Key, offset, length)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		return nil, p.refused(err)
	}

	return body, nil
}

// refused is the error of an open that failed. A bucket that did not answer is
// left alone for a while. The other two are about this one file.
func (p *Provider) refused(err error) error {
	switch {
	case errors.Is(err, errGone):
		return fmt.Errorf("the bucket lost the file: %w", os.ErrNotExist)
	case errors.Is(err, errBroken):
		return err
	}

	p.downUntil.Store(time.Now().Add(askAgain).UnixNano())

	return unreachable(onlyThere, err)
}

func fromCache(name string, offset int64) io.ReadCloser {
	file, err := os.Open(name)
	if err != nil {
		return nil
	}

	if _, err = file.Seek(offset, io.SeekStart); err != nil {
		_ = file.Close()

		return nil
	}

	now := time.Now()
	_ = os.Chtimes(name, now, now) // when it was used, for makeRoom

	return file
}

// fetch brings one file into the cache, once however many ask for it.
func (p *Provider) fetch(at *pointer, name string) *fetch {
	p.fetchMu.Lock()
	defer p.fetchMu.Unlock()

	if running, ok := p.fetching[at.Key]; ok {
		return running
	}

	mine := &fetch{done: make(chan struct{})}
	p.fetching[at.Key] = mine

	go func() {
		if mine.err = p.bringBack(at, name); mine.err != nil {
			p.log.Warn("a file could not be brought back from the bucket", "error", mine.err.Error())
		}

		p.fetchMu.Lock()
		delete(p.fetching, at.Key)
		p.fetchMu.Unlock()

		close(mine.done)
	}()

	return mine
}

func (p *Provider) bringBack(at *pointer, name string) error {
	body, err := p.bucket.get(context.Background(), at.Key, 0, -1)
	if err != nil {
		return err
	}

	defer func() { _ = body.Close() }()

	part, err := os.CreateTemp(p.state, "fetch-")
	if err != nil {
		return err
	}

	defer func() { _ = os.Remove(part.Name()) }() // gone already when it was renamed

	digest := storageapi.NewDigest()
	_, err = io.Copy(io.MultiWriter(part, digest), body)

	if err = errors.Join(err, part.Close()); err != nil {
		return err
	}

	if storageapi.Sum(digest) != at.SHA256 {
		return errBroken
	}

	return os.Rename(part.Name(), name)
}
