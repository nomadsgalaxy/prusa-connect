package app

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
	"github.com/prusa3d/prusa-connect/sdk/transferapi"
)

// stallingBody gives its first bytes and then waits, as a client that stopped
// sending and keeps its connection open. AbortRead ends the wait, as the HTTP
// server's body ends a read whose deadline moved into the past.
type stallingBody struct {
	mu    sync.Mutex
	first []byte
	read  int

	waiting chan struct{}
	aborted chan struct{}
	waits   sync.Once
	ends    sync.Once
	aborts  atomic.Int32
}

func newStallingBody(first string) *stallingBody {
	return &stallingBody{first: []byte(first), waiting: make(chan struct{}), aborted: make(chan struct{})}
}

func (b *stallingBody) Read(p []byte) (int, error) {
	b.mu.Lock()

	if len(b.first) > 0 {
		n := copy(p, b.first)
		b.first = b.first[n:]
		b.read += n
		b.mu.Unlock()

		return n, nil
	}

	b.mu.Unlock()

	b.waits.Do(func() { close(b.waiting) })
	<-b.aborted

	return 0, httpapi.ErrReadAborted
}

func (b *stallingBody) AbortRead() {
	b.aborts.Add(1)
	b.ends.Do(func() { close(b.aborted) })
}

// bytesRead is how much of the body was read.
func (b *stallingBody) bytesRead() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.read
}

// release ends a wait the test left, without counting as an abort.
func (b *stallingBody) release() { b.ends.Do(func() { close(b.aborted) }) }

// abortableBody is a body that never waits, and counts the aborts it gets.
type abortableBody struct {
	io.Reader

	aborts atomic.Int32
}

func (b *abortableBody) AbortRead() { b.aborts.Add(1) }

// stickTransfer waits for the one transfer the stick printer runs.
func stickTransfer(t *testing.T, rig stickRig) transferapi.Record {
	t.Helper()

	var running []transferapi.Record

	require.Eventually(t, func() bool {
		running = rig.plane.transfers.running("device:" + rig.id)

		return len(running) == 1
	}, time.Second, 5*time.Millisecond, "the transfer did not start")

	return running[0]
}

// A stop ends a read that waits for a client which stopped sending, at once
// and not after the upload window. It does so whether or not the driver opened
// the body under the transfer's context. The printer is free for the next
// file.
func TestAStopEndsAReadTheClientLeftWaiting(t *testing.T) {
	t.Parallel()

	for _, detached := range []bool{false, true} {
		t.Run("detached="+strconv.FormatBool(detached), func(t *testing.T) {
			t.Parallel()

			rig := newStickRigWith(t, sequentialKeys)
			rig.session.detached = detached

			body := newStallingBody("G2")
			t.Cleanup(body.release)

			done := make(chan error, 1)

			go func() {
				_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.bin", 4), body)
				done <- err
			}()

			<-body.waiting

			running := stickTransfer(t, rig)
			require.NoError(t, rig.plane.StopTransfer(t.Context(), rig.owner, rig.id, running.TransferID))

			select {
			case err := <-done:
				carried, ok := errors.AsType[*fault.Fault](err)
				require.True(t, ok, "got %v", err)
				require.Equal(t, "stopped", paramOf(t, carried, "event"))
			case <-time.After(time.Second):
				t.Fatal("the stop did not end the read that waited for the client")
			}

			require.Positive(t, body.aborts.Load())
			require.Empty(t, rig.plane.transfers.running("device:"+rig.id), "the transfer was left open")
			require.Empty(t, rig.session.sends())

			_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/next.gcode", 4),
				bodyOf("G28\n"))
			require.NoError(t, err, "the printer was not free for the next file")
		})
	}
}

// A driver that returns while a reader it left still waits for the client does
// not hold the request: the read is aborted, the transfer fails and the reader
// ends.
func TestADriverThatLeavesItsReaderBehindDoesNotHoldTheRequest(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		with  error
		event string
	}{
		{name: "the driver fails", with: errors.New("the device went away"), event: ""},
		{name: "the driver says the file landed", with: nil, event: "not_read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rig := newStickRigWith(t, sequentialKeys)
			left := make(chan struct{})
			rig.session.left = left
			rig.session.leftWith = tc.with
			rig.session.detached = true

			body := newStallingBody("G2")
			t.Cleanup(body.release)
			rig.session.reading = body.waiting

			done := make(chan error, 1)

			go func() {
				_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.bin", 4), body)
				done <- err
			}()

			select {
			case err := <-done:
				require.Error(t, err)

				if tc.event != "" {
					carried, ok := errors.AsType[*fault.Fault](err)
					require.True(t, ok, "got %v", err)
					require.Equal(t, tc.event, paramOf(t, carried, "event"))
				}
			case <-time.After(time.Second):
				t.Fatal("the request waited for a reader the driver left behind")
			}

			select {
			case <-left:
			case <-time.After(time.Second):
				t.Fatal("the reader the driver left still waits for the client")
			}

			require.Empty(t, rig.plane.transfers.running("device:"+rig.id), "the transfer was left open")
		})
	}
}

// A device that drops its fetch while the client has stopped sending ends the
// read at once. The body's read ends with the context the driver opened it
// with, and the transfer fails.
func TestADeviceThatDropsItsFetchEndsTheRead(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	rig.session.dropFetch = true

	body := newStallingBody("G2")
	t.Cleanup(body.release)
	rig.session.reading = body.waiting

	done := make(chan error, 1)

	go func() {
		_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.bin", 4), body)
		done <- err
	}()

	select {
	case err := <-done:
		require.ErrorIs(t, err, httpapi.ErrReadAborted)
	case <-time.After(time.Second):
		t.Fatal("the read waited for the client after the device dropped its fetch")
	}

	require.Positive(t, body.aborts.Load())
	require.Empty(t, rig.plane.transfers.running("device:"+rig.id), "the transfer was left open")
}

// lingeringBody is a stallingBody whose first abort ends the wait at once but
// returns only when the test lets it. It stands for a deadline call on the
// connection that has not returned yet. Later aborts return at once.
type lingeringBody struct {
	*stallingBody

	inside  chan struct{}
	leave   chan struct{}
	lingers atomic.Int32
}

func (b *lingeringBody) AbortRead() {
	b.stallingBody.AbortRead()

	if b.lingers.Add(1) == 1 {
		close(b.inside)
		<-b.leave
	}
}

// A transfer returns only once an abort it started has returned. Over HTTP/2
// the handler's writer is gone once the handler returns, and a deadline set
// after that panics on a nil pointer.
func TestATransferWaitsForTheAbortItStarted(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	rig.session.dropFetch = true

	body := &lingeringBody{
		stallingBody: newStallingBody("G2"), inside: make(chan struct{}), leave: make(chan struct{}),
	}
	t.Cleanup(body.release)
	rig.session.reading = body.waiting

	var leaves sync.Once

	leave := func() { leaves.Do(func() { close(body.leave) }) }
	t.Cleanup(leave)

	done := make(chan error, 1)

	go func() {
		_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.bin", 4), body)
		done <- err
	}()

	select {
	case <-body.inside:
	case <-time.After(time.Second):
		t.Fatal("the dropped fetch did not abort the read")
	}

	select {
	case err := <-done:
		t.Fatalf("the transfer returned while the abort it started still ran: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	leave()

	select {
	case err := <-done:
		require.ErrorIs(t, err, httpapi.ErrReadAborted)
	case <-time.After(time.Second):
		t.Fatal("the transfer did not return once the abort did")
	}
}

// A refusal that comes before the driver opens the body never aborts it, so
// the HTTP route can still drain what the client sends. The refusals are a
// file that is not a print, a name the printer holds and a printer with no
// room. Each body is
// longer than the head, so it is not read whole when it is refused.
func TestARefusalBeforeTheOpenNeverAbortsTheBody(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		path string
		text string
		room int64
	}{
		{name: "not a print", path: "usb/new.gcode", text: "MZ\x90\x00" + strings.Repeat("\x00", 8000)},
		{name: "a taken name", path: "usb/part.gcode", text: strings.Repeat("G1 X10\n", 2000)},
		{name: "no room", path: "usb/new.gcode", text: strings.Repeat("G1 X10\n", 2000), room: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rig := newStickRigWith(t, sequentialKeys)
			rig.session.room = tc.room
			body := &abortableBody{Reader: strings.NewReader(tc.text)}

			_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody(tc.path, len(tc.text)), body)
			require.Error(t, err)
			require.Zero(t, body.aborts.Load(), "a refusal before the open aborted the body")
		})
	}
}

// The driver ignores a stop and opens the body after it. The stop found no
// read to abort, so the driver's first read fails at once instead of waiting
// for a client that sends nothing.
func TestAStopBeforeTheOpenReadsNothingMore(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		rig := newStickRigWith(t, sequentialKeys)
		rig.session.hold = make(chan struct{})
		rig.session.deaf = true
		rig.session.detached = true

		body := newStallingBody("")
		t.Cleanup(body.release)

		done := make(chan error, 1)

		go func() {
			_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.bin", 4), body)
			done <- err
		}()

		running := stickTransfer(t, rig)
		require.NoError(t, rig.plane.StopTransfer(t.Context(), rig.owner, rig.id, running.TransferID))

		// The stop reaches the body on a goroutine of its own. That goroutine
		// ends before the driver opens the body, so the read has no abort to
		// end it, only the stop that came first.
		synctest.Wait()
		close(rig.session.hold)

		select {
		case err := <-done:
			carried, ok := errors.AsType[*fault.Fault](err)
			require.True(t, ok, "got %v", err)
			require.Equal(t, "stopped", paramOf(t, carried, "event"))
		case <-time.After(time.Second):
			t.Fatal("the driver's first read waited for the client after the stop")
		}

		require.Zero(t, body.bytesRead(), "the body was read after the stop")
		require.Empty(t, rig.session.sends())
	})
}

// A body read whole is never aborted: not by a stop while the printer confirms
// the file, and not when its transfer returns. A file of no bytes is whole
// from the start.
func TestABodyReadWholeIsNeverAborted(t *testing.T) {
	t.Parallel()

	t.Run("a stop while the printer confirms the file", func(t *testing.T) {
		t.Parallel()

		rig := newStickRigWith(t, sequentialKeys)
		rig.session.landed = make(chan struct{})
		body := &abortableBody{Reader: strings.NewReader("G28\n")}

		done := make(chan error, 1)

		go func() {
			_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.gcode", 4), body)
			done <- err
		}()

		running := stickTransfer(t, rig)

		require.Eventually(t, func() bool { return rig.session.keptReader() != nil },
			time.Second, 5*time.Millisecond, "the printer did not read the file")

		require.NoError(t, rig.plane.StopTransfer(t.Context(), rig.owner, rig.id, running.TransferID))
		require.Error(t, <-done)
		require.Zero(t, body.aborts.Load(), "a body read whole was aborted")
	})

	for _, tc := range []struct {
		name string
		path string
		text string
	}{
		{name: "a file that lands", path: "usb/new.gcode", text: "G28\n"},
		{name: "a file of no bytes", path: "usb/empty.bin", text: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rig := newStickRigWith(t, sequentialKeys)
			body := &abortableBody{Reader: strings.NewReader(tc.text)}

			_, err := rig.plane.SendBody(context.WithoutCancel(t.Context()), rig.owner, rig.id,
				fileBody(tc.path, len(tc.text)), body)
			require.NoError(t, err)
			require.Zero(t, body.aborts.Load(), "a body read whole was aborted")
		})
	}
}
