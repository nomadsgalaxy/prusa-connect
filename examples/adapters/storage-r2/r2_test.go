package r2

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/fault"
	"github.com/prusa3d/prusa-connect/sdk/storageapi"
	"github.com/prusa3d/prusa-connect/sdk/storageapi/storageapitest"
)

// These tests need an S3 server: TEST_S3_ENDPOINT, TEST_S3_KEY_ID and
// TEST_S3_SECRET. test.sh starts one.

// wire is the way to the S3 server, and can be cut.
type wire struct {
	net.Listener

	mu    sync.Mutex
	cut   bool
	conns map[net.Conn]bool
	sent  int64 // bytes the server sent
	// after cuts the wire once the server has sent this much. 0 is never.
	after int64
}

func newWire(t *testing.T) (*wire, string) {
	t.Helper()

	endpoint := os.Getenv("TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("TEST_S3_ENDPOINT is not set, run test.sh")
	}

	server, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	w := &wire{Listener: listener, conns: map[net.Conn]bool{}}
	t.Cleanup(func() { _ = listener.Close(); w.set(true) })

	go func() {
		for {
			near, err := listener.Accept()
			if err != nil {
				return
			}

			far, err := net.Dial("tcp", server.Host)
			if err != nil || !w.add(near, far) {
				_ = near.Close()

				continue
			}

			go func() { _, _ = io.Copy(far, near); _ = far.Close() }()
			go func() { _, _ = io.Copy(near, io.TeeReader(far, w)); _ = near.Close() }()
		}
	}()

	return w, "http://" + listener.Addr().String()
}

func (w *wire) add(conns ...net.Conn) bool {
	w.mu.Lock()
	defer w.mu.Unlock()

	for _, conn := range conns {
		w.conns[conn] = true
	}

	return !w.cut
}

func (w *wire) set(cut bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.cut = cut
	if cut {
		for conn := range w.conns {
			_ = conn.Close()
		}

		clear(w.conns)
	}
}

func (w *wire) Write(data []byte) (int, error) {
	w.mu.Lock()
	w.sent += int64(len(data))
	over := w.after > 0 && w.sent > w.after
	w.mu.Unlock()

	if over {
		w.set(true)
	}

	return len(data), nil
}

// store is a Provider on an empty folder and an empty bucket, without its
// background copy: a test runs the passes itself.
func store(t *testing.T) (*Provider, *wire) {
	t.Helper()

	w, endpoint := newWire(t)
	name := "t" + hex.EncodeToString([]byte(time.Now().Format("150405.000000000")))

	t.Setenv("PRINTS_R2_ENDPOINT", endpoint)
	t.Setenv("PRINTS_R2_BUCKET", name)
	t.Setenv("PRINTS_R2_KEY_ID", os.Getenv("TEST_S3_KEY_ID"))
	t.Setenv("PRINTS_R2_SECRET", os.Getenv("TEST_S3_SECRET"))
	t.Setenv("PRINTS_R2_LOCAL_MB", "64")

	p, err := open(storageapi.ProviderSpec{
		ID: "prints", Type: Type, Path: t.TempDir(), AllowedExtensions: storageapi.DefaultAllowedExtensions,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = p.bucket.ask(t.Context(), http.MethodPut, "", nil,
		[]byte("<CreateBucketConfiguration><LocationConstraint>auto</LocationConstraint></CreateBucketConfiguration>"), nil); err != nil {
		t.Fatalf("make the bucket: %v", err)
	}

	return p, w
}

func subject(t *testing.T) storageapitest.Subject {
	p, _ := store(t)

	return storageapitest.Subject{Provider: p, Root: p.disk.Root()}
}

func TestContract(t *testing.T) { storageapitest.RunProviderContract(t, subject) }

// The same contract, when every file lives only in the bucket.
func TestContractInTheBucket(t *testing.T) {
	storageapitest.RunProviderContract(t, func(t *testing.T) storageapitest.Subject {
		s := subject(t)
		s.Provider.(*Provider).maxLocal = 0

		return s
	})
}

// Half a gigabyte through the store, with a bound on the memory it may take.
func TestNothingScalesWithFileSize(t *testing.T) { storageapitest.RunStreaming(t, subject) }

func content(size int) []byte {
	data := make([]byte, size)
	source := rand.NewChaCha8([32]byte{byte(size), byte(size >> 8)})
	_, _ = source.Read(data)

	return data
}

func save(t *testing.T, p *Provider, name string, data []byte) {
	t.Helper()

	// Only a reader, so io.Copy hands over blocks as a request body does.
	result, err := storageapi.Save(t.Context(), p, name, struct{ io.Reader }{bytes.NewReader(data)})
	if err != nil {
		t.Fatalf("save %s: %v", name, err)
	}

	sum := sha256.Sum256(data)
	if result.Size != int64(len(data)) || result.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("save %s answered %+v", name, result)
	}
}

func read(p *Provider, name string, offset, length int64) ([]byte, error) {
	// As the host calls it: the context is over before the first byte is read.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	body, err := p.OpenRange(ctx, name, offset, length)
	cancel()

	if err != nil {
		return nil, err
	}

	defer func() { _ = body.Close() }()

	return io.ReadAll(body)
}

func wantFile(t *testing.T, p *Provider, name string, data []byte) {
	t.Helper()

	got, err := read(p, name, 0, -1)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("%s: %d of %d bytes, equal %v, %v", name, len(got), len(data), bytes.Equal(got, data), err)
	}

	middle := int64(len(data) / 2)
	if got, err = read(p, name, middle, 100); err != nil || !bytes.Equal(got, data[middle:middle+100]) {
		t.Fatalf("%s: the range from %d is wrong, %v", name, middle, err)
	}
}

// out runs what the background does, as if every file was last used long ago.
func out(t *testing.T, p *Provider) {
	t.Helper()

	p.settle, p.maxLocal = -time.Hour, 0
	defer func() { p.settle, p.maxLocal = time.Hour, 64<<20 }()

	if err := p.pass(t.Context(), map[string]bool{}); err != nil {
		t.Fatal(err)
	}
}

func isPointer(t *testing.T, p *Provider, name string) bool {
	t.Helper()

	info, err := p.disk.Stat(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}

	at, err := p.pointerAt(t.Context(), info)
	if err != nil {
		t.Fatal(err)
	}

	return at != nil
}

func objects(t *testing.T, p *Provider) int {
	t.Helper()

	found, err := p.bucket.list(t.Context(), p.prefix)
	if err != nil {
		t.Fatal(err)
	}

	return len(found)
}

func TestAFileGoesOutAndComesBack(t *testing.T) {
	p, _ := store(t)

	for name, size := range map[string]int{"a/one.gcode": 300 << 10, "a/parts.gcode": 2*partSize + 5, "even.gcode": 2 * partSize} {
		data := content(size)
		save(t, p, name, data)

		before, err := p.Stat(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}

		out(t, p)

		if !isPointer(t, p, name) {
			t.Fatalf("%s is still in the folder", name)
		}

		after, err := p.Stat(t.Context(), name)
		if err != nil || after != before {
			t.Fatalf("Stat changed from %+v to %+v, %v", before, after, err)
		}

		listed, err := p.List(t.Context(), filepath.Dir(name))
		if err != nil || len(listed) == 0 || !contains(listed, before) {
			t.Fatalf("List shows %+v, want %+v, %v", listed, before, err)
		}

		wantFile(t, p, name, data)

		if err = p.Rename(t.Context(), name, "moved.gcode"); err != nil {
			t.Fatal(err)
		}

		wantFile(t, p, "moved.gcode", data)

		if err = p.Delete(t.Context(), "moved.gcode"); err != nil {
			t.Fatal(err)
		}
	}
}

func contains(all []storageapi.FileInfo, one storageapi.FileInfo) bool {
	for _, info := range all {
		if info == one {
			return true
		}
	}

	return false
}

func TestOfflineTheFolderKeepsWorking(t *testing.T) {
	p, w := store(t)
	old, fresh := content(400<<10), content(500<<10)

	save(t, p, "old.gcode", old)
	out(t, p)
	w.set(true)

	save(t, p, "fresh.gcode", fresh)
	wantFile(t, p, "fresh.gcode", fresh)

	held := map[string]bool{}
	if err := p.pass(t.Context(), held); err == nil {
		t.Fatal("a pass without the bucket reported no error")
	}

	// Refused in time, with words for a person, and not counted against the
	// storage by the host.
	began := time.Now()
	_, err := read(p, "old.gcode", 0, -1)

	refused, ok := errors.AsType[*fault.Fault](err)
	if !ok || refused.Code() != fault.StorageNotReadable.Code() || !strings.Contains(err.Error(), "internet") {
		t.Fatalf("a file only in the bucket was refused with %v", err)
	}

	if took := time.Since(began); took > 9*time.Second {
		t.Fatalf("the refusal took %s, the host gives a call 10s", took)
	}

	began = time.Now()
	if _, err = read(p, "old.gcode", 0, -1); err == nil || time.Since(began) > time.Second {
		t.Fatalf("the second one waited %s for %v", time.Since(began), err)
	}

	w.set(false)
	p.downUntil.Store(0) // 15 seconds later

	if err = p.pass(t.Context(), held); err != nil || len(held) != 1 {
		t.Fatalf("after the outage: %d held, %v", len(held), err)
	}

	wantFile(t, p, "old.gcode", old)
}

func TestAFileTheBucketDoesNotHoldIsNeverMovedOut(t *testing.T) {
	p, _ := store(t)
	data := content(200 << 10)

	save(t, p, "a.gcode", data)

	files, err := p.names(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// The bucket lost it, or never had it, and the list in memory is wrong.
	p.settle, p.maxLocal = -time.Hour, 0
	if err = p.makeRoom(t.Context(), files, map[string]bool{p.key(files[0]): true}); err == nil {
		t.Fatal("no error")
	}

	if isPointer(t, p, "a.gcode") {
		t.Fatal("the only copy is gone")
	}
}

func TestAFileInUseStays(t *testing.T) {
	p, _ := store(t)

	save(t, p, "a.gcode", content(200<<10))

	p.maxLocal = 0
	if _, err := read(p, "a.gcode", 0, 10); err != nil {
		t.Fatal(err)
	}

	if err := p.pass(t.Context(), map[string]bool{}); err != nil {
		t.Fatal(err)
	}

	if isPointer(t, p, "a.gcode") {
		t.Fatal("moved out within an hour of its last use")
	}
}

func TestCleanDeletesOnlyWhatNoFileNeeds(t *testing.T) {
	p, _ := store(t)

	save(t, p, "keep/out.gcode", content(100<<10))
	save(t, p, "gone/out.gcode", content(110<<10))
	save(t, p, "gone/twin.gcode", content(100<<10)) // the same content as keep/out
	out(t, p)
	save(t, p, "keep/here.gcode", content(120<<10))

	if err := p.pass(t.Context(), map[string]bool{}); err != nil {
		t.Fatal(err)
	}

	if _, err := read(p, "gone/out.gcode", 0, -1); err != nil { // into the cache
		t.Fatal(err)
	}

	// Deleted past the store, as the nightly script does.
	if err := os.RemoveAll(filepath.Join(p.disk.Root(), "gone")); err != nil {
		t.Fatal(err)
	}

	if _, err := p.clean(t.Context()); err != nil || objects(t, p) != 3 {
		t.Fatalf("a young object was deleted: %d, %v", objects(t, p), err)
	}

	p.settle = -time.Hour
	held, err := p.clean(t.Context())

	if err != nil || len(held) != 2 || objects(t, p) != 2 {
		t.Fatalf("%d held, %d objects, %v", len(held), objects(t, p), err)
	}

	if cached, _ := os.ReadDir(filepath.Join(p.state, "cache")); len(cached) != 0 {
		t.Fatalf("a deleted file is still in the cache: %v", cached)
	}

	wantFile(t, p, "keep/out.gcode", content(100<<10))
}

func TestAFileTooLargeForTheDiskGoesStraightToTheBucket(t *testing.T) {
	p, w := store(t)
	data := content(3*partSize + 77)

	// Room for 10 MB more than the server's reserve.
	room := int64(keepFree + 10<<20)
	p.free = func() int64 { return room }

	save(t, p, "big.gcode", data)

	if !isPointer(t, p, "big.gcode") {
		t.Fatal("it is in the folder")
	}

	wantFile(t, p, "big.gcode", data)

	if cached, _ := os.ReadDir(filepath.Join(p.state, "cache")); len(cached) != 0 {
		t.Fatal("it was brought into a cache with no room for it")
	}

	// The internet goes away in the middle of the upload: the name stays free.
	writer, err := p.Create(t.Context(), "half.gcode")
	if err != nil {
		t.Fatal(err)
	}

	if _, err = writer.Write(data[:2*partSize]); err != nil {
		t.Fatal(err)
	}

	w.set(true)

	if _, err = io.Copy(writer, bytes.NewReader(data[2*partSize:])); err == nil {
		_, err = writer.Commit(t.Context())
	}

	if err == nil || !strings.Contains(err.Error(), "internet") {
		t.Fatalf("the broken upload was answered %v", err)
	}

	if err = writer.Abort(t.Context()); err != nil {
		t.Fatal(err)
	}

	if _, err = p.Stat(t.Context(), "half.gcode"); err == nil {
		t.Fatal("half a file got the name")
	}
}

func TestADownloadThatBreaksOffIsAnErrorAndNotAShortFile(t *testing.T) {
	p, w := store(t)
	data := content(6 << 20)

	save(t, p, "a.gcode", data)
	out(t, p)

	p.maxLocal = 0 // no cache, so it is read straight from the bucket
	w.mu.Lock()
	w.after = w.sent + 2<<20
	w.mu.Unlock()

	if got, err := read(p, "a.gcode", 0, -1); err == nil || len(got) >= len(data) {
		t.Fatalf("%d of %d bytes and %v", len(got), len(data), err)
	}
}

func TestAPointerCannotBeUploaded(t *testing.T) {
	p, _ := store(t)

	save(t, p, "secret.gcode", content(100<<10))
	out(t, p)

	text, err := os.ReadFile(filepath.Join(p.disk.Root(), "secret.gcode"))
	if err != nil || parsePointer(text) == nil {
		t.Fatalf("no pointer: %q, %v", text, err)
	}

	if _, err = storageapi.Save(t.Context(), p, "mine.gcode", bytes.NewReader(text)); !errors.Is(err, storageapi.ErrInvalidPath) {
		t.Fatalf("a pointer was taken as a file: %v", err)
	}
}

func TestItsOwnFilesAreOutOfReach(t *testing.T) {
	p, _ := store(t)

	for _, name := range []string{stateDir + "/id", stateDir, "x/../" + stateDir + "/id"} {
		if _, err := read(p, name, 0, -1); err == nil {
			t.Errorf("%s can be read", name)
		}

		if err := p.Delete(t.Context(), name); err == nil {
			t.Errorf("%s can be deleted", name)
		}
	}
}

func TestTheBackgroundCopyRunsByItself(t *testing.T) {
	p, _ := store(t)
	p.start()

	save(t, p, "a.gcode", content(100<<10))

	for deadline := time.Now().Add(20 * time.Second); objects(t, p) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("nothing arrived in the bucket")
		}
	}

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestADamagedObjectIsAnErrorAndNotTheFile(t *testing.T) {
	p, _ := store(t)
	data := content(300 << 10)

	save(t, p, "a.gcode", data)
	out(t, p)

	info, err := p.Stat(t.Context(), "a.gcode")
	if err != nil {
		t.Fatal(err)
	}

	data[1000]++

	if err = p.bucket.put(t.Context(), p.prefix+info.SHA256, bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}

	if got, err := read(p, "a.gcode", 0, -1); !errors.Is(err, errBroken) || len(got) > 0 {
		t.Fatalf("%d bytes and %v", len(got), err)
	}
}
