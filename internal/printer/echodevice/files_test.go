package echodevice

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// A file that fits is kept by its name and size, and the tree goes up before
// the answer.
func TestAFileThatFitsIsKeptAndReported(t *testing.T) {
	t.Parallel()

	device, connector := newTestDevice(t, 4096)
	connector.serve("u1", whole(1000))

	result := device.receive(t.Context(), upload("memory/part.gcode", 1000, "u1"))
	require.True(t, result.OK, "%+v", result)

	tree := connector.lastTree(t)
	require.Equal(t, []wireFile{{Name: "part.gcode", Size: 1000, Modified: tree.Storages[0].Files[0].Modified}},
		tree.Storages[0].Files)
	require.Equal(t, int64(4096-1000), tree.Storages[0].FreeSpace)
	require.Positive(t, tree.Storages[0].Files[0].Modified, "the file carries no time")
}

// A file larger than the room left is refused before a byte is fetched.
func TestAFileOverTheRoomLeftIsRefusedUnfetched(t *testing.T) {
	t.Parallel()

	device, connector := newTestDevice(t, 100)
	connector.serve("u1", whole(101))

	result := device.receive(t.Context(), upload("memory/part.gcode", 101, "u1"))
	require.Equal(t, declined(1, machineNoSpace, result.Reason), result)
	require.NotEmpty(t, result.Reason)
	require.Zero(t, connector.fetchCount())
}

// A name the storage holds is refused before a byte is fetched.
func TestANameTheStorageHoldsIsRefusedUnfetched(t *testing.T) {
	t.Parallel()

	device, connector := newTestDevice(t, 4096)
	connector.serve("u1", whole(10))
	connector.serve("u2", whole(10))

	require.True(t, device.receive(t.Context(), upload("memory/part.gcode", 10, "u1")).OK)

	result := device.receive(t.Context(), upload("memory/part.gcode", 10, "u2"))
	require.Equal(t, machineFileExists, result.MachineReason)
	require.Equal(t, 1, connector.fetchCount())
}

// A fetch that ends early, or that the server refuses, keeps nothing.
func TestAFetchThatFailsKeepsNothing(t *testing.T) {
	t.Parallel()

	for name, answer := range map[string]http.HandlerFunc{
		"a body that stops before the end": short(1000, 400),
		"a fetch the server refuses":       gone(),
		"a body longer than the upload":    longer(1500),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			device, connector := newTestDevice(t, 4096)
			connector.serve("u1", answer)

			result := device.receive(t.Context(), upload("memory/part.gcode", 1000, "u1"))
			require.Equal(t, machineIncomplete, result.MachineReason)
			require.Empty(t, device.files.tree().Storages[0].Files, "a file that did not arrive whole is kept")
			require.Equal(t, int64(4096), device.files.tree().Storages[0].FreeSpace)
			require.Empty(t, connector.trees(), "a tree went up for a file that did not land")
		})
	}
}

// A path off the one storage, or inside a folder, is refused unfetched.
func TestAPathOffTheStorageIsRefused(t *testing.T) {
	t.Parallel()

	device, connector := newTestDevice(t, 4096)
	connector.serve("u1", whole(10))

	for _, path := range []string{"usb/part.gcode", "memory/sub/part.gcode", "memory/..", "memory/", "memory"} {
		result := device.receive(t.Context(), upload(path, 10, "u1"))
		require.Equal(t, machineNotFound, result.MachineReason, path)
	}

	require.Zero(t, connector.fetchCount())
}

// An upload that names no size or no fetch is refused.
func TestAnUploadThatNamesNoSizeIsRefused(t *testing.T) {
	t.Parallel()

	device, _ := newTestDevice(t, 4096)

	for _, command := range []wireCommand{
		{ID: 1, Verb: connectorapi.VerbFileUpload, Args: map[string]string{"path": "memory/a.gcode", "upload": "u1"}},
		{ID: 1, Verb: connectorapi.VerbFileUpload, Args: map[string]string{"path": "memory/a.gcode", "size": "-1",
			"upload": "u1"}},
		{ID: 1, Verb: connectorapi.VerbFileUpload, Args: map[string]string{"path": "memory/a.gcode", "size": "1"}},
	} {
		require.Equal(t, machineBadRequest, device.receive(t.Context(), command).MachineReason, command.Args)
	}
}

// A delete frees the room and reports the tree without the file.
func TestADeleteReportsTheTreeWithoutTheFile(t *testing.T) {
	t.Parallel()

	device, connector := newTestDevice(t, 4096)
	connector.serve("u1", whole(100))

	require.True(t, device.receive(t.Context(), upload("memory/part.gcode", 100, "u1")).OK)

	removed := device.remove(t.Context(), wireCommand{ID: 2, Verb: connectorapi.VerbDeleteFile,
		Args: map[string]string{"path": "memory/part.gcode"}})
	require.True(t, removed.OK, "%+v", removed)

	tree := connector.lastTree(t)
	require.Empty(t, tree.Storages[0].Files, "the tree after the delete still lists the file")
	require.Equal(t, int64(4096), tree.Storages[0].FreeSpace)

	again := device.remove(t.Context(), wireCommand{ID: 3, Verb: connectorapi.VerbDeleteFile,
		Args: map[string]string{"path": "memory/part.gcode"}})
	require.Equal(t, machineNotFound, again.MachineReason)
}

// Empty files cost no room, so the number of files has a bound of its own.
func TestTheStorageHoldsABoundedNumberOfFiles(t *testing.T) {
	t.Parallel()

	device, connector := newTestDevice(t, 4096)
	device.files.maxFiles = 2

	for i := range 3 {
		connector.serve("u"+strconv.Itoa(i), whole(0))
	}

	require.True(t, device.receive(t.Context(), upload("memory/a.gcode", 0, "u0")).OK)
	require.True(t, device.receive(t.Context(), upload("memory/b.gcode", 0, "u1")).OK)

	third := device.receive(t.Context(), upload("memory/c.gcode", 0, "u2"))
	require.Equal(t, machineNoSpace, third.MachineReason)
	require.Equal(t, 2, connector.fetchCount())
}

// An upload that arrives while one waits for the fetching goroutine is
// refused, so the poll never blocks.
func TestAnUploadBeyondTheOneWaitingIsRefusedBusy(t *testing.T) {
	t.Parallel()

	device, connector := newTestDevice(t, 4096)
	device.incoming <- upload("memory/a.gcode", 1, "u0")

	// Bounded, so a poll that waited for the goroutine fails here and does not
	// hang the run.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	device.carryOut(ctx, upload("memory/b.gcode", 1, "u1"))

	results := connector.answers()
	require.Len(t, results, 1)
	require.Equal(t, machineBusy, results[0].MachineReason)
}

// The storage keeps the name and the size of a file and never its bytes, so a
// full storage costs no memory to speak of.
//
// Not parallel: it reads the heap of the whole test binary.
func TestTheBytesOfAFileAreNeverKept(t *testing.T) {
	const size = 64 << 20

	device, connector := newTestDevice(t, size)
	connector.serve("u1", whole(size))

	var before, after runtime.MemStats

	runtime.GC()
	runtime.ReadMemStats(&before)

	require.True(t, device.receive(t.Context(), upload("memory/big.gcode", size, "u1")).OK)

	runtime.GC()
	runtime.ReadMemStats(&after)

	grown := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	require.Less(t, grown, int64(8<<20), "taking a 64 MiB file grew the heap by %d bytes", grown)
}

// testConnector is the connector half of the echo dialect, as far as a file
// needs it: the bytes of each upload, and the trees and answers it is sent.
type testConnector struct {
	mu      sync.Mutex
	uploads map[string]http.HandlerFunc
	fetches int
	posted  []wireTree
	results []wireResult
}

func newTestDevice(t *testing.T, capacity int64) (*Device, *testConnector) {
	t.Helper()

	connector := &testConnector{uploads: map[string]http.HandlerFunc{}}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /connectors/lab/content":
			connector.content(w, r)
		case "POST /connectors/lab/files":
			connector.files(w, r)
		case "POST /connectors/lab/results":
			connector.result(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	device, err := New(Config{BaseURL: server.URL, Connector: "lab", Serial: "ECHO-T", Capacity: capacity})
	require.NoError(t, err)

	// A transport of its own. httptest.Server.Close closes the idle
	// connections of the default one, and a fetch that a parallel test makes
	// on one of them then fails.
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)

	device.client.Transport = transport
	device.fetcher.Transport = transport
	device.token = "tok"

	return device, connector
}

func (c *testConnector) serve(upload string, answer http.HandlerFunc) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.uploads[upload] = answer
}

func (c *testConnector) content(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	answer, ok := c.uploads[r.URL.Query().Get("upload")]
	c.fetches++
	c.mu.Unlock()

	if !ok {
		http.Error(w, "no such upload", http.StatusGone)

		return
	}

	answer(w, r)
}

func (c *testConnector) files(w http.ResponseWriter, r *http.Request) {
	var tree wireTree
	if err := json.NewDecoder(r.Body).Decode(&tree); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	c.mu.Lock()
	c.posted = append(c.posted, tree)
	c.mu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

func (c *testConnector) result(w http.ResponseWriter, r *http.Request) {
	var result wireResult
	if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	c.mu.Lock()
	c.results = append(c.results, result)
	c.mu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

func (c *testConnector) fetchCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.fetches
}

func (c *testConnector) trees() []wireTree {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]wireTree(nil), c.posted...)
}

func (c *testConnector) lastTree(t *testing.T) wireTree {
	t.Helper()

	posted := c.trees()
	require.NotEmpty(t, posted, "no tree went up")

	return posted[len(posted)-1]
}

func (c *testConnector) answers() []wireResult {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]wireResult(nil), c.results...)
}

// whole is a fetch that gives size zero bytes.
func whole(size int64) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))

		chunk := make([]byte, 32<<10)

		for left := size; left > 0; {
			n := min(left, int64(len(chunk)))
			if _, err := w.Write(chunk[:n]); err != nil {
				return
			}

			left -= n
		}
	}
}

// short states size and gives only sent bytes.
func short(size, sent int64) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		_, _ = w.Write(make([]byte, sent))
	}
}

// longer gives sent bytes with no length stated.
func longer(sent int64) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, sent))
	}
}

func gone() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no such upload", http.StatusGone)
	}
}

func upload(path string, size int64, token string) wireCommand {
	return wireCommand{ID: 1, Verb: connectorapi.VerbFileUpload, Args: map[string]string{
		"path": path, "size": strconv.FormatInt(size, 10), "upload": token,
	}}
}
