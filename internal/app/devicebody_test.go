package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/authz"
	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/prusa3d/prusa-connect/internal/printfile"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpfault"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
	"github.com/prusa3d/prusa-connect/sdk/transferapi"
)

// sequentialKeys are what a printer declares when its driver reads a file
// once, from its first byte.
var sequentialKeys = connectorapi.Set{connectorapi.VerbFileUploadSequential: {Flag: true}}

// countedBody is a request body that counts what was read of it, and fails
// once it has given failAfter bytes when failAfter is set.
type countedBody struct {
	inner     io.Reader
	read      int
	failAfter int
}

func (b *countedBody) Read(p []byte) (int, error) {
	if b.failAfter > 0 && b.read >= b.failAfter {
		return 0, errors.New("the client went away")
	}

	if b.failAfter > 0 && len(p) > b.failAfter-b.read {
		p = p[:b.failAfter-b.read]
	}

	n, err := b.inner.Read(p)
	b.read += n

	return n, err
}

func bodyOf(text string) *countedBody { return &countedBody{inner: strings.NewReader(text)} }

func fileBody(path string, size int) httpapi.DeviceFileBody {
	return httpapi.DeviceFileBody{Path: path, Size: int64(size)}
}

// longGCode is G-code text longer than the head a print name has checked.
func longGCode() string {
	return "; a print\n" + strings.Repeat("G1 X1\n", printfile.HeadSize)
}

// A file under a print name that does not start like G-code is refused before
// the printer is asked anything, so a replace deletes nothing. No more of it is
// read than its head (ADR-20261113-4ds rules 5 and 6).
func TestAFileThatIsNotAPrintIsRefusedBeforeThePrinterIsAsked(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		path string
		text string
	}{
		{name: "a program", path: "usb/part.gcode", text: "MZ\x90\x00\x03\x00\x00\x00" + strings.Repeat("\x00", 8000)},
		{name: "a web page", path: "usb/part.gcode", text: "<!doctype html><html><body>part</body></html>\n"},
		{name: "text with no G-code", path: "usb/part.bgcode", text: strings.Repeat("a line of notes\n", 1000)},
		{name: "nothing", path: "usb/part.gcode", text: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rig := newStickRigWith(t, sequentialKeys)
			body := bodyOf(tc.text)
			upload := fileBody(tc.path, len(tc.text))
			upload.Replace = true

			_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, upload, body)
			require.True(t, fault.HasCode(err, fault.StorageNotAPrintFile.Code()), "got %v", err)
			require.LessOrEqual(t, body.read, printfile.HeadSize)
			require.Zero(t, rig.session.asked, "the printer was asked about the name")
			require.Empty(t, rig.session.deletes(), "the printer's file was deleted")
			require.Empty(t, rig.session.sends())
			require.Empty(t, rig.plane.transfers.running("device:"+rig.id))
		})
	}
}

// A path a printer would store under another name is refused before the
// printer is asked anything, on the straight route, on a send and on a print
// from a storage. The straight route reads none of its body. The file is
// G-code, so it is the name that is refused.
func TestAPathAPrinterWouldShortenIsRefusedBeforeThePrinterIsAsked(t *testing.T) {
	t.Parallel()

	const program = "; a print\nG28\n"

	for _, path := range []string{
		"usb/part.gcode/", "usb/part.gcode.", "usb/part.bgcode ", "usb/part.gcode\t", "usb/part.gcode\u00a0",
		"usb/part.gcode\x00.txt", " usb/part.gcode",
	} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			rig := newStickRigWith(t, sequentialKeys)
			body := bodyOf(program)

			_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody(path, len(program)), body)
			require.True(t, fault.HasCode(err, httpfault.CodeRequestInvalid()), "got %v", err)
			require.Zero(t, body.read)

			_, err = rig.plane.Send(t.Context(), rig.owner, rig.id,
				httpapi.DeviceUpload{Storage: "bench", Source: "part.gcode", Path: path, KeepBoth: true})
			require.True(t, fault.HasCode(err, httpfault.CodeRequestInvalid()), "got %v", err)

			_, err = rig.plane.Print(t.Context(), rig.owner, rig.id,
				httpapi.DevicePrint{Storage: "bench", Source: "part.gcode", Path: path})
			require.True(t, fault.HasCode(err, httpfault.CodeRequestInvalid()), "got %v", err)

			require.Zero(t, rig.session.asked, "the printer was asked about the name")
			require.Empty(t, rig.session.sends())
			require.Empty(t, rig.session.given(), "the printer was given a command")
			require.Empty(t, rig.plane.transfers.running("device:"+rig.id))
		})
	}
}

// A print file reaches the printer whole, its checked head included, and a
// file under any other name is sent as it is.
func TestAFileReachesThePrinterWholeOnceItsHeadIsChecked(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		path string
		text string
	}{
		{name: "G-code longer than the head", path: "usb/new.gcode", text: longGCode()},
		{name: "binary G-code", path: "usb/new.bgcode", text: "GCDE\x01\x00\x00\x00" + strings.Repeat("\x00\x07", 3000)},
		{name: "G-code shorter than the head", path: "usb/new.g", text: "G28\n"},
		{name: "a firmware image", path: "usb/new.bbf", text: "\x00\x01" + strings.Repeat("\xff", 5000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rig := newStickRigWith(t, sequentialKeys)

			transfer, err := rig.plane.SendBody(
				t.Context(), rig.owner, rig.id, fileBody(tc.path, len(tc.text)), bodyOf(tc.text),
			)
			require.NoError(t, err)
			require.Equal(t, "done", transfer.State)
			require.Equal(t, []string{tc.text}, rig.session.read)
		})
	}
}

// A printer whose driver reads once gets the body as it came, and the record
// names no storage.
func TestASequentialDriverGetsTheBodyOnce(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	body := bodyOf("G28\n")

	transfer, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.gcode", 4), body)
	require.NoError(t, err)
	require.Equal(t, "usb/new.gcode", transfer.Path)
	require.Equal(t, "done", transfer.State)
	require.Empty(t, transfer.Storage)
	require.Empty(t, transfer.Source)
	require.Equal(t, []string{"G28\n"}, rig.session.read)
	require.Equal(t, []string{"usb/new.gcode"}, rig.session.sends())
}

// No file lands on a storage of the server, during the transfer or after it.
func TestNothingLandsInAStorageOnTheWay(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	before := filesUnder(t, rig.root)

	rig.session.landed = make(chan struct{})

	done := make(chan error, 1)

	go func() {
		_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.gcode", 4), bodyOf("G28\n"))
		done <- err
	}()

	require.Eventually(t, func() bool { return len(rig.plane.transfers.running("device:"+rig.id)) == 1 },
		time.Second, 5*time.Millisecond, "the transfer did not start")
	require.Equal(t, before, filesUnder(t, rig.root), "a file landed on the storage during the transfer")

	close(rig.session.landed)
	require.NoError(t, <-done)
	require.Equal(t, before, filesUnder(t, rig.root), "a file landed on the storage after the transfer")
}

// A driver that opens the file a second time breaks its promise, and the
// transfer fails with nothing left on the printer.
func TestASecondOpenFailsTheTransfer(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	rig.session.reopen = true

	_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.gcode", 4), bodyOf("G28\n"))
	require.ErrorIs(t, err, connectorapi.ErrContentSequential)
	require.Empty(t, rig.session.sends())
	require.Empty(t, rig.plane.transfers.running("device:"+rig.id), "the transfer was left open")
}

// A printer that refuses the file before it opens it reads none of the body.
// The host has read the head of a file under a print name, and nothing more.
func TestARefusalBeforeTheOpenReadsNoMoreThanTheHead(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		path string
		read int
	}{
		{path: "usb/new.gcode", read: printfile.HeadSize},
		{path: "usb/new.bbf", read: 0},
	} {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()

			rig := newStickRigWith(t, sequentialKeys)
			rig.session.room = 2
			text := longGCode()
			body := bodyOf(text)

			_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody(tc.path, len(text)), body)
			require.ErrorIs(t, err, connectorapi.ErrTransferRefused)
			require.Equal(t, tc.read, body.read)
			require.Empty(t, rig.session.read)
		})
	}
}

// A printer without the key is refused before anything is read, and before
// the printer is asked about the name.
func TestAPrinterWithoutTheKeyIsRefusedUnread(t *testing.T) {
	t.Parallel()

	rig := newStickRig(t)
	body := bodyOf("G28\n")

	_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/part.gcode", 4), body)
	require.True(t, fault.HasCode(err, connectorapi.CapabilityNotSupported.Code()), "got %v", err)
	require.Zero(t, body.read)
	require.Empty(t, rig.session.sends())
}

// A name the printer holds is refused with no more of the body read than its
// head, and keep_both lands the file at a free name.
func TestATakenNameIsRefusedAfterTheHeadAndKeepBothLandsAtAFreeName(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	text := longGCode()
	body := bodyOf(text)

	_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/part.gcode", len(text)), body)
	require.True(t, fault.HasCode(err, fault.PrinterFileNameTaken.Code()), "got %v", err)
	require.Equal(t, printfile.HeadSize, body.read)
	require.Empty(t, rig.session.read)

	both := fileBody("usb/part.gcode", 4)
	both.KeepBoth = true

	transfer, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, both, bodyOf("G28\n"))
	require.NoError(t, err)
	require.Equal(t, "usb/part[1].gcode", transfer.Path)
	require.Empty(t, rig.session.deletes())
}

// A new file on a printer takes operate on the printer and write_storage, as
// it does through a storage. A person with only one of the two is refused
// unread.
func TestAnUploadToAPrinterTakesOperateAndWriteStorage(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	require.NoError(t, rig.plane.graph.Write(t.Context(),
		tuple(t, authz.TypeDevice, rig.id, authz.RelOperator, "user:hand")))
	require.NoError(t, rig.plane.graph.Write(t.Context(),
		tuple(t, authz.TypeResourceKind, ref.KindStorage.String(), authz.RelOperator, "user:writer")))

	body := bodyOf("G28\n")

	_, err := rig.plane.SendBody(t.Context(), "user:hand", rig.id, fileBody("usb/new.gcode", 4), body)

	var refused *fault.Fault
	require.ErrorAs(t, err, &refused, "an operator of the printer alone")
	require.Equal(t, "core.auth/ACCESS_DENIED", refused.Code().String())
	require.Zero(t, body.read)

	body = bodyOf("G28\n")

	_, err = rig.plane.SendBody(t.Context(), "user:writer", rig.id, fileBody("usb/new.gcode", 4), body)
	require.Error(t, err, "a writer of the storages who may not operate the printer")
	require.Zero(t, body.read)

	require.NoError(t, rig.plane.graph.Write(t.Context(),
		tuple(t, authz.TypeDevice, rig.id, authz.RelOperator, "user:writer")))

	_, err = rig.plane.SendBody(t.Context(), "user:writer", rig.id, fileBody("usb/new.gcode", 4), bodyOf("G28\n"))
	require.NoError(t, err)
}

// A client that goes away before the last byte ends the transfer as failed,
// and the printer keeps nothing.
func TestAClientLeavingMidBodyFailsTheTransfer(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	body := bodyOf("G28\nG1 X10\n")
	body.failAfter = 4

	_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.gcode", 11), body)

	carried, ok := errors.AsType[*fault.Fault](err)
	require.True(t, ok, "got %v", err)
	require.Equal(t, connectorapi.TransferFailed.Code(), carried.Code())
	require.Equal(t, "request_ended", paramOf(t, carried, "event"))
	require.Empty(t, rig.session.sends())
	require.Empty(t, rig.plane.transfers.running("device:"+rig.id), "the transfer was left open")
}

// A body shorter than its stated length is a failure, never a shorter file.
func TestAShortBodyFailsTheTransfer(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)

	_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.gcode", 40), bodyOf("G28\n"))
	require.True(t, fault.HasCode(err, connectorapi.TransferFailed.Code()), "got %v", err)
	require.Empty(t, rig.session.sends())
}

// A client that goes away after the last byte does not end the transfer: the
// printer still confirms the file.
func TestATransferWhoseLastByteArrivedOutlivesItsClient(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	rig.session.landed = make(chan struct{})

	caller, leave := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() {
		_, err := rig.plane.SendBody(caller, rig.owner, rig.id, fileBody("usb/new.gcode", 4), bodyOf("G28\n"))
		done <- err
	}()

	require.Eventually(t, func() bool { return len(rig.plane.transfers.running("device:"+rig.id)) == 1 },
		time.Second, 5*time.Millisecond, "the transfer did not start")

	leave()
	close(rig.session.landed)

	require.NoError(t, <-done)
	require.Equal(t, []string{"usb/new.gcode"}, rig.session.sends())
}

// The stop route ends a transfer of a body as it ends any other.
func TestTheStopRouteEndsAnUploadToAPrinter(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	rig.session.hold = make(chan struct{})

	done := make(chan error, 1)

	go func() {
		_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.gcode", 4), bodyOf("G28\n"))
		done <- err
	}()

	var running []transferapi.Record

	require.Eventually(t, func() bool {
		running = rig.plane.transfers.running("device:" + rig.id)

		return len(running) == 1
	}, time.Second, 5*time.Millisecond, "the transfer did not start")

	require.NoError(t, rig.plane.StopTransfer(t.Context(), rig.owner, rig.id, running[0].TransferID))

	carried, ok := errors.AsType[*fault.Fault](<-done)
	require.True(t, ok)
	require.Equal(t, "stopped", paramOf(t, carried, "event"))
	require.Empty(t, rig.session.sends())
}

// filesUnder is every file under root, relative to it.
func filesUnder(t *testing.T, root string) []string {
	t.Helper()

	var found []string

	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}

		rel, relErr := filepath.Rel(root, path)
		found = append(found, rel)

		return relErr
	})
	require.NoError(t, err)

	return found
}

// A driver that returns before it read the whole file did not land it, and
// the transfer fails.
func TestADriverThatReadsPartOfTheFileFailsTheTransfer(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	rig.session.readOnly = 2

	_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.gcode", 4), bodyOf("G28\n"))

	carried, ok := errors.AsType[*fault.Fault](err)
	require.True(t, ok, "got %v", err)
	require.Equal(t, connectorapi.TransferFailed.Code(), carried.Code())
	require.Equal(t, "not_read", paramOf(t, carried, "event"))
}

// A driver that panics is answered as a stopped driver, and the printer is
// free for the next transfer.
func TestADriverThatPanicsOnABodyFreesThePrinter(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)
	rig.session.panics = true

	_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.gcode", 4), bodyOf("G28\n"))
	require.Error(t, err)
	require.Empty(t, rig.plane.transfers.running("device:"+rig.id), "the panic left the printer busy")

	rig.session.panics = false

	_, err = rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.gcode", 4), bodyOf("G28\n"))
	require.NoError(t, err)
}

// The body opens once, at offset 0, and nothing reads it after its transfer
// returned.
func TestABodyOpensOnceFromItsStartAndNotAfterItsTransfer(t *testing.T) {
	t.Parallel()

	content := newBodyContent("usb/new.gcode", strings.NewReader("G28\n"), 4)

	_, err := content.Open(t.Context(), 3)
	require.ErrorIs(t, err, connectorapi.ErrContentSequential, "an open past offset 0 was served")

	reader, err := content.Open(t.Context(), 0)
	require.NoError(t, err)

	_, err = content.Open(t.Context(), 0)
	require.ErrorIs(t, err, connectorapi.ErrContentSequential, "a second open was served")

	first := make([]byte, 2)
	_, err = io.ReadFull(reader, first)
	require.NoError(t, err)

	content.close()

	_, err = reader.Read(make([]byte, 2))
	require.ErrorIs(t, err, errBodyClosed, "the body was read after its transfer returned")
}

// replace deletes the printer's file once every check passed, and the body
// lands at the same name.
func TestReplaceLandsTheBodyWhereThePrintersFileWas(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)

	replacing := fileBody("usb/part.gcode", 4)
	replacing.Replace = true

	transfer, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, replacing, bodyOf("G28\n"))
	require.NoError(t, err)
	require.Equal(t, "usb/part.gcode", transfer.Path)
	require.Equal(t, []string{"usb/part.gcode"}, rig.session.deletes())
	require.Equal(t, []string{"G28\n"}, rig.session.read)
}

// A reader a driver keeps after its send returned reads nothing more of the
// request: the HTTP server allows no read once the handler returns.
func TestABodyIsClosedOnceItsTransferReturns(t *testing.T) {
	t.Parallel()

	rig := newStickRigWith(t, sequentialKeys)

	_, err := rig.plane.SendBody(t.Context(), rig.owner, rig.id, fileBody("usb/new.gcode", 4), bodyOf("G28\n"))
	require.NoError(t, err)

	rig.session.mu.Lock()
	kept := rig.session.kept
	rig.session.mu.Unlock()

	_, err = kept.Read(make([]byte, 1))
	require.ErrorIs(t, err, errBodyClosed)
}
