package diskstore

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// metaDir is the reserved directory at the store root. It mirrors the
	// object tree and has one digest file per object. Digests are files
	// because not every filesystem has extended attributes.
	metaDir = ".pcl-meta"
	// metaSuffix is appended to the mirrored object path. The file contains
	// only the lowercase hex digest.
	metaSuffix = ".sha256"
	// digestLength is the length of that hex. A file of any other length is
	// not reported as a digest.
	digestLength = 64
)

// tempSuffixLength is the exact number of base32 characters after tempMarker.
// The exact length keeps a user's file such as ".photo.part-SUMMERHOLIDAYS..."
// that merely ends in a long upper-case word from being taken for a leftover.
const tempSuffixLength = 26

// ownerLength is the number of leading suffix characters that tag the process
// that created a temporary file.
const ownerLength = 8

// reserved reports whether a caller-supplied name is inside metaDir or has a
// path segment that names an upload's temporary file, so neither the file nor
// anything under a directory of that shape is addressable. Such a name is
// refused.
func reserved(clean string) bool {
	if clean == metaDir || strings.HasPrefix(clean, metaDir+"/") {
		return true
	}

	for segment := range strings.SplitSeq(clean, "/") {
		if isTemp(segment) {
			return true
		}
	}

	return false
}

// isTemp reports whether base has the shape createTemp gives a temporary file:
// a dot, a non-empty name, tempMarker and exactly tempSuffixLength characters
// of upper-case base32. The shape is strict so that a user's file which only
// contains tempMarker stays visible.
func isTemp(base string) bool {
	if !strings.HasPrefix(base, ".") {
		return false
	}

	at := strings.LastIndex(base, tempMarker)
	if at <= 1 {
		return false
	}

	suffix := base[at+len(tempMarker):]
	if len(suffix) != tempSuffixLength {
		return false
	}

	for _, c := range suffix {
		if (c < 'A' || c > 'Z') && (c < '2' || c > '7') {
			return false
		}
	}

	return true
}

// sidecarOf is where the digest of the object at target is kept.
func sidecarOf(target string) string {
	return filepath.Join(metaDir, target+metaSuffix)
}

// mirrorOf is where the digests of everything under a directory are kept.
func mirrorOf(target string) string {
	return filepath.Join(metaDir, target)
}

// writeSidecar records the digest of an object. A failure is ignored: the
// object is already committed, and only a later Stat loses the digest.
func writeSidecar(root *os.Root, target, sum string) {
	sidecar := sidecarOf(target)
	if err := root.MkdirAll(filepath.Dir(sidecar), dirMode); err != nil {
		return
	}

	f, err := root.OpenFile(sidecar, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fileMode)
	if err != nil {
		return
	}

	_, _ = io.WriteString(f, sum)
	_ = f.Close()
}

// readSidecar returns the digest recorded for target, or "" when there is
// none. A sidecar older than the object is also "": the object was rewritten
// in place after the digest was taken. The store writes the sidecar after the
// object, so an equal time is a current digest.
func readSidecar(root *os.Root, target string, objectModified time.Time) string {
	f, err := root.Open(sidecarOf(target))
	if err != nil {
		return ""
	}

	defer func() { _ = f.Close() }()

	recorded, err := f.Stat()
	if err != nil || recorded.ModTime().Before(objectModified) {
		return ""
	}

	// Read at most one digest, so a planted large file cannot use up memory.
	raw, err := io.ReadAll(io.LimitReader(f, digestLength+1))
	if err != nil {
		return ""
	}

	sum := strings.TrimSpace(string(raw))
	if len(sum) != digestLength {
		return ""
	}

	return sum
}

// removeSidecar removes an object's digest, or a directory's mirrored
// subtree. A failure is ignored: the delete of the object already succeeded.
func removeSidecar(root *os.Root, target string) {
	_ = root.RemoveAll(sidecarOf(target))
	_ = root.RemoveAll(mirrorOf(target))
}

// moveSidecar follows an object to its new name, for the same reason and with
// the same tolerance as removeSidecar: a digest that does not arrive costs a
// later Stat its SHA256, and refusing a move that already happened would leave
// the caller with an error for an operation that succeeded.
//
// A file takes only its digest and a directory only its mirrored subtree. The
// mirror of "x.gcode.sha256" is the digest of "x.gcode", so a file moved to
// that name and clearing a mirror would delete a sibling's digest.
func moveSidecar(root *os.Root, source, destination string, dir bool) {
	if dir {
		move(root, mirrorOf(source), mirrorOf(destination))

		return
	}

	move(root, sidecarOf(source), sidecarOf(destination))
}

// move puts the bookkeeping at from under to. A source with none still clears
// to, because the object there was just replaced and its digest is of other
// bytes. On a disk that ignores case, from and to can be one file, which a
// remove before the rename would delete.
func move(root *os.Root, from, to string) {
	source, err := root.Lstat(from)
	if err != nil {
		_ = root.RemoveAll(to)

		return
	}

	if target, statErr := root.Lstat(to); statErr == nil && os.SameFile(source, target) {
		_ = root.Rename(from, to)

		return
	}

	if root.MkdirAll(filepath.Dir(to), dirMode) != nil {
		return
	}

	_ = root.RemoveAll(to)
	_ = root.Rename(from, to)
}

// ownTemp reports whether base is a temporary file of this process: it has the
// temporary shape and its suffix starts with owner.
func ownTemp(base string) bool {
	return isTemp(base) && strings.HasPrefix(base[strings.LastIndex(base, tempMarker)+len(tempMarker):], owner)
}
