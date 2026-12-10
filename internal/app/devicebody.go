package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/prusa3d/prusa-connect/internal/authz"
	"github.com/prusa3d/prusa-connect/internal/printfile"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// errBodyClosed refuses a read of a request body after its transfer returned.
// The HTTP server allows no read once the handler returns.
var errBodyClosed = errors.New("the request that carried the file has ended")

// SendBody puts the file a request carries onto a printer whose driver reads a
// file once, from its first byte.
//
// It takes operate on the printer and write_storage on the storage kind, the
// grants a new file needs on its way through a storage. No storage is read or
// written here. The printer's key is checked before any of the body is read.
// Then, for a file under a print name, the head is read. A head that does not
// start like G-code is refused as a temporary copy is (ADR-20261113-4ds rule
// 5), before the printer is asked anything (rule 6). Every later refusal
// before the driver opens the body reads no more than that head.
//
// The transfer runs on the caller's goroutine, because the HTTP server allows
// no read of a body once its handler returns. A client that goes away fails
// the body's next read, so the transfer ends while the body still moves. Once
// the last byte arrived the caller's context no longer ends it: the work runs
// under relayDeadline, as a relay does.
func (d *devices) SendBody(
	ctx context.Context, principal string, id string, upload httpapi.DeviceFileBody, body io.Reader,
) (transfer httpapi.DeviceTransfer, err error) {
	landing := httpapi.DeviceUpload{Path: upload.Path, Replace: upload.Replace, KeepBoth: upload.KeepBoth}
	if err = httpapi.ValidateUpload(landing); err != nil {
		return httpapi.DeviceTransfer{}, err
	}

	entry, err := d.reachLive(ctx, principal, id, authz.ActionOperate)
	if err != nil {
		return httpapi.DeviceTransfer{}, err
	}

	if err = permitStorageContents(ctx, d.graph, principal, authz.ActionWriteStorage); err != nil {
		return httpapi.DeviceTransfer{}, err
	}

	if err = entry.session.Sequential(); err != nil {
		return httpapi.DeviceTransfer{}, err
	}

	relaying, stop := context.WithDeadline(context.WithoutCancel(ctx), relayDeadline(ctx, time.Now()))
	defer stop()

	content := newBodyContent(upload.Path, body, upload.Size)
	defer content.close()

	if printfile.IsPrintName(upload.Path) {
		if err = content.refuseNotPrint(); err != nil {
			return httpapi.DeviceTransfer{}, err
		}
	}

	// A driver panic stops here, on the request's goroutine, as it stops in
	// outliveCaller. deliver has already closed the record.
	defer func() {
		if recovered := recover(); recovered != nil {
			transfer, err = httpapi.DeviceTransfer{}, d.driverPanicked(relaying, id, upload.Path, recovered)
		}
	}()

	// A driver that returns before it read the whole file did not land it.
	send := func(sending context.Context, up connectorapi.Upload) error {
		if sendErr := entry.session.SendSequential(sending, up); sendErr != nil {
			return sendErr
		}

		return content.unread()
	}

	return d.deliver(relaying, principal, entry, id, landing, content, nil, false, send)
}

// bodyContent is the body of a request, offered to a printer as a content that
// opens once, from its start. Only a driver that declares
// VerbFileUploadSequential is given one.
//
// A body that ends before its stated length, or fails to read, is an error and
// never a shorter file, so the driver leaves nothing on the printer.
type bodyContent struct {
	path string
	size int64

	mu     sync.Mutex
	body   io.Reader
	opened bool
	closed bool
	read   int64
	// head is what refuseNotPrint read and the driver has not, given back
	// first so the printer gets every byte the request carried.
	head []byte
}

func newBodyContent(path string, body io.Reader, size int64) *bodyContent {
	return &bodyContent{path: path, body: body, size: size}
}

// Size is the length the request stated.
func (c *bodyContent) Size() int64 { return c.size }

// Open returns the body from its start, once.
func (c *bodyContent) Open(_ context.Context, offset int64) (io.ReadCloser, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.opened || c.closed || offset != 0 {
		return nil, fmt.Errorf("open the request body at offset %d: %w", offset, connectorapi.ErrContentSequential)
	}

	c.opened = true

	return io.NopCloser(bodyReader{content: c}), nil
}

// refuseNotPrint reads the head of the body and refuses a body that does not
// start like G-code. A body shorter than the head is read whole. The head is
// kept for the driver, which reads it first.
func (c *bodyContent) refuseNotPrint() error {
	head := make([]byte, min(c.size, printfile.HeadSize))
	if _, err := io.ReadFull(bodyReader{content: c}, head); err != nil {
		return err
	}

	if !printfile.HeadLooksPrintable(head) {
		return notAPrintFile(fault.StringParam("path", c.path))
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.head = head

	return nil
}

// close ends every later read. It waits for a read in progress, so no read of
// the body runs once the transfer has returned.
func (c *bodyContent) close() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.closed = true
}

func (c *bodyContent) readBody(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return 0, errBodyClosed
	}

	if len(c.head) > 0 {
		n := copy(p, c.head)
		c.head = c.head[n:]

		return n, nil
	}

	left := c.size - c.read
	if left <= 0 {
		return 0, io.EOF
	}

	if int64(len(p)) > left {
		p = p[:left]
	}

	n, err := c.body.Read(p)
	c.read += int64(n)

	switch {
	case err == nil:
		return n, nil
	case errors.Is(err, io.EOF) && c.read == c.size:
		return n, io.EOF
	default:
		return n, c.ended(err)
	}
}

// unread fails a transfer whose driver returned before it read the whole
// body.
func (c *bodyContent) unread() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.read == c.size && len(c.head) == 0 {
		return nil
	}

	return connectorapi.TransferFailed.
		New("the printer's driver did not read the whole file").
		With(
			fault.StringParam("path", c.path),
			fault.StringParam("event", "not_read"),
			fault.StringParam("reason", "the printer's driver ended before the whole file was read"),
		)
}

// ended is the failure of a body that stopped before its stated length.
func (c *bodyContent) ended(cause error) error {
	return connectorapi.TransferFailed.
		New("the request ended before the whole file arrived").
		With(
			fault.StringParam("path", c.path),
			fault.StringParam("event", "request_ended"),
			fault.StringParam("reason", "the upload stopped before the whole file arrived"),
		).
		Wrap(cause)
}

type bodyReader struct{ content *bodyContent }

func (r bodyReader) Read(p []byte) (int, error) { return r.content.readBody(p) }
