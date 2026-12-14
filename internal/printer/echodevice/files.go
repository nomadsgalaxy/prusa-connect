package echodevice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The one storage, as the server lists it. A file lands directly on it, and
// it holds no folders.
const (
	storageName = "memory"
	storageType = "MEMORY"
	// defaultCapacity is the storage's size when the configuration names none.
	defaultCapacity = 64 << 20
	// maxFiles bounds the files on the storage, empty ones too, so the tree the
	// device reports stays well under the connector's bound on a request.
	maxFiles = 1024
	// transferBudget bounds one fetch of a file. It is long enough for a full
	// storage over a slow link.
	transferBudget = 15 * time.Minute
)

// The device's words for a file it did not take. The server passes each one on
// unchanged as the refusal's machine reason.
const (
	machineNoSpace    = "NO_SPACE"
	machineFileExists = "FILE_EXISTS"
	machineNotFound   = "NOT_FOUND"
	machineBusy       = "BUSY"
	machineBadRequest = "BAD_REQUEST"
	machineIncomplete = "INCOMPLETE"
)

// errIncomplete reports a fetch that ended with more or fewer bytes than the
// upload named.
var errIncomplete = errors.New("echodevice: the file did not arrive whole")

// storage is the device's one storage, held in memory. It keeps the name, the
// size and the time of each file and never its bytes, so a full storage costs
// a few rows.
type storage struct {
	capacity int64
	maxFiles int

	mu    sync.Mutex
	files map[string]storedFile
	used  int64
}

type storedFile struct {
	size int64
	// modified is seconds since the Unix epoch.
	modified int64
}

func newStorage(capacity int64) *storage {
	return &storage{capacity: capacity, maxFiles: maxFiles, files: map[string]storedFile{}}
}

// nameOf is the file name a path addresses on this storage. It reports false
// for a path on another storage or inside a folder.
func nameOf(path string) (string, bool) {
	on, name, cut := strings.Cut(strings.Trim(path, "/"), "/")
	if !cut || on != storageName || name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return "", false
	}

	return name, true
}

// admit says whether a file of size may land under name, and the device's
// words for why not.
func (s *storage) admit(name string, size int64) (string, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, held := s.files[name]; held {
		return machineFileExists, "a file of that name is already on the storage", false
	}

	if len(s.files) >= s.maxFiles {
		return machineNoSpace, fmt.Sprintf("the storage holds %d files, the most it takes", len(s.files)), false
	}

	if free := s.capacity - s.used; size > free {
		return machineNoSpace, fmt.Sprintf("the file needs %d bytes and the storage has %d free", size, free), false
	}

	return "", "", true
}

// keep records a file that arrived whole.
func (s *storage) keep(name string, size, modified int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.used += size - s.files[name].size
	s.files[name] = storedFile{size: size, modified: modified}
}

// remove forgets one file and reports whether there was one.
func (s *storage) remove(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, held := s.files[name]
	if !held {
		return false
	}

	s.used -= file.size
	delete(s.files, name)

	return true
}

// wireTree is the whole file tree, as the echo dialect reports it.
type wireTree struct {
	Storages []wireStorage `json:"storages"`
}

type wireStorage struct {
	Name      string     `json:"name"`
	Type      string     `json:"type"`
	FreeSpace int64      `json:"free_space"`
	Files     []wireFile `json:"files"`
}

type wireFile struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

// tree is the storage as the server lists it, sorted by name.
func (s *storage) tree() wireTree {
	s.mu.Lock()
	defer s.mu.Unlock()

	files := make([]wireFile, 0, len(s.files))
	for name, file := range s.files {
		files = append(files, wireFile{Name: name, Size: file.size, Modified: file.modified})
	}

	slices.SortFunc(files, func(a, b wireFile) int { return strings.Compare(a.Name, b.Name) })

	return wireTree{Storages: []wireStorage{{
		Name: storageName, Type: storageType, FreeSpace: s.capacity - s.used, Files: files,
	}}}
}

// receiveFiles takes one upload at a time from the command poll until the
// context ends.
func (d *Device) receiveFiles(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case command := <-d.incoming:
			d.answer(ctx, d.receive(ctx, command))
		}
	}
}

// receive takes one file. It refuses before it fetches a byte when the file
// cannot land, and it keeps the file only when every byte arrived. The tree
// goes up before the answer, so the server finds the file when it looks.
func (d *Device) receive(ctx context.Context, command wireCommand) wireResult {
	name, ok := nameOf(command.Args["path"])
	if !ok {
		return declined(command.ID, machineNotFound,
			"the device has one storage, "+storageName+", and no folders on it")
	}

	size, err := strconv.ParseInt(command.Args["size"], 10, 64)
	upload := command.Args["upload"]

	if err != nil || size < 0 || upload == "" {
		return declined(command.ID, machineBadRequest, "the upload names no size or no file to fetch")
	}

	if machine, reason, fits := d.files.admit(name, size); !fits {
		return declined(command.ID, machine, reason)
	}

	got, err := d.fetch(ctx, upload, size)
	if err != nil {
		return declined(command.ID, machineIncomplete,
			fmt.Sprintf("the file stopped after %d of %d bytes", got, size))
	}

	d.files.keep(name, size, time.Now().Unix())
	d.reportFiles(ctx)

	return wireResult{ID: command.ID, OK: true}
}

// fetch reads the bytes of one upload, counts them and drops them. It reads
// one byte past size, so a longer file is caught too.
func (d *Device) fetch(ctx context.Context, upload string, size int64) (int64, error) {
	fetching, cancel := context.WithTimeout(ctx, transferBudget)
	defer cancel()

	target := d.deviceURL("/content") + "&upload=" + url.QueryEscape(upload)

	request, err := http.NewRequestWithContext(fetching, http.MethodGet, target, nil)
	if err != nil {
		return 0, fmt.Errorf("echodevice: build the fetch of %s: %w", upload, err)
	}

	response, err := d.fetcher.Do(request)
	if err != nil {
		return 0, fmt.Errorf("echodevice: fetch %s: %w", upload, err)
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("%w: the server answered %s", errIncomplete, response.Status)
	}

	got, err := io.Copy(io.Discard, io.LimitReader(response.Body, size+1))
	if err != nil {
		return got, fmt.Errorf("echodevice: read %s: %w", upload, err)
	}

	if got != size {
		return got, errIncomplete
	}

	return got, nil
}

// remove deletes one file and reports the tree before it answers.
func (d *Device) remove(ctx context.Context, command wireCommand) wireResult {
	name, ok := nameOf(command.Args["path"])
	if !ok || !d.files.remove(name) {
		return declined(command.ID, machineNotFound, "the storage holds no file at that path")
	}

	d.reportFiles(ctx)

	return wireResult{ID: command.ID, OK: true}
}

// reportFiles posts the whole file tree and reports whether the server took
// it. The echo dialect answers a tree it took with 204 No Content.
func (d *Device) reportFiles(ctx context.Context) bool {
	d.reporting.Lock()
	defer d.reporting.Unlock()

	body, err := json.Marshal(d.files.tree())
	if err != nil {
		return false
	}

	status, err := d.call(ctx, http.MethodPost, d.deviceURL("/files"), body, nil, callBudget)

	return err == nil && status == http.StatusNoContent
}

// declined is a command this device did not carry out, with its reasons.
func declined(id uint64, machine, reason string) wireResult {
	return wireResult{ID: id, MachineReason: machine, Reason: reason}
}
