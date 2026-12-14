package echo

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// The device reports its whole file tree to POST /files after every change.
// The session keeps the last report and answers Storages and List from it
// without asking the device.

// machineNotFound is the word a listing of a path the device holds nothing at
// is refused with.
const machineNotFound = "NOT_FOUND"

// wireTree is the device's whole file tree. Devices depend on the field names.
type wireTree struct {
	Storages []wireStorage `json:"storages"`
}

// wireStorage is one storage and every file on it. FreeSpace is absent for a
// device that does not know it.
type wireStorage struct {
	Name      string     `json:"name"`
	Type      string     `json:"type,omitempty"`
	FreeSpace *int64     `json:"free_space,omitempty"`
	ReadOnly  bool       `json:"read_only,omitempty"`
	Files     []wireFile `json:"files"`
}

// wireFile is one file. Modified is seconds since the Unix epoch, zero for a
// device with no clock.
type wireFile struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified,omitempty"`
}

// heldStorage is one storage of the last report, in the SDK's shape.
type heldStorage struct {
	storage connectorapi.Storage
	files   []connectorapi.File
}

// errTreeUnreadable reports a tree with a name no path can carry, or a length
// below zero.
var errTreeUnreadable = errors.New("echo: the file tree names something no path can carry")

// handleFiles takes the device's whole file tree and replaces the one held.
func (d *Driver) handleFiles(w http.ResponseWriter, r *http.Request) {
	session, ok := d.lookup(w, r)
	if !ok {
		return
	}

	var reported wireTree
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&reported); err != nil {
		http.Error(w, "the file tree is not readable", http.StatusBadRequest)

		return
	}

	tree, err := heldTree(reported)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	session.mu.Lock()
	session.tree = tree
	session.mu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

// heldTree checks a reported tree and turns it into the shape the session
// answers with. A name is one path segment, so a storage holds no folders, and
// a name appears once on its storage.
func heldTree(reported wireTree) ([]heldStorage, error) {
	tree := make([]heldStorage, 0, len(reported.Storages))
	seen := make(map[string]bool, len(reported.Storages))

	for _, one := range reported.Storages {
		if !isSegment(one.Name) || seen[one.Name] {
			return nil, errTreeUnreadable
		}

		seen[one.Name] = true

		held := heldStorage{
			storage: connectorapi.Storage{
				Mountpoint: "/" + one.Name, Name: one.Name, Type: one.Type, ReadOnly: one.ReadOnly,
			},
			files: make([]connectorapi.File, 0, len(one.Files)),
		}

		if one.FreeSpace != nil {
			if *one.FreeSpace < 0 {
				return nil, errTreeUnreadable
			}

			held.storage.FreeSpace, held.storage.FreeSpaceKnown = *one.FreeSpace, true
		}

		named := make(map[string]bool, len(one.Files))

		for _, file := range one.Files {
			if !isSegment(file.Name) || file.Size < 0 || named[file.Name] {
				return nil, errTreeUnreadable
			}

			named[file.Name] = true

			held.files = append(held.files, connectorapi.File{
				Path: one.Name + "/" + file.Name, Name: file.Name,
				Size: file.Size, Modified: file.Modified, ReadOnly: one.ReadOnly,
			})
		}

		tree = append(tree, held)
	}

	return tree, nil
}

// isSegment reports whether name is one path segment that stays where it is.
func isSegment(name string) bool {
	return name != "" && name != "." && !connectorapi.PathEscapes(name) && !strings.Contains(name, "/")
}

// Storages is what the device last reported, and an empty slice before its
// first report.
func (s *Session) Storages(_ context.Context) ([]connectorapi.Storage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]connectorapi.Storage, 0, len(s.tree))
	for _, held := range s.tree {
		out = append(out, held.storage)
	}

	return out, nil
}

// List answers one path from the tree the device last reported.
func (s *Session) List(_ context.Context, path string) (connectorapi.Listing, error) {
	if refusal := connectorapi.RefusePathEscape(path); refusal != nil {
		return connectorapi.Listing{}, refusal
	}

	path = strings.Trim(path, "/")

	s.mu.Lock()
	defer s.mu.Unlock()

	if path == "" {
		root := connectorapi.Listing{
			Directory: connectorapi.File{Folder: true},
			Entries:   make([]connectorapi.File, 0, len(s.tree)),
		}

		for _, held := range s.tree {
			root.Entries = append(root.Entries, folderOf(held.storage))
		}

		return root, nil
	}

	storage, name, _ := strings.Cut(path, "/")

	held, ok := s.storageNamed(storage)
	if !ok {
		return connectorapi.Listing{}, notFound(path)
	}

	if name == "" {
		return connectorapi.Listing{Directory: folderOf(held.storage), Entries: slices.Clone(held.files)}, nil
	}

	if file, found := fileNamed(held, name); found {
		return connectorapi.Listing{Directory: file}, nil
	}

	return connectorapi.Listing{}, notFound(path)
}

// storageNamed is one storage of the last report. The caller holds mu.
func (s *Session) storageNamed(name string) (heldStorage, bool) {
	for _, held := range s.tree {
		if held.storage.Name == name {
			return held, true
		}
	}

	return heldStorage{}, false
}

// heldFile is the file the device last reported at path. The caller holds no
// lock.
func (s *Session) heldFile(path string) (connectorapi.File, bool) {
	storage, name, _ := strings.Cut(path, "/")

	s.mu.Lock()
	defer s.mu.Unlock()

	held, ok := s.storageNamed(storage)
	if !ok {
		return connectorapi.File{}, false
	}

	return fileNamed(held, name)
}

func fileNamed(held heldStorage, name string) (connectorapi.File, bool) {
	for _, file := range held.files {
		if file.Name == name {
			return file, true
		}
	}

	return connectorapi.File{}, false
}

// folderOf is a storage as an entry of the root.
func folderOf(storage connectorapi.Storage) connectorapi.File {
	return connectorapi.File{Path: storage.Name, Name: storage.Name, Folder: true, ReadOnly: storage.ReadOnly}
}

func notFound(path string) error {
	const said = "the device holds nothing at that path"

	return connectorapi.ListingRefused.
		New(said).
		With(
			fault.StringParam("path", path),
			fault.StringParam("machine_reason", machineNotFound),
			fault.StringParam("reason", said),
		).
		Wrap(errors.Join(connectorapi.ErrListingRefused, connectorapi.ErrNothingAtPath))
}

// DeleteFile removes one file. The device reports its tree before it answers,
// so a listing after this call no longer holds the file.
func (s *Session) DeleteFile(ctx context.Context, path string) error {
	if refusal := connectorapi.RefusePathEscape(path); refusal != nil {
		return refusal
	}

	answer, err := s.ask(ctx, connectorapi.Command{Verb: VerbDeleteFile, Args: map[string]string{"path": path}})
	if err != nil {
		return err
	}

	if answer.result.OK {
		return nil
	}

	return connectorapi.FileChangeRefused.
		New("the device refused that change to its storage").
		With(
			fault.StringParam("path", path),
			fault.StringParam("machine_reason", answer.result.MachineReason),
			fault.StringParam("reason", answer.reason),
		).
		Wrap(connectorapi.ErrFileChangeRefused)
}

// CreateFolder is refused: a storage of this dialect holds no folders.
func (s *Session) CreateFolder(_ context.Context, _ string) error {
	return noFolders(connectorapi.VerbCreateFolder)
}

// DeleteFolder is refused for the reason CreateFolder gives.
func (s *Session) DeleteFolder(_ context.Context, _ string) error {
	return noFolders(connectorapi.VerbDeleteFolder)
}

func noFolders(verb connectorapi.Capability) error {
	return connectorapi.CapabilityNotSupported.
		New("the printer does not have that capability").
		With(fault.StringParam("verb", verb.String())).
		Wrap(connectorapi.ErrNoFileManager)
}
