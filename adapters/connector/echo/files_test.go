package echo_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/adapters/connector/echo"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi/connectorapitest"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// testWait bounds a wait for the device to finish what it was doing, and a
// Send that must end on its own before it.
const (
	testWait = 5 * time.Second
	testTick = 5 * time.Millisecond
	// shortIdle is the stream's idle window in a test about a stalled device.
	shortIdle = 300 * time.Millisecond
	// bigFile is longer than the socket buffers between the stream and the
	// device, so a write blocks when the device stops reading.
	bigFile = 64 << 20
)

// A device that reads a file once gets it once, from its first byte, and the
// file is on its storage when Send returns.
func TestASequentialContentLandsWhole(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20, func(c *rigConfig) { c.device.fetchTwice = true })

	data := []byte(strings.Repeat("G1 X10 Y10\n", 9000))
	content := connectorapitest.NewSequentialContent(data)

	var reports []connectorapi.Progress

	err := rig.transfers.Send(t.Context(), connectorapi.Upload{
		Path: "memory/part.gcode", Content: content,
		Progress: func(p connectorapi.Progress) { reports = append(reports, p) },
	})
	require.NoError(t, err)
	require.Equal(t, int64(1), content.Opens(), "the driver opened the content more than once")
	require.Equal(t, data, rig.device.received("part.gcode"), "the device got other bytes than the file")
	require.Equal(t, http.StatusGone, rig.device.secondStatus(),
		"a second fetch of the same upload was answered, so the content could open twice")

	listing, err := rig.files.List(t.Context(), "memory")
	require.NoError(t, err)
	require.Len(t, listing.Entries, 1)
	require.Equal(t, "memory/part.gcode", listing.Entries[0].Path)
	require.Equal(t, int64(len(data)), listing.Entries[0].Size)

	require.GreaterOrEqual(t, len(reports), 3, "the transfer reported no progress as the bytes went")
	require.Equal(t, connectorapi.Progress{Total: int64(len(data))}, reports[0],
		"the first report is not the device accepting the file")

	for i := 1; i < len(reports); i++ {
		require.GreaterOrEqual(t, reports[i].Sent, reports[i-1].Sent, "progress went backwards")
	}

	last := reports[len(reports)-1]
	require.Equal(t, connectorapi.Progress{
		Total: int64(len(data)), Sent: int64(len(data)), Received: int64(len(data)), Known: true,
	}, last)
}

// A device that answers before its tree lists the file has not landed it, as far
// as the host can tell.
func TestAFileTheTreeDoesNotListIsNotOnStorage(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20, func(c *rigConfig) { c.device.unlisted = true })

	err := rig.transfers.Send(t.Context(), connectorapi.Upload{
		Path: "memory/part.gcode", Content: connectorapitest.NewSequentialContent([]byte("G28\n")),
	})
	require.ErrorIs(t, err, connectorapi.ErrTransferFailed)
	require.Equal(t, connectorapi.TransferNotOnStorage.Code().String(), codeOf(t, err))
	require.Equal(t, "absent", paramOf(t, err, "found"))
}

// A file the tree lists at another length is not the file that was sent.
func TestAFileTheTreeListsAtAnotherSizeIsNotOnStorage(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20, func(c *rigConfig) { c.device.listedDelta = 1 })

	err := rig.transfers.Send(t.Context(), connectorapi.Upload{
		Path: "memory/part.gcode", Content: connectorapitest.NewSequentialContent([]byte("G28\n")),
	})
	require.ErrorIs(t, err, connectorapi.ErrTransferFailed)
	require.Equal(t, connectorapi.TransferNotOnStorage.Code().String(), codeOf(t, err))
	require.Equal(t, "5", paramOf(t, err, "found"))
}

// A device without room refuses before it fetches, so the driver opens nothing.
func TestARefusalForNoRoomReadsNothing(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 4)
	content := connectorapitest.NewSequentialContent([]byte("G28\nG1 X10\n"))

	err := rig.transfers.Send(t.Context(), connectorapi.Upload{Path: "memory/part.gcode", Content: content})
	require.ErrorIs(t, err, connectorapi.ErrTransferRefused)
	require.Equal(t, "NO_SPACE", paramOf(t, err, "machine_reason"))
	require.NotEmpty(t, paramOf(t, err, "reason"), "the refusal carries no sentence for a person")
	require.Zero(t, content.Opens(), "a refused file was read")

	listing, err := rig.files.List(t.Context(), "memory")
	require.NoError(t, err)
	require.Empty(t, listing.Entries)
}

// A path that leaves its storage is refused before the device is asked.
func TestAPathThatLeavesItsStorageIsRefusedUnread(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20)
	content := connectorapitest.NewSequentialContent([]byte("G28\n"))

	err := rig.transfers.Send(t.Context(), connectorapi.Upload{Path: "memory/../part.gcode", Content: content})
	require.Equal(t, connectorapi.PathNotAllowed.Code().String(), codeOf(t, err))
	require.Zero(t, content.Opens())
}

// A read that fails before the end cuts the stream short, and the device keeps
// nothing of the file.
func TestAFailedReadLeavesNothingListed(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20)
	broken := errors.New("the disk went away")
	content := &failingContent{data: bytes.Repeat([]byte("x"), 100_000), after: 40_000, err: broken}

	err := rig.transfers.Send(t.Context(), connectorapi.Upload{Path: "memory/part.gcode", Content: content})
	require.ErrorIs(t, err, connectorapi.ErrTransferFailed)
	require.ErrorIs(t, err, broken, "the read that failed is not in the chain")
	require.Equal(t, int64(1), content.opens.Load())
	require.Eventually(t, func() bool { return rig.device.incomplete.Load() == 1 }, testWait, testTick,
		"the device did not see the stream end early")

	listing, err := rig.files.List(t.Context(), "memory")
	require.NoError(t, err)
	require.Empty(t, listing.Entries, "a file whose read failed is listed")
}

// A content that gives more bytes than its size sends its size and no more.
func TestAContentLongerThanItsSizeSendsItsSize(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20)

	err := rig.transfers.Send(t.Context(), connectorapi.Upload{
		Path: "memory/part.gcode", Content: oversizedContent{data: []byte("G28\nG1 X10\n"), size: 4},
	})
	require.NoError(t, err)
	require.Equal(t, []byte("G28\n"), rig.device.received("part.gcode"))
}

// A cancelled Send ends the stream, and the device keeps nothing.
func TestACancelledSendEndsTheStream(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20)
	content := stallingContent{head: bytes.Repeat([]byte("y"), 1000), size: 5000}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	moving := make(chan struct{})

	var once sync.Once

	err := rig.transfers.Send(ctx, connectorapi.Upload{
		Path: "memory/part.gcode", Content: content,
		Progress: func(p connectorapi.Progress) {
			if p.Sent > 0 {
				once.Do(func() {
					close(moving)
					cancel()
				})
			}
		},
	})
	require.ErrorIs(t, err, context.Canceled)

	<-moving
	require.Eventually(t, func() bool { return rig.device.incomplete.Load() == 1 }, testWait, testTick,
		"the device did not see the stream end early")

	listing, err := rig.files.List(t.Context(), "memory")
	require.NoError(t, err)
	require.Empty(t, listing.Entries)
}

// A device takes one file at a time.
func TestASecondSendWhileOneRunsIsBusy(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	moving := make(chan struct{})
	first := make(chan error, 1)

	var once sync.Once

	go func() {
		first <- rig.transfers.Send(ctx, connectorapi.Upload{
			Path: "memory/first.gcode", Content: stallingContent{head: []byte("G28\n"), size: 100},
			Progress: func(p connectorapi.Progress) {
				if p.Sent > 0 {
					once.Do(func() { close(moving) })
				}
			},
		})
	}()

	<-moving

	second := connectorapitest.NewSequentialContent([]byte("G28\n"))
	err := rig.transfers.Send(t.Context(), connectorapi.Upload{Path: "memory/second.gcode", Content: second})
	require.ErrorIs(t, err, connectorapi.ErrTransferBusy)
	require.Zero(t, second.Opens())

	cancel()
	require.ErrorIs(t, <-first, context.Canceled)
}

// The server's write deadline is armed when the fetch arrives. A stream that
// takes longer than it still lands, because each chunk moves the deadline.
func TestAStreamLongerThanTheServersWriteTimeoutLands(t *testing.T) {
	t.Parallel()

	const chunks, gap = 8, 100 * time.Millisecond

	rig := newFileRig(t, 1<<20, func(c *rigConfig) { c.writeTimeout = 3 * gap })

	err := rig.transfers.Send(t.Context(), connectorapi.Upload{
		Path: "memory/slow.gcode", Content: pacedContent{chunk: []byte("G1 X1\n"), chunks: chunks, gap: gap},
	})
	require.NoError(t, err, "a stream longer than the server's write timeout was cut")
	require.Len(t, rig.device.received("slow.gcode"), chunks*len("G1 X1\n"))
}

// A device that stops reading is cut off after the idle window, and Send fails
// without waiting for its own context.
func TestADeviceThatStopsReadingIsCutOffAfterTheIdleWindow(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<30, func(c *rigConfig) {
		c.idle = shortIdle
		c.device.stallAfter = 1
	})

	ctx, cancel := context.WithTimeout(t.Context(), testWait)
	defer cancel()

	err := rig.transfers.Send(ctx, connectorapi.Upload{Path: "memory/big.gcode", Content: zeroContent{size: bigFile}})
	require.ErrorIs(t, err, connectorapi.ErrTransferFailed)
	require.NotErrorIs(t, err, context.DeadlineExceeded, "Send waited for its whole context")
}

// A device that drops off the network in the middle of a file answers nothing,
// and Send fails as soon as the stream to it breaks.
func TestADeviceThatDropsOffEndsTheSendWithoutItsAnswer(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<30, func(c *rigConfig) { c.device.vanishAfter = 50_000 })

	ctx, cancel := context.WithTimeout(t.Context(), testWait)
	defer cancel()

	err := rig.transfers.Send(ctx, connectorapi.Upload{Path: "memory/big.gcode", Content: zeroContent{size: bigFile}})
	require.ErrorIs(t, err, connectorapi.ErrTransferFailed)
	require.NotErrorIs(t, err, context.DeadlineExceeded, "Send waited for its whole context")
	require.Empty(t, paramOf(t, err, "reason"), "the device gave no reason, so the driver must not invent one")
	require.Empty(t, paramOf(t, err, "machine_reason"))
}

// A device that has every byte and never answers fails the Send after the idle
// window.
func TestADeviceSilentAfterTheLastByteFailsTheSend(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20, func(c *rigConfig) {
		c.idle = shortIdle
		c.device.silent = true
	})

	ctx, cancel := context.WithTimeout(t.Context(), testWait)
	defer cancel()

	err := rig.transfers.Send(ctx, connectorapi.Upload{
		Path: "memory/part.gcode", Content: connectorapitest.NewSequentialContent([]byte("G28\n")),
	})
	require.ErrorIs(t, err, connectorapi.ErrTransferFailed)
	require.NotErrorIs(t, err, context.DeadlineExceeded, "Send waited for its whole context")
	require.Empty(t, paramOf(t, err, "reason"), "the device gave no reason, so the driver must not invent one")
}

// A HEAD carries no body, so it is refused and leaves the upload to the GET.
func TestAHeadDoesNotClaimTheUpload(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20, func(c *rigConfig) { c.device.headFirst = true })
	content := connectorapitest.NewSequentialContent([]byte("G28\n"))

	err := rig.transfers.Send(t.Context(), connectorapi.Upload{Path: "memory/part.gcode", Content: content})
	require.NoError(t, err)
	require.Equal(t, http.StatusMethodNotAllowed, rig.device.headStatus())
	require.Equal(t, int64(1), content.Opens())
}

// Send returns only once the stream has stopped reading the content, so the
// content is never read after the caller was told the transfer ended.
func TestSendReturnsOnlyAfterTheStreamStoppedReading(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20, func(c *rigConfig) { c.device.earlyAfter = 1000 })
	content := &lingeringContent{head: bytes.Repeat([]byte("z"), 1000), size: 5000}

	err := rig.transfers.Send(t.Context(), connectorapi.Upload{Path: "memory/part.gcode", Content: content})
	content.returned.Store(true)

	require.ErrorIs(t, err, connectorapi.ErrTransferFailed)
	require.Eventually(t, content.done.Load, testWait, testTick, "the stream never stopped reading")
	require.Zero(t, content.late.Load(), "the content was read after Send returned")
}

// A device that says it took the file before the stream sent all of it has not
// landed it, whatever its tree says.
func TestAnAnswerBeforeTheLastByteFailsTheTransfer(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1<<20, func(c *rigConfig) {
		c.device.earlyAfter = 1000
		c.device.earlyOK = true
	})

	err := rig.transfers.Send(t.Context(), connectorapi.Upload{
		Path: "memory/part.gcode", Content: stallingContent{head: bytes.Repeat([]byte("y"), 1000), size: 5000},
	})
	require.ErrorIs(t, err, connectorapi.ErrTransferFailed)
	require.Equal(t, connectorapi.TransferFailed.Code().String(), codeOf(t, err))
	require.Empty(t, paramOf(t, err, "reason"), "the device gave no reason, so the driver must not invent one")
}

// Storages and List answer from the tree the device last reported.
func TestTheReportedTreeAnswersStoragesAndList(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1000)
	require.NoError(t, rig.transfers.Send(t.Context(), connectorapi.Upload{
		Path: "memory/part.gcode", Content: connectorapitest.NewSequentialContent([]byte("G28\n")),
	}))

	storages, err := rig.files.Storages(t.Context())
	require.NoError(t, err)
	require.Equal(t, []connectorapi.Storage{{
		Mountpoint: "/memory", Name: "memory", Type: "MEMORY", FreeSpace: 996, FreeSpaceKnown: true,
	}}, storages)

	root, err := rig.files.List(t.Context(), "")
	require.NoError(t, err)
	require.True(t, root.Directory.Folder)
	require.Equal(t, []connectorapi.File{{Path: "memory", Name: "memory", Folder: true}}, root.Entries)

	one, err := rig.files.List(t.Context(), "memory/part.gcode")
	require.NoError(t, err)
	require.Equal(t, "memory/part.gcode", one.Directory.Path)
	require.Equal(t, int64(4), one.Directory.Size)
	require.Empty(t, one.Entries)

	for _, missing := range []string{"memory/other.gcode", "usb", "usb/part.gcode"} {
		_, err = rig.files.List(t.Context(), missing)
		require.ErrorIs(t, err, connectorapi.ErrListingRefused, missing)
		require.Equal(t, "NOT_FOUND", paramOf(t, err, "machine_reason"), missing)
	}
}

// A tree no path can carry is refused, and the tree held stays.
func TestATreeNamingAFolderIsRefused(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1000)

	for _, tree := range []string{
		`{"storages":[{"name":"memory","files":[{"name":"sub/part.gcode","size":4}]}]}`,
		`{"storages":[{"name":"..","files":[]}]}`,
		`{"storages":[{"name":"memory","files":[{"name":"part.gcode","size":-1}]}]}`,
		`{"storages":[{"name":"memory","free_space":-1,"files":[]}]}`,
		`{"storages":[{"name":"memory","files":[]},{"name":"memory","files":[]}]}`,
		`{"storages":[{"name":"memory","files":[{"name":"a.gcode","size":4},{"name":"a.gcode","size":5}]}]}`,
	} {
		resp, err := rig.device.client.Post(rig.device.base+"/files?device="+rig.device.token, "application/json",
			strings.NewReader(tree))
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, http.StatusBadRequest, resp.StatusCode, tree)
	}

	storages, err := rig.files.Storages(t.Context())
	require.NoError(t, err)
	require.Len(t, storages, 1, "a refused tree replaced the one held")
}

// A file the device removes is gone from the listing when DeleteFile returns.
func TestADeletedFileLeavesTheListing(t *testing.T) {
	t.Parallel()

	rig := newFileRig(t, 1000)
	require.NoError(t, rig.transfers.Send(t.Context(), connectorapi.Upload{
		Path: "memory/part.gcode", Content: connectorapitest.NewSequentialContent([]byte("G28\n")),
	}))

	manager, ok := connectorapi.Manages(rig.session)
	require.True(t, ok)
	require.NoError(t, manager.DeleteFile(t.Context(), "memory/part.gcode"))

	listing, err := rig.files.List(t.Context(), "memory")
	require.NoError(t, err)
	require.Empty(t, listing.Entries)

	err = manager.DeleteFile(t.Context(), "memory/part.gcode")
	require.ErrorIs(t, err, connectorapi.ErrFileChangeRefused)
	require.Equal(t, "NOT_FOUND", paramOf(t, err, "machine_reason"))

	require.ErrorIs(t, manager.CreateFolder(t.Context(), "memory/sub"), connectorapi.ErrNoFileManager)
}

// The session reports what the device claimed, so the host narrows the printer
// the way the driver did. A device that claimed nothing reports nil.
func TestTheSessionReportsTheDevicesProbe(t *testing.T) {
	t.Parallel()

	driver := echo.NewDriver(4, testPollWindow)
	host := connectorapitest.NewHost(driver.Baseline())
	base := mount(t, driver, host)

	connect(t, base, deviceIdentity{Model: "ECHO-1", Serial: "sn-probe", Probe: []connectorapi.Capability{
		echo.VerbStatus, connectorapi.VerbFileUpload, "core.command.fabricated_by_the_device",
	}})

	probed, err := host.AwaitSession(t.Context())
	require.NoError(t, err)

	reporter, ok := probed.(connectorapi.ReportsProbe)
	require.True(t, ok, "the session does not report the device's probe")
	require.ElementsMatch(t, []connectorapi.Capability{connectorapi.VerbFileUpload, echo.VerbStatus},
		reporter.Probe().Keys())

	connect(t, base, deviceIdentity{Model: "ECHO-1", Serial: "sn-silent"})

	silent, err := host.AwaitSession(t.Context())
	require.NoError(t, err)
	require.Nil(t, silent.(connectorapi.ReportsProbe).Probe())
}

// rigConfig is what a test changes about the rig before the device starts.
type rigConfig struct {
	writeTimeout time.Duration
	idle         time.Duration
	device       deviceBehaviour
}

// fileRig is a driver, a host and one device that keeps files.
type fileRig struct {
	session   connectorapi.Session
	transfers connectorapi.Transfers
	files     connectorapi.Filesystem
	device    *fileDevice
}

func newFileRig(t *testing.T, room int64, options ...func(*rigConfig)) *fileRig {
	t.Helper()

	var cfg rigConfig
	for _, option := range options {
		option(&cfg)
	}

	driver := echo.NewDriver(4, testPollWindow)
	if cfg.idle > 0 {
		echo.SetStreamIdle(driver, cfg.idle)
	}

	host := connectorapitest.NewHost(driver.Baseline())
	base := mountWith(t, driver, host, cfg.writeTimeout)

	dev := connect(t, base, deviceIdentity{Model: "ECHO-1", Serial: "sn-files"})
	files := &fileDevice{device: dev, room: room, behaviour: cfg.device, held: map[string][]byte{}}

	session, err := host.AwaitSession(t.Context())
	require.NoError(t, err)

	client := dev.client
	require.NoError(t, files.reportTree(t.Context(), client))

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	stopped := make(chan struct{})

	t.Cleanup(func() {
		cancel()
		<-stopped
	})

	go files.serve(ctx, client, stopped)

	transfers, ok := connectorapi.Uploads(session)
	require.True(t, ok)

	filesystem, ok := connectorapi.Files(session)
	require.True(t, ok)

	return &fileRig{session: session, transfers: transfers, files: filesystem, device: files}
}

// mountWith is mount on a server with a write timeout, zero for none.
func mountWith(
	t *testing.T, driver *echo.Driver, host *connectorapitest.Host, writeTimeout time.Duration,
) string {
	t.Helper()

	const prefix = "/connectors/echo"

	handler, err := driver.Handler(host)
	require.NoError(t, err)

	server := httptest.NewUnstartedServer(http.StripPrefix(prefix, handler))
	server.Config.WriteTimeout = writeTimeout
	server.Start()
	t.Cleanup(server.Close)

	return server.URL + prefix
}

// deviceBehaviour is how the fake device departs from a device that works.
type deviceBehaviour struct {
	// fetchTwice fetches every upload a second time and keeps the status.
	fetchTwice bool
	// unlisted answers an upload without reporting the tree first.
	unlisted bool
	// listedDelta is added to the length of every file the tree reports.
	listedDelta int64
	// headFirst sends a HEAD before the GET and keeps its status.
	headFirst bool
	// stallAfter reads that many bytes and then stops reading, and answers
	// nothing.
	stallAfter int64
	// vanishAfter reads that many bytes, closes the connection and answers
	// nothing.
	vanishAfter int64
	// silent reads the whole file and answers nothing.
	silent bool
	// earlyAfter reads that many bytes and answers while the stream still
	// runs: OK with the whole file listed when earlyOK is set, INCOMPLETE
	// otherwise.
	earlyAfter int64
	earlyOK    bool
}

// fileDevice is the printer half with one storage, named memory. It refuses a
// file it has no room for before it fetches a byte, keeps a file only when
// every byte arrived, and reports its tree before it answers.
type fileDevice struct {
	*device

	room      int64
	behaviour deviceBehaviour

	incomplete atomic.Int64

	mu     sync.Mutex
	held   map[string][]byte
	second int
	head   int
}

type deviceAnswer struct {
	ID            uint64 `json:"id"`
	OK            bool   `json:"ok"`
	MachineReason string `json:"machine_reason,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

func (f *fileDevice) serve(ctx context.Context, client *http.Client, stopped chan struct{}) {
	defer close(stopped)

	for ctx.Err() == nil {
		command, ok, err := f.poll(ctx, client)
		if err != nil {
			return
		}

		if !ok {
			continue
		}

		answer, answers := f.carryOut(ctx, client, command)
		if !answers {
			continue
		}

		if err = f.post(ctx, client, "/results", answer); err != nil {
			return
		}
	}
}

// carryOut does one command and reports whether its answer is still to post.
func (f *fileDevice) carryOut(ctx context.Context, client *http.Client, command wireCommand) (deviceAnswer, bool) {
	switch command.Verb {
	case connectorapi.VerbFileUpload:
		return f.receive(ctx, client, command)
	case echo.VerbDeleteFile:
		name := strings.TrimPrefix(command.Args["path"], "memory/")

		f.mu.Lock()
		_, held := f.held[name]
		delete(f.held, name)
		f.mu.Unlock()

		if !held {
			return deviceAnswer{ID: command.ID, MachineReason: "NOT_FOUND", Reason: "nothing is there"}, true
		}

		_ = f.reportTree(ctx, client)
	}

	return deviceAnswer{ID: command.ID, OK: true}, true
}

func (f *fileDevice) receive(ctx context.Context, client *http.Client, command wireCommand) (deviceAnswer, bool) {
	size, err := strconv.ParseInt(command.Args["size"], 10, 64)
	if err != nil {
		return deviceAnswer{ID: command.ID, MachineReason: "BAD_REQUEST"}, true
	}

	if size > f.free() {
		return deviceAnswer{ID: command.ID, MachineReason: "NO_SPACE", Reason: "the storage is full"}, true
	}

	upload := command.Args["upload"]
	name := strings.TrimPrefix(command.Args["path"], "memory/")

	if f.behaviour.headFirst {
		status, _ := f.request(ctx, client, http.MethodHead, upload)

		f.mu.Lock()
		f.head = status
		f.mu.Unlock()
	}

	if f.behaviour.earlyAfter > 0 || f.behaviour.stallAfter > 0 || f.behaviour.vanishAfter > 0 {
		return f.receiveBroken(ctx, client, command, name, size)
	}

	body, status, err := f.fetch(ctx, client, upload)

	if f.behaviour.fetchTwice {
		_, again, _ := f.fetch(ctx, client, upload)

		f.mu.Lock()
		f.second = again
		f.mu.Unlock()
	}

	if err != nil || status != http.StatusOK || int64(len(body)) != size {
		f.incomplete.Add(1)

		return deviceAnswer{ID: command.ID, MachineReason: "INCOMPLETE", Reason: "the file stopped early"}, true
	}

	if f.behaviour.silent {
		return deviceAnswer{}, false
	}

	if f.behaviour.unlisted {
		return deviceAnswer{ID: command.ID, OK: true}, true
	}

	f.keep(name, body)

	if err = f.reportTree(ctx, client); err != nil {
		return deviceAnswer{ID: command.ID, MachineReason: "UNREPORTED"}, true
	}

	return deviceAnswer{ID: command.ID, OK: true}, true
}

// receiveBroken is the fetch of a device that reads only the start of a file.
func (f *fileDevice) receiveBroken(
	ctx context.Context, client *http.Client, command wireCommand, name string, size int64,
) (deviceAnswer, bool) {
	resp, err := f.open(ctx, client, command.Args["upload"])
	if err != nil {
		return deviceAnswer{ID: command.ID, MachineReason: "INCOMPLETE"}, true
	}

	behaviour := f.behaviour
	read := max(behaviour.earlyAfter, behaviour.stallAfter, behaviour.vanishAfter)
	_, _ = io.CopyN(io.Discard, resp.Body, read)

	switch {
	case behaviour.stallAfter > 0:
		<-ctx.Done()
		_ = resp.Body.Close()

		return deviceAnswer{}, false
	case behaviour.vanishAfter > 0:
		_ = resp.Body.Close()

		return deviceAnswer{}, false
	}

	answer := deviceAnswer{ID: command.ID, MachineReason: "INCOMPLETE", Reason: "the file stopped early"}

	if behaviour.earlyOK {
		f.keep(name, make([]byte, size))
		_ = f.reportTree(ctx, client)
		answer = deviceAnswer{ID: command.ID, OK: true}
	}

	// The answer goes while the stream still runs, and the connection closes
	// after it.
	_ = f.post(ctx, client, "/results", answer)
	_ = resp.Body.Close()

	return deviceAnswer{}, false
}

func (f *fileDevice) open(ctx context.Context, client *http.Client, upload string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		f.base+"/content?device="+f.token+"&upload="+upload, nil)
	if err != nil {
		return nil, err
	}

	return client.Do(req)
}

func (f *fileDevice) fetch(ctx context.Context, client *http.Client, upload string) ([]byte, int, error) {
	resp, err := f.open(ctx, client, upload)
	if err != nil {
		return nil, 0, err
	}

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)

	return body, resp.StatusCode, err
}

func (f *fileDevice) request(ctx context.Context, client *http.Client, method, upload string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, f.base+"/content?device="+f.token+"&upload="+upload, nil)
	if err != nil {
		return 0, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}

	return resp.StatusCode, resp.Body.Close()
}

func (f *fileDevice) keep(name string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.held[name] = body
}

func (f *fileDevice) free() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()

	used := int64(0)
	for _, body := range f.held {
		used += int64(len(body))
	}

	return f.room - used
}

func (f *fileDevice) received(name string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.held[name]
}

func (f *fileDevice) secondStatus() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.second
}

func (f *fileDevice) headStatus() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.head
}

func (f *fileDevice) reportTree(ctx context.Context, client *http.Client) error {
	type file struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}

	free := f.free()

	f.mu.Lock()
	files := make([]file, 0, len(f.held))
	for name, body := range f.held {
		files = append(files, file{Name: name, Size: int64(len(body)) + f.behaviour.listedDelta})
	}
	f.mu.Unlock()

	return f.post(ctx, client, "/files", map[string]any{"storages": []any{map[string]any{
		"name": "memory", "type": "MEMORY", "free_space": free, "files": files,
	}}})
}

func (f *fileDevice) post(ctx context.Context, client *http.Client, route string, body any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.base+route+"?device="+f.token,
		bytes.NewReader(encoded))
	if err != nil {
		return err
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("%s answered %s", route, resp.Status)
	}

	return nil
}

// failingContent gives its first bytes and then fails.
type failingContent struct {
	data  []byte
	after int
	err   error
	opens atomic.Int64
}

func (c *failingContent) Size() int64 { return int64(len(c.data)) }

func (c *failingContent) Open(_ context.Context, _ int64) (io.ReadCloser, error) {
	c.opens.Add(1)

	return io.NopCloser(io.MultiReader(bytes.NewReader(c.data[:c.after]), errorReader{c.err})), nil
}

type errorReader struct{ err error }

func (r errorReader) Read([]byte) (int, error) { return 0, r.err }

// stallingContent gives its first bytes and then waits until the context of
// the open ends.
type stallingContent struct {
	head []byte
	size int64
}

func (c stallingContent) Size() int64 { return c.size }

func (c stallingContent) Open(ctx context.Context, _ int64) (io.ReadCloser, error) {
	stall := readerFunc(func([]byte) (int, error) {
		<-ctx.Done()

		return 0, ctx.Err()
	})

	return io.NopCloser(io.MultiReader(bytes.NewReader(c.head), stall)), nil
}

// lingeringContent gives its first bytes, then holds its next read until the
// context of the open ends and a while after. late counts a read that was
// still running when Send had returned.
type lingeringContent struct {
	head     []byte
	size     int64
	returned atomic.Bool
	late     atomic.Int64
	done     atomic.Bool
}

func (c *lingeringContent) Size() int64 { return c.size }

func (c *lingeringContent) Open(ctx context.Context, _ int64) (io.ReadCloser, error) {
	linger := readerFunc(func([]byte) (int, error) {
		defer c.done.Store(true)

		<-ctx.Done()

		for range 60 {
			if c.returned.Load() {
				c.late.Add(1)

				break
			}

			time.Sleep(testTick)
		}

		return 0, ctx.Err()
	})

	return io.NopCloser(io.MultiReader(bytes.NewReader(c.head), linger)), nil
}

// pacedContent gives one chunk at a time, gap apart.
type pacedContent struct {
	chunk  []byte
	chunks int
	gap    time.Duration
}

func (c pacedContent) Size() int64 { return int64(c.chunks * len(c.chunk)) }

func (c pacedContent) Open(ctx context.Context, _ int64) (io.ReadCloser, error) {
	given := 0

	return io.NopCloser(readerFunc(func(p []byte) (int, error) {
		if given == c.chunks {
			return 0, io.EOF
		}

		timer := time.NewTimer(c.gap)
		defer timer.Stop()

		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-timer.C:
		}

		given++

		return copy(p, c.chunk), nil
	})), nil
}

// zeroContent is size zero bytes, made as they are read.
type zeroContent struct{ size int64 }

func (c zeroContent) Size() int64 { return c.size }

func (c zeroContent) Open(context.Context, int64) (io.ReadCloser, error) {
	return io.NopCloser(io.LimitReader(zeroes{}, c.size)), nil
}

type zeroes struct{}

func (zeroes) Read(p []byte) (int, error) {
	clear(p)

	return len(p), nil
}

// oversizedContent says it is size bytes long and gives more.
type oversizedContent struct {
	data []byte
	size int64
}

func (c oversizedContent) Size() int64 { return c.size }

func (c oversizedContent) Open(context.Context, int64) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(c.data)), nil
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// codeOf is the code of the fault err carries.
func codeOf(t *testing.T, err error) string {
	t.Helper()

	carried, ok := errors.AsType[*fault.Fault](err)
	require.True(t, ok, "%v carries no fault", err)

	return carried.Code().String()
}

// paramOf is one param of the fault err carries.
func paramOf(t *testing.T, err error, key string) string {
	t.Helper()

	carried, ok := errors.AsType[*fault.Fault](err)
	require.True(t, ok, "%v carries no fault", err)

	value, ok := carried.Params().Get(key)
	require.True(t, ok, "the fault carries no %s", key)

	return value.String()
}
