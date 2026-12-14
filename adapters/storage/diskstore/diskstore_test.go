package diskstore_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/adapters/storage/diskstore"
	"github.com/prusa3d/prusa-connect/sdk/storageapi"
	"github.com/prusa3d/prusa-connect/sdk/storageapi/storageapitest"
)

// The implementation carries no registered name, so a suite over it names its
// own: what is under test is the store and not what an adapter calls it.
const (
	testType  = "diskstore"
	testLabel = "Disk store"
)

func open(t *testing.T, root string) *diskstore.Provider {
	t.Helper()

	p, err := diskstore.Open(storageapi.ProviderSpec{
		ID:                "local",
		Type:              testType,
		Path:              root,
		AllowedExtensions: storageapi.DefaultAllowedExtensions,
	}, testLabel)
	require.NoError(t, err)

	return p
}

// sweep runs the store's sweep as the host does after building it, and returns
// how many leftovers it removed.
func sweep(t *testing.T, p *diskstore.Provider) int {
	t.Helper()

	removed, err := p.Sweep(t.Context())
	require.NoError(t, err)

	return removed
}

// The published suite every storage provider is held to, ours included.
func TestProviderContract(t *testing.T) {
	storageapitest.RunProviderContract(t, func(t *testing.T) storageapitest.Subject {
		root := t.TempDir()

		return storageapitest.Subject{Provider: open(t, root), Root: root}
	})
}

// An earlier design decision: nothing on the path holds a share of the object. The suite
// streams half a gigabyte through Save and back out through Open in a second
// process whose live heap is bounded well under it, so a provider that buffers
// is killed rather than merely slow.
func TestNothingScalesWithFileSize(t *testing.T) {
	storageapitest.RunStreaming(t, func(t *testing.T) storageapitest.Subject {
		root := t.TempDir()

		return storageapitest.Subject{Provider: open(t, root), Root: root}
	})
}

// A spec with no path names no directory to keep objects in, and a provider
// that defaulted it would put an operator's uploads in the working directory.
func TestASpecWithNoPathIsRejected(t *testing.T) {
	t.Parallel()

	_, err := diskstore.Open(storageapi.ProviderSpec{ID: "local", Type: testType}, testLabel)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "spec.Path")
}

// The store is created when it is not there, parents included, because an
// operator names a directory under a volume rather than one that exists.
func TestTheStoreIsCreatedWithItsParents(t *testing.T) {
	t.Parallel()

	root := filepath.Join(t.TempDir(), "a", "b", "c")
	p := open(t, root)

	assert.Equal(t, root, p.Root())

	info, err := os.Stat(root)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

// The spec's own label wins over the adapter's default, so two disk-backed
// stores are told apart in the UI.
func TestTheSpecNamesTheLabel(t *testing.T) {
	t.Parallel()

	p, err := diskstore.Open(storageapi.ProviderSpec{
		ID: "usb", Type: testType, Name: "USB stick", Path: t.TempDir(),
	}, testLabel)
	require.NoError(t, err)

	assert.Equal(t, "usb", p.Name())
	assert.Equal(t, "USB stick", p.DisplayName())
}

// A store whose directory is replaced under the running server leads somewhere
// the provider was not built on, and every operation refuses rather than
// serving the new one. An operator remounting a volume is the case.
//
// The original is moved aside rather than deleted, so the replacement cannot be
// handed the inode the original had. Deleting it first is not a test of this:
// ADR-20260825-smx's escape table records identity as device and inode, and on the
// container filesystem `make test-race` runs in, a directory removed and
// remade at the same path came back with the inode it had before (2552450 both
// times, measured), so os.SameFile reported the replacement as the original and
// List returned the new directory's empty contents. Renaming leaves the
// original inode in use and the replacement gets the next one.
func TestAReplacedStoreIsRefused(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	root := filepath.Join(parent, "store")
	p := open(t, root)

	_, err := storageapi.Save(t.Context(), p, "a.gcode", strings.NewReader("x"))
	require.NoError(t, err)

	require.NoError(t, os.Rename(root, filepath.Join(parent, "unmounted")))
	require.NoError(t, os.Mkdir(root, 0o750))

	_, err = p.Stat(t.Context(), "a.gcode")
	require.Error(t, err)

	_, err = p.List(t.Context(), "")
	require.Error(t, err)
}

// An empty allowlist permits anything, which is what an operator gets by
// leaving the key out. The default list is applied by the host, not invented
// here.
func TestAnEmptyAllowlistPermitsAnything(t *testing.T) {
	t.Parallel()

	p, err := diskstore.Open(storageapi.ProviderSpec{ID: "local", Type: testType, Path: t.TempDir()},
		testLabel)
	require.NoError(t, err)

	_, err = storageapi.Save(t.Context(), p, "script.sh", strings.NewReader("echo hi"))
	require.NoError(t, err)
}

// A file already sitting where a component of the store path goes is an
// operator's mistake and has to be reported at construction, not on the first
// upload.
func TestAFileInThePathIsReportedAtConstruction(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	blocked := filepath.Join(parent, "occupied")
	require.NoError(t, os.WriteFile(blocked, []byte("not a directory"), 0o600))

	_, err := diskstore.Open(storageapi.ProviderSpec{
		ID: "local", Type: testType, Path: filepath.Join(blocked, "store"),
	}, testLabel)
	require.Error(t, err)
}

// A partial upload leaves no temporary file behind, so a store does not fill
// with the debris of interrupted transfers.
func TestAFailedSaveLeavesNothingBehind(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	p := open(t, root)

	_, err := storageapi.Save(t.Context(), p, "a.gcode", failingReader{})
	require.Error(t, err)

	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	assert.Empty(t, entries, "a failed upload left debris in the store")
}

type failingReader struct{}

var errReaderFailed = errors.New("reader failed")

func (failingReader) Read([]byte) (int, error) { return 0, errReaderFailed }

// The digest a write reports is kept beside the object, in one reserved
// directory at the store root, so a later Stat answers with the same number
// after a restart. An operator browsing the store must never be shown it.
func TestTheDigestIsKeptBesideTheObject(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	p := open(t, root)

	written, err := storageapi.Save(t.Context(), p, "sub/a.gcode", strings.NewReader("G28\n"))
	require.NoError(t, err)

	sum := sha256.Sum256([]byte("G28\n"))
	assert.Equal(t, hex.EncodeToString(sum[:]), written.SHA256)

	sidecar := filepath.Join(root, ".pcl-meta", "sub", "a.gcode.sha256")
	recorded, err := os.ReadFile(sidecar)
	require.NoError(t, err)
	assert.Equal(t, written.SHA256, string(recorded))

	// A fresh provider on the same directory reads the digest back, which is
	// what makes it metadata rather than a value held in this process.
	described, err := open(t, root).Stat(t.Context(), "sub/a.gcode")
	require.NoError(t, err)
	assert.Equal(t, written.SHA256, described.SHA256)

	listed, err := p.List(t.Context(), "")
	require.NoError(t, err)
	for _, entry := range listed {
		assert.NotEqual(t, ".pcl-meta", entry.Name, "the store's own bookkeeping was listed to an operator")
	}
}

// The reserved directory is not an operator's to address. Every entry point
// that takes a name refuses it, so a caller cannot delete the store's digests
// or write a name into the place they are kept.
func TestTheReservedDirectoryIsRefusedByName(t *testing.T) {
	t.Parallel()

	p := open(t, t.TempDir())
	ctx := t.Context()

	_, err := p.Create(ctx, ".pcl-meta/planted.gcode")
	require.ErrorIs(t, err, storageapi.ErrInvalidPath)

	require.ErrorIs(t, p.Delete(ctx, ".pcl-meta"), storageapi.ErrInvalidPath)
	require.ErrorIs(t, p.Mkdir(ctx, ".pcl-meta/sub"), storageapi.ErrInvalidPath)
	require.ErrorIs(t, p.Rename(ctx, ".pcl-meta", "loot"), storageapi.ErrInvalidPath)

	_, err = p.Stat(ctx, ".pcl-meta")
	require.ErrorIs(t, err, storageapi.ErrInvalidPath)

	_, err = p.OpenLocal(ctx, ".pcl-meta/x")
	require.ErrorIs(t, err, storageapi.ErrInvalidPath)

	_, err = p.CreateLocal(ctx, ".pcl-meta/x")
	require.ErrorIs(t, err, storageapi.ErrInvalidPath)
}

// A digest follows its object. A delete takes it and a rename moves it, so a
// name never reports the digest of bytes that are no longer under it.
func TestTheDigestFollowsTheObject(t *testing.T) {
	t.Parallel()

	p := open(t, t.TempDir())
	ctx := t.Context()

	written, err := storageapi.Save(ctx, p, "a.gcode", strings.NewReader("G28\n"))
	require.NoError(t, err)

	require.NoError(t, p.Rename(ctx, "a.gcode", "b.gcode"))

	moved, err := p.Stat(ctx, "b.gcode")
	require.NoError(t, err)
	assert.Equal(t, written.SHA256, moved.SHA256)

	require.NoError(t, p.Delete(ctx, "b.gcode"))

	// The same name written again by a caller that keeps its own bytes reports
	// no digest, rather than the one the deleted object had.
	handle, err := p.CreateLocal(ctx, "b.gcode")
	require.NoError(t, err)
	_, err = handle.Write([]byte("G1 X0\n"))
	require.NoError(t, err)
	require.NoError(t, handle.Close())

	staged, err := p.Stat(ctx, "b.gcode")
	require.NoError(t, err)
	assert.Empty(t, staged.SHA256)
}

// A rename onto a file takes that file's digest away with it, even when the
// file moved there brings none.
func TestARenameOntoAFileLeavesNoDigestOfTheOldFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	p := open(t, root)
	ctx := t.Context()

	// Dropped in by hand, so no digest, and older than the file it replaces.
	source := filepath.Join(root, "new.gcode")
	require.NoError(t, os.WriteFile(source, []byte("G1 X1\n"), 0o600))

	older := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(source, older, older))

	_, err := storageapi.Save(ctx, p, "old.gcode", strings.NewReader("G28\n"))
	require.NoError(t, err)

	require.NoError(t, p.Rename(ctx, "new.gcode", "old.gcode"))

	moved, err := p.Stat(ctx, "old.gcode")
	require.NoError(t, err)
	assert.Empty(t, moved.SHA256)
}

// A file renamed to a name ending in the sidecar suffix leaves the digest of
// its sibling alone: the folder bookkeeping of "x.gcode.sha256" and the digest
// of "x.gcode" are one path, and a file move touches only digests of files.
// Only a storage whose allowlist is off takes that name.
func TestARenameOntoTheSidecarSuffixKeepsTheSiblingsDigest(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	p, err := diskstore.Open(storageapi.ProviderSpec{
		ID: "local", Type: testType, Path: root, AllowedExtensions: []string{},
	}, testLabel)
	require.NoError(t, err)

	ctx := t.Context()

	saved, err := storageapi.Save(ctx, p, "x.gcode", strings.NewReader("G28\n"))
	require.NoError(t, err)

	// Dropped in by hand, so no digest of its own.
	require.NoError(t, os.WriteFile(filepath.Join(root, "y.gcode"), []byte("G1 X1\n"), 0o600))

	require.NoError(t, p.Rename(ctx, "y.gcode", "x.gcode.sha256"))

	kept, err := p.Stat(ctx, "x.gcode")
	require.NoError(t, err)
	assert.Equal(t, saved.SHA256, kept.SHA256)
}

// A name the store has nothing under carries both errors a caller branches on.
// ErrInvalidPath is what the provider contract publishes for a name that does
// not resolve, and every way a name fails to resolve stays that one answer.
// fs.ErrNotExist is what lets a host say "there is no such file" and answer
// 404, rather than telling a person their path is wrong.
func TestAMissingNameCarriesBothTheContractsErrorAndNotExist(t *testing.T) {
	t.Parallel()

	p := open(t, t.TempDir())

	for _, call := range []struct {
		name string
		run  func() error
	}{
		{"stat", func() error { _, err := p.Stat(t.Context(), "nope.gcode"); return err }},
		{"open", func() error { _, err := p.Open(t.Context(), "nope.gcode"); return err }},
	} {
		t.Run(call.name, func(t *testing.T) {
			t.Parallel()

			err := call.run()
			require.Error(t, err)
			require.ErrorIs(t, err, storageapi.ErrInvalidPath,
				"the error the provider contract publishes is gone")
			require.ErrorIs(t, err, fs.ErrNotExist,
				"a host cannot tell a missing name from a name it will not take")
		})
	}
}

// A listing flags a link, whether it points at a file or a folder, and keeps
// it with the link's own size. Only the module wire leaves it out (ADR-20261023-sns
// rule 1), so the HTTP listing people see does not change.
func TestAListingFlagsLinks(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	p := open(t, root)

	written, err := storageapi.Save(t.Context(), p, "part.gcode", strings.NewReader("G28\n"))
	require.NoError(t, err)
	require.NoError(t, os.Mkdir(filepath.Join(root, "models"), 0o700))

	if os.Symlink("part.gcode", filepath.Join(root, "link.gcode")) != nil ||
		os.Symlink("models", filepath.Join(root, "link-models")) != nil {
		t.Skip("this file system makes no links")
	}

	listed, err := p.List(t.Context(), "")
	require.NoError(t, err)

	// The times and a folder's own size are the file system's, not the store's.
	for i := range listed {
		listed[i].MTime = 0
		if listed[i].IsDir {
			listed[i].Size = 0
		}
	}

	slices.SortFunc(listed, func(a, b storageapi.FileInfo) int { return strings.Compare(a.Name, b.Name) })

	require.Equal(t, []storageapi.FileInfo{
		{Name: "link-models", Path: "link-models", Size: int64(len("models")), Irregular: true},
		{Name: "link.gcode", Path: "link.gcode", Size: int64(len("part.gcode")), Irregular: true},
		{Name: "models", Path: "models", IsDir: true},
		{Name: "part.gcode", Path: "part.gcode", Size: 4, SHA256: written.SHA256},
	}, listed)
}

// A digest older than its object belongs to content the object no longer
// holds, because a copy or an editor changed it in place. Stat and List leave
// it out. A digest as old as its object is kept: a store whose clock counts
// whole seconds writes both in one second (ADR-20261023-sns rule 3).
func TestADigestOlderThanItsObjectIsNotReported(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	p := open(t, root)

	written, err := storageapi.Save(t.Context(), p, "part.gcode", strings.NewReader("G28\n"))
	require.NoError(t, err)

	object := filepath.Join(root, "part.gcode")
	sidecar := filepath.Join(root, ".pcl-meta", "part.gcode.sha256")
	recorded := time.Date(2026, 10, 23, 9, 0, 0, 0, time.UTC)
	require.NoError(t, os.Chtimes(sidecar, recorded, recorded))

	cases := []struct {
		name    string
		changed time.Time
		sha256  string
	}{
		{"the digest is older", recorded.Add(time.Second), ""},
		{"the digest is as old", recorded, written.SHA256},
	}

	for _, held := range cases {
		require.NoError(t, os.Chtimes(object, held.changed, held.changed))

		want := storageapi.FileInfo{
			Name: "part.gcode", Path: "part.gcode", Size: 4,
			MTime: held.changed.Unix(), SHA256: held.sha256,
		}

		described, statErr := p.Stat(t.Context(), "part.gcode")
		require.NoError(t, statErr)

		listed, listErr := p.List(t.Context(), "")
		require.NoError(t, listErr)

		require.Equal(t, []storageapi.FileInfo{want, want},
			append([]storageapi.FileInfo{described}, listed...), held.name)
	}
}

// tempName is a name of the shape the store gives an upload in progress.
const tempName = ".a.gcode.part-ABCDEFGHIJKLMNOPQRSTUVWXYZ"

func TestAnUploadInProgressIsNotListed(t *testing.T) {
	t.Parallel()

	p := open(t, t.TempDir())
	ctx := t.Context()

	w, err := p.Create(ctx, "big.gcode")
	require.NoError(t, err)

	_, err = w.Write([]byte("data"))
	require.NoError(t, err)

	entries, err := os.ReadDir(p.Root())
	require.NoError(t, err)
	require.Len(t, entries, 1)

	listed, err := p.List(ctx, "")
	require.NoError(t, err)
	assert.Empty(t, listed)

	_, err = p.Stat(ctx, entries[0].Name())
	require.ErrorIs(t, err, storageapi.ErrInvalidPath)

	_, err = w.Commit(ctx)
	require.NoError(t, err)

	listed, err = p.List(ctx, "")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "big.gcode", listed[0].Name)
}

// openAny is a store that permits any extension, so a test can name files the
// default allowlist would refuse.
func openAny(t *testing.T, root string) *diskstore.Provider {
	t.Helper()

	p, err := diskstore.Open(storageapi.ProviderSpec{ID: "local", Type: testType, Path: root}, testLabel)
	require.NoError(t, err)

	return p
}

// Only the exact shape is reserved: a name that merely contains ".part-" is an
// ordinary file.
func TestAUserFileThatOnlyContainsPartIsListed(t *testing.T) {
	t.Parallel()

	p := openAny(t, t.TempDir())
	ctx := t.Context()

	// The group's cleanup runs once its parallel subtests have finished, so
	// the listing sees both files.
	t.Run("create", func(t *testing.T) {
		t.Parallel()

		t.Cleanup(func() {
			listed, err := p.List(ctx, "")
			require.NoError(t, err)
			assert.Len(t, listed, 2)
		})

		for _, name := range []string{".x.part-abc", ".notes.part-1.gcode"} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				w, err := p.Create(ctx, name)
				require.NoError(t, err)

				_, err = w.Commit(ctx)
				require.NoError(t, err)

				_, err = p.Stat(ctx, name)
				require.NoError(t, err)
			})
		}
	})
}

func TestAFolderOfTheTempShapeIsRefused(t *testing.T) {
	t.Parallel()

	p := openAny(t, t.TempDir())
	ctx := t.Context()

	for _, name := range []string{tempName + "/x.gcode", tempName, "a/" + tempName + "/b/x.gcode"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := p.Create(ctx, name)
			require.ErrorIs(t, err, storageapi.ErrInvalidPath)
			require.ErrorIs(t, p.Mkdir(ctx, name), storageapi.ErrInvalidPath)
			require.ErrorIs(t, p.Delete(ctx, name), storageapi.ErrInvalidPath)

			_, err = p.List(ctx, name)
			require.ErrorIs(t, err, storageapi.ErrInvalidPath)

			_, err = p.Stat(ctx, name)
			require.ErrorIs(t, err, storageapi.ErrInvalidPath)
		})
	}
}

func TestTempNamesAreRefused(t *testing.T) {
	t.Parallel()

	p := openAny(t, t.TempDir())
	ctx := t.Context()
	name := "sub/" + tempName

	_, err := p.Create(ctx, name)
	require.ErrorIs(t, err, storageapi.ErrInvalidPath)
	require.ErrorIs(t, p.Mkdir(ctx, name), storageapi.ErrInvalidPath)
	require.ErrorIs(t, p.Rename(ctx, name, "b.gcode"), storageapi.ErrInvalidPath)
	require.ErrorIs(t, p.Rename(ctx, "b.gcode", name), storageapi.ErrInvalidPath)
	require.ErrorIs(t, p.Delete(ctx, name), storageapi.ErrInvalidPath)

	_, err = p.Open(ctx, name)
	require.ErrorIs(t, err, storageapi.ErrInvalidPath)

	_, err = p.OpenLocal(ctx, name)
	require.ErrorIs(t, err, storageapi.ErrInvalidPath)

	_, err = p.CreateLocal(ctx, name)
	require.ErrorIs(t, err, storageapi.ErrInvalidPath)
}

// plant writes a file whose modification time is age before now.
func plant(t *testing.T, root, rel string, age time.Duration) string {
	t.Helper()

	full := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
	require.NoError(t, os.WriteFile(full, []byte("x"), 0o600))

	when := time.Now().Add(-age)
	require.NoError(t, os.Chtimes(full, when, when))

	return full
}

func TestALeftoverIsSwept(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	top := plant(t, root, tempName, 2*time.Hour)
	nested := plant(t, root, "a/b/"+tempName, 2*time.Hour)
	keep := plant(t, root, "a/keep.gcode", 2*time.Hour)

	assert.Equal(t, 2, sweep(t, open(t, root)))

	assert.NoFileExists(t, top)
	assert.NoFileExists(t, nested)
	assert.FileExists(t, keep)
}

// A leftover is swept whatever its modification time says: a stopped server
// can leave a file written a second ago, and a clock can be wrong.
func TestALeftoverIsSweptWhateverItsTime(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	fresh := plant(t, root, tempName, 0)
	future := plant(t, root, "a/"+tempName, -time.Hour)

	sweep(t, open(t, root))

	assert.NoFileExists(t, fresh)
	assert.NoFileExists(t, future)
}

// A reload builds the store again while an upload is still being written. The
// upload's temporary file carries this process's tag, so the sweep leaves it.
func TestReopenKeepsAnUploadInFlight(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	ctx := t.Context()
	first := open(t, root)

	w, err := first.Create(ctx, "big.gcode")
	require.NoError(t, err)

	_, err = w.Write([]byte("data"))
	require.NoError(t, err)

	assert.Zero(t, sweep(t, open(t, root)))

	_, err = w.Commit(ctx)
	require.NoError(t, err)

	listed, err := first.List(ctx, "")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "big.gcode", listed[0].Name)
}

func TestTheSweepLeavesMetaAndLinksAlone(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	meta := plant(t, root, ".pcl-meta/"+tempName, 2*time.Hour)

	outside := plant(t, t.TempDir(), "target.bin", 2*time.Hour)
	link := filepath.Join(root, tempName)

	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}

	assert.Zero(t, sweep(t, open(t, root)))

	assert.FileExists(t, meta)
	assert.FileExists(t, outside)

	_, err := os.Lstat(link)
	require.NoError(t, err)
}

// The same directory reached through a link is the same store. A reload that
// spells the path differently must not sweep an upload still being written.
func TestReopenThroughALinkKeepsAnUploadInFlight(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	root := filepath.Join(base, "store")
	alias := filepath.Join(base, "alias")

	require.NoError(t, os.Mkdir(root, 0o750))

	// A relative target keeps the link inside its parent, which is the only
	// kind the store's confined open accepts.
	if err := os.Symlink("store", alias); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}

	ctx := t.Context()
	first := open(t, root)

	w, err := first.Create(ctx, "big.gcode")
	require.NoError(t, err)

	_, err = w.Write([]byte("data"))
	require.NoError(t, err)

	assert.Zero(t, sweep(t, open(t, alias)))

	_, err = w.Commit(ctx)
	require.NoError(t, err)

	listed, err := first.List(ctx, "")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "big.gcode", listed[0].Name)
}

// Stores nested in each other share no identity, yet a reopen of either must
// leave the other's upload in flight alone, whichever one is opened last.
func TestReopenOfANestedStoreKeepsAnUploadInFlight(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		uploadIn func(outer, inner string) string
		file     string
		reopen   func(outer, inner string) string
	}{
		"upload in the inner store, reopen the outer": {
			uploadIn: func(_, inner string) string { return inner },
			file:     "big.gcode",
			reopen:   func(outer, _ string) string { return outer },
		},
		"upload in the outer store, reopen the inner": {
			uploadIn: func(outer, _ string) string { return outer },
			file:     "sub/big.gcode",
			reopen:   func(_, inner string) string { return inner },
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			outer := t.TempDir()
			inner := filepath.Join(outer, "sub")

			require.NoError(t, os.Mkdir(inner, 0o750))

			ctx := t.Context()
			uploader := open(t, tc.uploadIn(outer, inner))

			w, err := uploader.Create(ctx, tc.file)
			require.NoError(t, err)

			_, err = w.Write([]byte("data"))
			require.NoError(t, err)

			assert.Zero(t, sweep(t, open(t, tc.reopen(outer, inner))))

			_, err = w.Commit(ctx)
			require.NoError(t, err)

			_, err = uploader.Stat(ctx, tc.file)
			require.NoError(t, err)
		})
	}
}

func TestTheSweepReportsWhatItCouldNotRemove(t *testing.T) {
	t.Parallel()

	if os.Getuid() == 0 {
		t.Skip("root removes from a read-only directory")
	}

	root := t.TempDir()
	stuck := plant(t, root, "locked/"+tempName, time.Hour)

	require.NoError(t, os.Chmod(filepath.Dir(stuck), 0o500))
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(stuck), 0o750) })

	p, err := diskstore.Open(storageapi.ProviderSpec{ID: "local", Type: testType, Path: root}, testLabel)
	require.NoError(t, err)

	removed, err := p.Sweep(t.Context())
	require.Error(t, err)
	assert.Zero(t, removed)
	assert.FileExists(t, stuck)
}

func TestTheSweepLeavesAFolderOfTheTempShape(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	empty := filepath.Join(root, "empty", tempName)
	require.NoError(t, os.MkdirAll(empty, 0o750))
	inside := plant(t, root, tempName+"/keep.gcode", time.Hour)

	assert.Zero(t, sweep(t, open(t, root)))

	assert.DirExists(t, empty)
	assert.FileExists(t, inside)
}
