// Package r2 keeps files in a folder on this server and in a Cloudflare R2
// bucket, or any other S3 bucket.
//
// The folder is the one the filesystem type uses, and a file in it is an
// ordinary file. A write lands in the folder first and is copied to the bucket
// in the background, so nothing waits for the internet. Only when the folder
// holds more than its limit, the files nobody used for longest make room: each
// is replaced by a pointer, a small text file with the object's name, size and
// digest. A file too large for the folder goes straight to the bucket.
//
// Reading a pointer brings the file back into a cache beside the folder's
// metadata. While the internet is down that is refused, and every file that is
// still in the folder keeps working.
package r2

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/prusa3d/prusa-connect/adapters/storage/diskstore"
	"github.com/prusa3d/prusa-connect/sdk/extension"
	"github.com/prusa3d/prusa-connect/sdk/fault"
	"github.com/prusa3d/prusa-connect/sdk/storageapi"
)

// Type is the name an operator writes in configuration.
const Type = "r2"

const (
	// stateDir is where this store keeps its own files. diskstore reserves
	// .pcl-meta, so no caller can list, read or write anything in it.
	stateDir = ".pcl-meta/.r2"
	// pointerMax is the most a pointer takes. A file up to this size is never
	// moved out, because its pointer would be no smaller.
	pointerMax = 1 << 10
	// keepFree is the disk space this store leaves to the rest of the server.
	keepFree = 256 << 20
	// fetchWait is how long opening a pointer waits for the whole file, before
	// it reads from the bucket. It stays under the 10 seconds the host gives
	// one call.
	fetchWait = 5 * time.Second

	defaultLocalMB = 512
)

//nolint:gochecknoinits // registration has to happen before main; the host reaches it through a blank import.
func init() { storageapi.Register(Type, doc(), New) }

func doc() extension.Doc {
	return extension.Doc{
		Summary: "Keeps files in a folder on this server and in a Cloudflare R2 (or other S3) bucket.",
		Description: "A write lands in the folder and is copied to the bucket in the background. When the folder " +
			"holds more than PRINTS_R2_LOCAL_MB, the files not used for longest stay only in the bucket. " +
			"The bucket comes from the environment: PRINTS_R2_ENDPOINT, PRINTS_R2_BUCKET, PRINTS_R2_KEY_ID " +
			"and PRINTS_R2_SECRET. The bucket and its key must serve nothing else, and one server at a time.",
		Version:   "0.1.0",
		Contract:  storageapi.Contract,
		Stability: extension.StabilityExperimental,
		Options: []extension.Option{
			{Key: "path", Type: extension.OptionString, Summary: "The folder, as for the filesystem type's root."},
			{Key: "name", Type: extension.OptionString, Default: "Prints", Summary: "The label a page shows."},
			{
				Key: "allowed_extensions", Type: extension.OptionList,
				Summary: "What an upload may be called. Without it, any name is taken.",
			},
		},
	}
}

// Provider implements storageapi.Provider.
type Provider struct {
	disk     *diskstore.Provider
	bucket   *bucket
	state    string // the absolute stateDir
	prefix   string // this store's own part of the bucket, "<id>/"
	maxLocal int64
	free     func() int64 // free bytes on the folder's disk
	settle   time.Duration
	log      *slog.Logger

	// mu is held while a name changes and while the names are read for a
	// clean-up, so neither sees half of the other.
	mu   sync.Mutex
	used map[string]time.Time // when a path was last opened

	fetchMu  sync.Mutex
	fetching map[string]*fetch
	// downUntil is when a bucket that did not answer is asked for a file again.
	downUntil atomic.Int64

	wake chan struct{}
	stop context.CancelFunc
	done chan struct{}
}

var (
	_ storageapi.Provider        = (*Provider)(nil)
	_ storageapi.RangeReader     = (*Provider)(nil)
	_ storageapi.Renamer         = (*Provider)(nil)
	_ storageapi.ExtensionPolicy = (*Provider)(nil)
	_ io.Closer                  = (*Provider)(nil)
)

// New builds a Provider and starts its background copy. It never waits for the
// bucket, so a server that starts while the internet is down still serves the
// folder.
//
// shortcut: one bucket for the whole server, because the storage contract
// passes no settings of a type's own. Two r2 storages share it safely, each
// under an id of its own.
func New(spec storageapi.ProviderSpec) (storageapi.Provider, error) {
	p, err := open(spec)
	if err != nil {
		return nil, err
	}

	p.start()

	return p, nil
}

func open(spec storageapi.ProviderSpec) (*Provider, error) {
	setting := map[string]string{}

	for _, name := range []string{"ENDPOINT", "BUCKET", "KEY_ID", "SECRET"} {
		if setting[name] = os.Getenv("PRINTS_R2_" + name); setting[name] == "" {
			return nil, fmt.Errorf("r2: PRINTS_R2_%s is not set in the server's environment", name)
		}
	}

	localMB := int64(defaultLocalMB)

	if text := os.Getenv("PRINTS_R2_LOCAL_MB"); text != "" {
		var err error
		if localMB, err = strconv.ParseInt(text, 10, 32); err != nil || localMB < 1 {
			return nil, fmt.Errorf("r2: PRINTS_R2_LOCAL_MB is %q, it takes a number from 1", text)
		}
	}

	disk, err := diskstore.Open(spec, "Prints")
	if err != nil {
		return nil, err
	}

	p := &Provider{
		disk:     disk,
		bucket:   newBucket(setting["ENDPOINT"], setting["BUCKET"], setting["KEY_ID"], setting["SECRET"]),
		state:    filepath.Join(disk.Root(), filepath.FromSlash(stateDir)),
		maxLocal: localMB << 20,
		settle:   time.Hour,
		log:      slog.Default().With("storage", disk.Name()),
		used:     map[string]time.Time{},
		fetching: map[string]*fetch{},
		wake:     make(chan struct{}, 1),
	}

	p.free = func() int64 {
		var at syscall.Statfs_t
		if err := syscall.Statfs(disk.Root(), &at); err != nil {
			return 0
		}

		return int64(at.Bavail) * at.Bsize
	}

	if err = os.MkdirAll(filepath.Join(p.state, "cache"), 0o750); err != nil {
		return nil, fmt.Errorf("r2: %w", err)
	}

	// What a server that was killed was still bringing back.
	left, _ := filepath.Glob(filepath.Join(p.state, "*-*"))
	for _, name := range left {
		_ = os.Remove(name)
	}

	p.prefix, err = storeID(filepath.Join(p.state, "id"))

	return p, err
}

// storeID is the name of this folder in the bucket, made once. A server on
// another folder has another id, so neither ever cleans up the other's files.
func storeID(name string) (string, error) {
	held, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		held = []byte(rand.Text())
		err = os.WriteFile(name, held, 0o600)
	}

	if err != nil {
		return "", fmt.Errorf("r2: the store's id: %w", err)
	}

	if len(held) != len(rand.Text()) {
		return "", fmt.Errorf("r2: %s is damaged", name)
	}

	return string(held) + "/", nil
}

// Close stops the background copy.
func (p *Provider) Close() error {
	if p.stop != nil {
		p.stop()
		<-p.done
	}

	return nil
}

// Sweep removes what an earlier run left behind.
func (p *Provider) Sweep(ctx context.Context) (int, error) { return p.disk.Sweep(ctx) }

func (p *Provider) Name() string                  { return p.disk.Name() }
func (p *Provider) DisplayName() string           { return p.disk.DisplayName() }
func (p *Provider) AllowedExtensions() []string   { return p.disk.AllowedExtensions() }
func (p *Provider) Capabilities() storageapi.Caps { return p.disk.Capabilities() }

// pointer is what stands in the folder for a file that is only in the bucket.
type pointer struct {
	Key    string `json:"prusa_connect_r2"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	MTime  int64  `json:"mtime"`
}

var keyForm = regexp.MustCompile(`^[A-Z2-7]{26}/[0-9A-Za-z]{26,64}$`)

func parsePointer(text []byte) *pointer {
	var at pointer
	if json.Unmarshal(text, &at) != nil || !keyForm.MatchString(at.Key) || at.Size < 0 {
		return nil
	}

	return &at
}

// pointerAt reads the pointer a listed file is, and nil for an ordinary file.
func (p *Provider) pointerAt(ctx context.Context, info storageapi.FileInfo) (*pointer, error) {
	if info.IsDir || info.Irregular || info.Size == 0 || info.Size > pointerMax {
		return nil, nil
	}

	file, err := p.disk.Open(ctx, info.Path)
	if err != nil {
		return nil, err
	}

	defer func() { _ = file.Close() }()

	text, err := io.ReadAll(io.LimitReader(file, pointerMax))
	if err != nil {
		return nil, err
	}

	return parsePointer(text), nil
}

// described is info with a pointer's own values replaced by the file's.
func (p *Provider) described(ctx context.Context, info storageapi.FileInfo) (storageapi.FileInfo, *pointer, error) {
	at, err := p.pointerAt(ctx, info)
	if at != nil {
		info.Size, info.SHA256, info.MTime = at.Size, at.SHA256, at.MTime
	}

	return info, at, err
}

func (p *Provider) List(ctx context.Context, relDir string) ([]storageapi.FileInfo, error) {
	found, err := p.disk.List(ctx, relDir)
	if err != nil {
		return nil, err
	}

	for i := range found {
		if info, _, readErr := p.described(ctx, found[i]); readErr == nil {
			found[i] = info
		}
	}

	return found, nil
}

func (p *Provider) Stat(ctx context.Context, relPath string) (storageapi.FileInfo, error) {
	info, err := p.disk.Stat(ctx, relPath)
	if err != nil {
		return info, err
	}

	info, _, err = p.described(ctx, info)

	return info, err
}

func (p *Provider) Open(ctx context.Context, relPath string) (io.ReadCloser, error) {
	return p.OpenRange(ctx, relPath, 0, -1)
}

// limited is a reader that ends early and closes what it reads from.
type limited struct {
	io.Reader
	io.Closer
}

func (p *Provider) OpenRange(ctx context.Context, relPath string, offset, length int64) (io.ReadCloser, error) {
	if offset < 0 {
		return nil, storageapi.ErrInvalidPath
	}

	clean := storageapi.CleanRelPath(relPath)

	// A file is never taken out of the folder within settle of its last use,
	// so a transfer that opens it again for every block keeps finding it.
	p.mu.Lock()
	p.used[clean] = time.Now()
	file, err := p.disk.OpenLocal(ctx, clean)
	p.mu.Unlock()

	if err != nil {
		return nil, err
	}

	info, err := file.Stat()
	if err == nil && info.Size() <= pointerMax {
		var text []byte
		if text, err = io.ReadAll(file); err == nil {
			if at := parsePointer(text); at != nil {
				_ = file.Close()

				return p.openRemote(ctx, at, offset, length)
			}
		}
	}

	if err == nil {
		_, err = file.Seek(offset, io.SeekStart)
	}

	if err != nil {
		_ = file.Close()

		return nil, err
	}

	return cut(file, length), nil
}

func cut(file io.ReadCloser, length int64) io.ReadCloser {
	if length < 0 {
		return file
	}

	return limited{Reader: io.LimitReader(file, length), Closer: file}
}

func (p *Provider) Delete(ctx context.Context, relPath string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.disk.Delete(ctx, relPath)
}

func (p *Provider) DeleteMany(ctx context.Context, relPaths []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.disk.DeleteMany(ctx, relPaths)
}

func (p *Provider) Mkdir(ctx context.Context, relPath string) error {
	return p.disk.Mkdir(ctx, relPath)
}

func (p *Provider) Rename(ctx context.Context, from, to string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.disk.Rename(ctx, from, to)
}

// Create starts a write. The bytes go to an unnamed file first, because how
// long the file is shows only at the end: a file over half the folder's limit,
// or one the disk has no room for, goes on to the bucket from there.
func (p *Provider) Create(ctx context.Context, relPath string) (storageapi.Writer, error) {
	out, err := p.disk.Create(ctx, relPath)
	if err != nil {
		return nil, err
	}

	spool, err := os.CreateTemp(p.state, "spool-")
	if err != nil {
		_ = out.Abort(ctx)

		return nil, err
	}

	// Without a name the disk gives the space back however this ends.
	if err = os.Remove(spool.Name()); err != nil {
		_ = spool.Close()
		_ = out.Abort(ctx)

		return nil, err
	}

	// The call this runs in is over before the first byte arrives.
	sending, cancel := context.WithCancel(context.WithoutCancel(ctx))

	return &writer{
		store: p, out: out, spool: spool, digest: storageapi.NewDigest(), ctx: sending, cancel: cancel,
	}, nil
}

// writer is one file being written.
type writer struct {
	store  *Provider
	out    storageapi.Writer // what gets the name in the folder: the file, or its pointer
	spool  *os.File
	size   int64
	digest hash.Hash
	ctx    context.Context //nolint:containedctx // Write takes none, and Abort has to end an upload.
	cancel context.CancelFunc

	remote   *upload
	part     []byte
	finished bool
}

func (w *writer) Write(data []byte) (int, error) {
	if w.finished {
		return 0, storageapi.ErrWriteClosed
	}

	// The folder needs room for the spool and for the file made of it.
	length := w.size + int64(len(data))
	if w.remote == nil && (length > w.store.maxLocal/2 || w.store.free() < keepFree+length+int64(len(data))) {
		if err := w.goRemote(); err != nil {
			return 0, err
		}
	}

	var err error
	if w.remote != nil {
		err = w.send(data)
	} else {
		_, err = w.spool.Write(data)
	}

	if err != nil {
		return 0, err
	}

	_, _ = w.digest.Write(data) // a hash never fails
	w.size = length

	return len(data), nil
}

// goRemote starts an upload with what the spool holds, and drops the spool.
func (w *writer) goRemote() error {
	up, err := w.store.bucket.begin(w.ctx, w.store.prefix+rand.Text())
	if err != nil {
		return unreachable("This file is too large for the server's disk, and Cloudflare can't be reached", err)
	}

	w.remote, w.part = up, make([]byte, 0, partSize)

	if _, err = w.spool.Seek(0, io.SeekStart); err != nil {
		return err
	}

	if _, err = io.Copy(sender{w}, w.spool); err != nil {
		return err
	}

	return w.spool.Truncate(0)
}

// sender lets io.Copy fill the parts.
type sender struct{ w *writer }

func (s sender) Write(data []byte) (int, error) { return len(data), s.w.send(data) }

func (w *writer) send(data []byte) error {
	for len(data) > 0 {
		taken := min(len(data), partSize-len(w.part))
		w.part, data = append(w.part, data[:taken]...), data[taken:]

		if len(w.part) == partSize {
			if err := w.flush(); err != nil {
				return err
			}
		}
	}

	return nil
}

func (w *writer) flush() error {
	if err := w.remote.part(w.ctx, w.part); err != nil {
		return unreachable("The upload to Cloudflare broke off", err)
	}

	w.part = w.part[:0]

	return nil
}

func (w *writer) Commit(ctx context.Context) (storageapi.WriteResult, error) {
	if w.finished {
		return storageapi.WriteResult{}, storageapi.ErrWriteClosed
	}

	if err := ctx.Err(); err != nil {
		return storageapi.WriteResult{}, err
	}

	sum := storageapi.Sum(w.digest)

	if err := w.fill(sum); err != nil {
		return storageapi.WriteResult{}, err
	}

	w.store.mu.Lock()
	result, err := w.out.Commit(ctx)
	w.store.mu.Unlock()

	if err != nil {
		return storageapi.WriteResult{}, err
	}

	w.end()
	w.store.poke()

	result.Size, result.SHA256 = w.size, sum

	return result, nil
}

// fill gives the name in the folder its content: the file from the spool, or
// the pointer to a finished upload.
func (w *writer) fill(sum string) error {
	if w.remote == nil {
		if _, err := w.spool.Seek(0, io.SeekStart); err != nil {
			return err
		}

		if w.size <= pointerMax {
			text, err := io.ReadAll(w.spool)
			if err != nil {
				return err
			}

			// Taken as a file, it would read as another object of the bucket.
			if parsePointer(text) != nil {
				return fmt.Errorf("%w: the content is a pointer of this storage", storageapi.ErrInvalidPath)
			}

			_, err = w.out.Write(text)

			return err
		}

		_, err := io.Copy(w.out, w.spool)

		return err
	}

	if len(w.part) > 0 {
		if err := w.flush(); err != nil {
			return err
		}
	}

	if err := w.remote.finish(w.ctx); err != nil {
		return unreachable("The upload to Cloudflare could not be finished", err)
	}

	text, err := json.Marshal(pointer{Key: w.remote.key, Size: w.size, SHA256: sum, MTime: time.Now().Unix()})
	if err != nil {
		return err
	}

	_, err = w.out.Write(text)

	return err
}

func (w *writer) end() {
	w.finished = true
	w.cancel()
	_ = w.spool.Close()
	w.part = nil
}

func (w *writer) Abort(ctx context.Context) error {
	if w.finished {
		return nil
	}

	w.end()

	if w.remote != nil {
		// Not worth the caller's wait. R2 drops an unfinished upload by itself.
		go func() { _ = w.remote.abort(context.WithoutCancel(ctx)) }()
	}

	return w.out.Abort(ctx)
}

// unreachable is what a person reads when a file needs the bucket and the
// bucket does not answer. The code is one the host does not count against the
// storage: counted, a few of these would close the storage for 30 seconds,
// with every file in the folder that needs no internet.
func unreachable(said string, cause error) error {
	return fault.StorageNotReadable.New(said + ". Check the internet connection and try again.").Wrap(cause)
}
