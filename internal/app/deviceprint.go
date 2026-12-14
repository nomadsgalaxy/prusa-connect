package app

// Printing a file in one call. The HTTP route and the module wire both arrive
// here, so the transfer and the start command are composed once.

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/prusa3d/prusa-connect/internal/authz"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/deviceapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// detachedPrintBudget bounds a print the caller has stopped waiting for. The
// transfer, the start command and everything between them run inside it, and a
// file that has not reached the printer by then is abandoned with the transfer
// recorded as failed.
//
// It exists because the caller's context is gone: a module that asked for a
// print and was answered cannot cancel one, so something has to end the work.
// Stopping a transfer before it expires is the stop route's job.
const detachedPrintBudget = 2 * time.Hour

// maxDetachedPrints is how many prints this server relays at once with nobody
// waiting for them.
//
// A caller that asked for a print is answered as soon as the transfer opens,
// and the relay and the start command then run on a goroutine of this plane's
// own for up to detachedPrintBudget. Nothing on the caller's side slows it
// down: it can ask again the moment it is answered. Without a limit a module
// asking in a loop would put a goroutine and an open file on this server for
// every ask. A caller over HTTP that waits for its own upload is not counted
// here, because the HTTP server already bounds how many requests it holds.
const maxDetachedPrints = 16

// claimDetached takes one of the places for a print nobody is waiting for, and
// reports whether there was one free.
func (r *transferRegister) claimDetached() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.detached >= maxDetachedPrints {
		return false
	}

	r.detached++

	return true
}

// releaseDetached gives one place back, once the print has ended. A release
// with nothing claimed changes nothing, so a caller that releases twice cannot
// lift the limit.
func (r *transferRegister) releaseDetached() {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.detached > 0 {
		r.detached--
	}
}

// Print relays a file onto a printer and starts it.
//
// It composes the two operations that already exist rather than reaching past
// them: Send relays the bytes and Command starts the print, and both run their
// own permission checks in that order. So a caller who may not write to the
// machine is refused before anything is transferred, and this is not a second
// door onto either.
//
// It returns when the printer has answered the start command, or when the
// caller stops waiting. A caller that leaves while the file moves still gets
// the print it asked for: the relay and the start command run on together, as
// outliveCaller says.
func (d *devices) Print(
	ctx context.Context, principal string, id string, request httpapi.DevicePrint,
) (httpapi.DevicePrintResult, error) {
	return outliveCaller(ctx, d, id, request.Path, func(relaying context.Context) (httpapi.DevicePrintResult, error) {
		return d.printing(relaying, principal, id, request, nil, true)
	})
}

// printing is Print, telling opened the transfer as soon as its record is
// written. opened is nil for a caller that waits for the whole print. Without
// start it only lands the file, and sends no start command.
func (d *devices) printing(
	ctx context.Context, principal string, id string, request httpapi.DevicePrint,
	opened func(httpapi.DeviceTransfer), start bool,
) (httpapi.DevicePrintResult, error) {
	if err := httpapi.ValidatePrint(request); err != nil {
		return httpapi.DevicePrintResult{}, err
	}

	out := httpapi.DevicePrintResult{Path: request.Path}

	if request.Size > 0 {
		if err := d.holdsFile(ctx, principal, id, request.Path, request.Size); err != nil {
			return httpapi.DevicePrintResult{}, err
		}
	}

	if request.Storage != "" {
		transfer, err := d.send(ctx, principal, id, request.Upload(), opened, true)

		switch {
		case errors.Is(err, errHeldSame):
			// The printer holds this file already, so the print starts on it.
		case err != nil:
			return httpapi.DevicePrintResult{}, err
		default:
			out.Transfer = &transfer
			// keep_both may have sent it under a free name.
			out.Path = transfer.Path
		}
	}

	if !start {
		return out, nil
	}

	result, err := d.Command(ctx, principal, id, httpapi.PrinterCommand{
		Verb: httpapi.StartPrintVerb,
		Args: map[string]string{httpapi.StartPrintPathArgument: out.Path},
	})
	if err != nil {
		return httpapi.DevicePrintResult{}, err
	}

	out.Command = result

	return out, nil
}

// holdsFile refuses a file the printer does not hold at that size. The held
// listing of its folder answers when it names the file, and the printer is
// asked when it does not. A printer that says the path names no file holds no
// file there that this print can start, and a folder has no size to match.
// Every other refusal, such as a printer
// in its error state, keeps the printer's reason.
//
// The question does not wait for the picture questions, so a print is not held
// behind the pictures a page is loading.
func (d *devices) holdsFile(ctx context.Context, principal string, id string, path string, size int64) error {
	entry, err := d.reachLive(ctx, principal, id, authz.ActionOperate)
	if err != nil {
		return err
	}

	held := d.listedVersion(id, path).size
	if held == 0 {
		listing, asked := entry.session.List(ctx, path)
		if errors.Is(asked, connectorapi.ErrNothingAtPath) {
			return noFileOfSize(path)
		}

		if asked != nil {
			return asked
		}

		held = listing.Directory.Size
	}

	if held != size {
		return noFileOfSize(path)
	}

	return nil
}

// noFileOfSize is the refusal of a print whose file the printer does not hold
// at the size the request named.
func noFileOfSize(path string) error {
	return fault.StorageFileNotFound.
		New("the printer holds no file of that name and size").
		With(fault.StringParam("path", path))
}

// StartPrint begins a print and answers once the transfer has opened.
//
// A print of a file the printer already holds moves nothing, so that one runs
// here and answers what the machine made of the start command. A print from a
// storage answers with the transfer's id, and the relay and the start command
// then run on a goroutine of this plane's own, under detachedPrintBudget.
//
// Both permissions are decided before anything is detached, so a caller who may
// not operate the printer or may not read the storage is told so rather than
// being answered and refused out of sight. The detached half checks them again,
// because Send and Command are the same calls the HTTP route makes.
//
// Two limits hold how much a caller can start. One printer fetches one file at
// a time, which the transfer register holds, and this server relays at most
// maxDetachedPrints files with nobody waiting for them. Over either, the answer
// is core.printer/TRANSFER_BUSY and the caller may ask again.
func (d *devices) StartPrint(
	ctx context.Context, principal string, id string, request httpapi.DevicePrint,
) (httpapi.DevicePrintResult, error) {
	return d.startDetached(ctx, principal, id, request, true)
}

// StartSend is StartPrint without the start command: it lands a file from a
// storage on the printer and answers once the transfer has opened. A printer
// that already holds the file answers with no transfer.
func (d *devices) StartSend(
	ctx context.Context, principal string, id string, request httpapi.DevicePrint,
) (httpapi.DevicePrintResult, error) {
	if request.Storage == "" {
		return httpapi.DevicePrintResult{}, fmt.Errorf("%w: a send names the storage the file comes from",
			deviceapi.ErrInvalidQuery)
	}

	return d.startDetached(ctx, principal, id, request, false)
}

// startDetached is StartPrint and StartSend.
func (d *devices) startDetached(
	ctx context.Context, principal string, id string, request httpapi.DevicePrint, start bool,
) (httpapi.DevicePrintResult, error) {
	if err := httpapi.ValidatePrint(request); err != nil {
		return httpapi.DevicePrintResult{}, err
	}

	// A file the printer already holds moves nothing, so the only thing to do
	// is to start it. A send never starts a file, so it is refused here too,
	// and not only by the caller.
	if request.Storage == "" {
		if !start {
			return httpapi.DevicePrintResult{}, fmt.Errorf("%w: a send names the storage the file comes from",
				deviceapi.ErrInvalidQuery)
		}

		return d.printing(ctx, principal, id, request, nil, true)
	}

	if _, err := d.reachLive(ctx, principal, id, authz.ActionOperate); err != nil {
		return httpapi.DevicePrintResult{}, err
	}

	if err := permitStorageContents(ctx, d.graph, principal, authz.ActionReadStorage); err != nil {
		return httpapi.DevicePrintResult{}, err
	}

	if !d.transfers.claimDetached() {
		return httpapi.DevicePrintResult{}, connectorapi.TransferBusy.
			New("this server is already relaying as many files as it takes at once").
			With(fault.StringParam("path", request.Path)).
			Wrap(connectorapi.ErrTransferBusy)
	}

	// Buffered, so the goroutine never blocks on a caller that has gone.
	// printed answers a print of a file the printer already held, which opens
	// no transfer.
	started := make(chan httpapi.DeviceTransfer, 1)
	failed := make(chan error, 1)
	printed := make(chan httpapi.DevicePrintResult, 1)

	// Detached from the caller's context and bounded by its own deadline: the
	// caller is answered while the file is still moving, so its context is gone
	// long before the transfer is.
	relaying, stop := context.WithTimeout(context.WithoutCancel(ctx), detachedPrintBudget)

	go func() {
		transfer := ""

		defer d.transfers.releaseDetached()
		defer stop()

		// A driver is code this project did not write, and a panic in it comes
		// up through the relay to the top of this goroutine. Nothing above a
		// goroutine catches one, so the process would end and every printer
		// this server holds would go with it. It is written down here and goes
		// no further. The record of the transfer is already closed by the relay.
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}

			// The caller is answered as well, for a panic raised before the
			// transfer opened. One that comes later finds the caller gone and
			// the buffered place free, so neither send waits.
			select {
			case failed <- driverStopped(request.Path):
			default:
			}

			// The stack is written beside the panic value, because this
			// goroutine is the only place that still holds where the driver
			// stopped.
			d.log.ErrorContext(relaying, "a driver stopped while relaying a print",
				"device_id", id, "transfer_id", transfer, "storage", request.Storage,
				"path", request.Path, "panic", fmt.Sprint(recovered),
				"stack", string(debug.Stack()))
		}()

		result, err := d.printing(relaying, principal, id, request, func(opened httpapi.DeviceTransfer) {
			transfer = opened.TransferID
			started <- opened
		}, start)
		if err == nil && transfer == "" {
			printed <- result
		}

		printSettled(relaying, d.log, request.Storage, request.Source, err)

		if err != nil {
			failed <- err

			d.log.WarnContext(relaying, "a transfer started for a module did not finish",
				"device_id", id, "storage", request.Storage, "path", request.Path, "error", err.Error())
		}
	}()

	select {
	case transfer := <-started:
		return httpapi.DevicePrintResult{Path: transfer.Path, Transfer: &transfer}, nil
	case result := <-printed:
		return result, nil
	case err := <-failed:
		return httpapi.DevicePrintResult{}, err
	case <-ctx.Done():
		return httpapi.DevicePrintResult{}, ctx.Err()
	}
}
