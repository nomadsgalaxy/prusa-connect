package app

// The steps a file takes onto a printer once its content is known. A stored
// file and a request body take the same steps: the name check, the transfer
// record and the send.

import (
	"context"
	"fmt"
	"time"

	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// deliver puts content on a printer the caller may operate, at upload.Path,
// and records the transfer while it runs. Storage and Source of upload only
// name the file in the record.
func (d *devices) deliver(
	ctx context.Context, principal string, entry *device, id string, upload httpapi.DeviceUpload,
	content connectorapi.Content, opened func(httpapi.DeviceTransfer), reuse bool,
	send func(context.Context, connectorapi.Upload) error,
) (httpapi.DeviceTransfer, error) {
	// Only asked here. A replace deletes the printer's file below, once every
	// check that can still refuse the send has passed.
	replacing, at, err := d.destination(ctx, entry, id, upload, content, reuse)
	if err != nil {
		return httpapi.DeviceTransfer{}, err
	}

	// keep_both may have moved the file to a free name. Every step below, the
	// record and the event stream included, names the path it lands at.
	upload.Path = at

	// The transfer runs under a context of this plane's own, derived from the
	// caller's. Cancelling it is how another request stops a transfer: the
	// goroutine that is blocked in Send is the only one that can end it, and
	// this is the handle the stop route pulls.
	sending, cancel := context.WithCancel(ctx)
	defer cancel()

	record, err := d.beginTransferRecord(ctx, principal, id, upload, content.Size(), cancel)
	if err != nil {
		return httpapi.DeviceTransfer{}, err
	}

	if opened != nil {
		opened(transferOf(record.snapshot()))
	}

	began := time.Now()

	// The register holds one transfer per machine, so a record left behind by
	// a driver that panics refuses every later transfer to that printer for as
	// long as the process runs. Closing it here is what keeps the printer free.
	// The panic then goes on to the goroutine the relay runs on, whose own
	// recovery writes it down: outliveCaller's for a caller over HTTP, and
	// StartPrint's for a print nobody is waiting for.
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}

		d.settleAfterPanic(ctx, record, upload.Path, time.Since(began))

		panic(recovered)
	}()

	entry.stopPrefetch()

	// The last step before the bytes leave, with the printer's slot already
	// held, so nothing this server decides can refuse the send after the
	// printer's file is gone.
	if replacing != "" {
		d.copies.forget(id, upload.Path)

		if deleteErr := entry.session.DeleteFile(sending, replacing); deleteErr != nil {
			err = fmt.Errorf("replace %s on the printer: %w", replacing, deleteErr)
		} else if replacing != upload.Path {
			d.fileChanged(entry, connectorapi.VerbDeleteFile, replacing, nil, nil)
		}
	}

	if err == nil {
		err = send(sending, connectorapi.Upload{
			Path:     upload.Path,
			Content:  content,
			Progress: d.reportProgress(ctx, record),
		})
	}

	d.settleTransferRecord(ctx, record, err, time.Since(began))

	if err != nil {
		d.fileChanged(entry, verbSend, upload.Path, nil, err)
	}

	if refusedAsHeld(err) {
		return httpapi.DeviceTransfer{}, nameTaken(id, upload.Path, false)
	}

	if err != nil {
		d.copies.forget(id, upload.Path)

		return httpapi.DeviceTransfer{}, sendFailure(upload, record, err)
	}

	// The copy as the printer reports it now is what a later print of the same
	// file is held to, and what its folder's held listing gains. A printer
	// that does not say has still reported the transfer finished, so the
	// folder gains the file as sent rather than being read whole again.
	asked, done := context.WithTimeout(ctx, landedAskBudget)
	landed, found := heldAt(asked, entry, upload.Path)

	done()

	if found {
		d.copies.remember(id, upload, identityOfContent(content), landed)
	} else {
		landed = connectorapi.File{Size: content.Size()}
	}

	d.fileChanged(entry, verbSend, upload.Path, &landed, nil)

	return transferOf(record.snapshot()), nil
}
