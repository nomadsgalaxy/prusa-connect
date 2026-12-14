package echo

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// chunkBytes is how much of a file one write to the device carries, and so how
// often a transfer reports its progress.
const chunkBytes = 32 << 10

// The ways a transfer ends that the device gave no reason for. settle turns
// each into a TRANSFER_FAILED whose reasons are empty, because a reason is only
// ever the device's own (ADR-20260826-ezr rule 5). The error stays in the chain
// for the log.
var (
	errStreamEnded = errors.New("echo: the stream to the device ended before the last byte")
	errNoAnswer    = errors.New("echo: the device did not answer after the last byte")
	errTakenEarly  = errors.New("echo: the device reported the file taken before it had all of it")
)

// upload is one file on its way to the device. The device fetches its bytes
// from /content under token, and only the first fetch gets them.
type upload struct {
	token   string
	path    string
	content connectorapi.Content
	report  func(connectorapi.Progress)

	// stop closes when Send is done with the upload, which ends a stream still
	// running.
	stop chan struct{}
	// served closes when the stream returns. Send waits for it only when the
	// device claimed the bytes.
	served chan struct{}

	// claimed is read and written under the session's mu.
	claimed bool

	// sent and failure are written by the stream alone, and read by Send only
	// after served closes.
	sent    int64
	failure error
}

// Send puts one file on the device's storage.
//
// The device is told the path and the size first, on the command poll. It
// refuses, or makes room and fetches the bytes from /content, which opens the
// content once, at offset 0. It reports its file tree and then answers, so the
// name and the length are checked against that tree before Send returns.
//
// A transfer that ends before its last byte, by a read that fails or by ctx,
// cuts the stream short. The device keeps a file only when every byte arrived.
func (s *Session) Send(ctx context.Context, up connectorapi.Upload) error {
	path := strings.Trim(up.Path, "/")
	if refusal := connectorapi.RefusePathEscape(path); refusal != nil {
		return refusal
	}

	pending, err := s.beginUpload(path, up)
	if err != nil {
		return err
	}

	size := up.Content.Size()

	asked, err := s.place(ctx, connectorapi.Command{
		Verb: connectorapi.VerbFileUpload,
		Args: map[string]string{"path": path, "size": strconv.FormatInt(size, 10), "upload": pending.token},
	})

	var answer outcome
	if err == nil {
		answer, err = s.awaitAnswer(ctx, asked, pending)
	}

	// The content stays usable until Send returns, so no read of it may run
	// past this point.
	claimed := s.endUpload(pending)
	if claimed {
		<-pending.served
	}

	err = s.settle(pending, claimed, size, answer, err)
	if claimed {
		pending.progress(err == nil)
	}

	return err
}

// awaitAnswer waits for the device's answer to an upload. A stream that ends
// with an error ends the wait at once, because a device that dropped off the
// network answers nothing. After the last byte the device has the idle window
// to answer.
func (s *Session) awaitAnswer(ctx context.Context, asked *call, pending *upload) (outcome, error) {
	served := pending.served

	answerBy := time.NewTimer(s.idle)
	answerBy.Stop()

	defer answerBy.Stop()

	for {
		select {
		case answer := <-asked.result:
			return answer, nil
		case <-ctx.Done():
			s.abandon(asked.id)

			return outcome{}, fmt.Errorf("echo: waiting for %s: %w", asked.cmd.Verb, ctx.Err())
		case <-s.done:
			s.abandon(asked.id)

			return outcome{}, fmt.Errorf("echo: %s: %w", asked.cmd.Verb, ErrSessionClosed)
		case <-served:
			// A closed channel stays ready, so it is read once.
			served = nil

			if pending.failure != nil {
				s.abandon(asked.id)

				return outcome{}, errStreamEnded
			}

			answerBy.Reset(s.idle)
		case <-answerBy.C:
			s.abandon(asked.id)

			return outcome{}, errNoAnswer
		}
	}
}

// settle is how a transfer ended, from the device's answer and what the stream
// saw.
func (s *Session) settle(pending *upload, claimed bool, size int64, answer outcome, askErr error) error {
	switch {
	case errors.Is(askErr, errStreamEnded), errors.Is(askErr, errNoAnswer):
		return transferFailed(pending, "", "", askErr)
	case askErr != nil:
		return askErr
	case !answer.result.OK && !claimed:
		return connectorapi.TransferRefused.
			New("the device would not take the file").
			With(
				fault.StringParam("path", pending.path),
				fault.StringParam("machine_reason", answer.result.MachineReason),
				fault.StringParam("reason", answer.reason),
			).
			Wrap(connectorapi.ErrTransferRefused)
	case !answer.result.OK:
		return transferFailed(pending, answer.result.MachineReason, answer.reason, nil)
	case !claimed || pending.failure != nil || pending.sent != size:
		return transferFailed(pending, "", "", errTakenEarly)
	}

	return s.confirmLanded(pending.path, size)
}

// transferFailed wraps what the stream saw and why the transfer ended, so a read
// that failed stays in the chain. The reasons are the device's, and empty when
// it sent none.
func transferFailed(pending *upload, machineReason, reason string, why error) error {
	cause := errors.Join(connectorapi.ErrTransferFailed, pending.failure, why)

	return connectorapi.TransferFailed.
		New("the transfer did not finish").
		With(
			fault.StringParam("path", pending.path),
			fault.StringParam("machine_reason", machineReason),
			fault.StringParam("reason", reason),
		).
		Wrap(cause)
}

// confirmLanded checks the name and the length in the tree the device reported
// before it answered.
func (s *Session) confirmLanded(path string, size int64) error {
	file, found := s.heldFile(path)
	if found && file.Size == size {
		return nil
	}

	seen := "absent"
	if found {
		seen = strconv.FormatInt(file.Size, 10)
	}

	return connectorapi.TransferNotOnStorage.
		New("the device reported the transfer finished and the file is not on its storage").
		With(
			fault.StringParam("path", path),
			fault.StringParam("expected_size", strconv.FormatInt(size, 10)),
			fault.StringParam("found", seen),
		).
		Wrap(connectorapi.ErrTransferFailed)
}

// beginUpload holds the session's one transfer slot for up.
func (s *Session) beginUpload(path string, up connectorapi.Upload) (*upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.upload != nil {
		return nil, connectorapi.TransferBusy.
			New("the device is already taking a file").
			With(fault.StringParam("path", path)).
			Wrap(connectorapi.ErrTransferBusy)
	}

	pending := &upload{
		token:   rand.Text(),
		path:    path,
		content: up.Content,
		report:  up.Progress,
		stop:    make(chan struct{}),
		served:  make(chan struct{}),
	}

	s.upload = pending

	return pending, nil
}

// endUpload frees the slot. A later fetch finds nothing, and a stream still
// running stops. It reports whether the device claimed the bytes.
func (s *Session) endUpload(pending *upload) bool {
	s.mu.Lock()
	s.upload = nil
	claimed := pending.claimed
	s.mu.Unlock()

	close(pending.stop)

	return claimed
}

// claim hands the upload named token to the first fetch that asks for it.
func (s *Session) claim(token string) *upload {
	s.mu.Lock()
	defer s.mu.Unlock()

	pending := s.upload
	if pending == nil || token == "" || pending.token != token || pending.claimed {
		return nil
	}

	pending.claimed = true

	return pending
}

// handleContent streams the bytes of one upload to the device that fetches it.
// A second fetch of the same upload is refused, so the content opens once.
//
// A fetch is GET only. The pattern also matches HEAD, which carries no body,
// and a HEAD that claimed the upload would spend its one open.
func (d *Driver) handleContent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "fetch the file with GET", http.StatusMethodNotAllowed)

		return
	}

	session, ok := d.lookup(w, r)
	if !ok {
		return
	}

	pending := session.claim(r.URL.Query().Get("upload"))
	if pending == nil {
		http.Error(w, "no upload waits under that name", http.StatusGone)

		return
	}

	defer close(pending.served)

	pending.stream(w, r, d.streamIdle)
}

// stream writes the content from offset 0 to its stated size. A stream that
// ends early leaves the response shorter than its Content-Length, which the
// device reads as a file that did not arrive.
func (p *upload) stream(w http.ResponseWriter, r *http.Request, idle time.Duration) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Send ending the upload cancels ctx, and a content opened with it ends a
	// read in progress, a request body still on its way included. The
	// goroutine returns when either context ends.
	go func() {
		select {
		case <-p.stop:
			cancel()
		case <-ctx.Done():
		}
	}()

	reader, err := p.content.Open(ctx, 0)
	if err != nil {
		p.failure = fmt.Errorf("echo: open %s: %w", p.path, err)
		http.Error(w, "the file cannot be read", http.StatusInternalServerError)

		return
	}

	// A reader has nothing to flush, so its close reports nothing a caller
	// acts on.
	defer func() { _ = reader.Close() }()

	size := p.content.Size()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	p.progress(false)

	p.failure = p.copyTo(ctx, w, reader, size, idle)
}

// copyTo moves the bytes one chunk at a time and reports each chunk. It reads
// no byte past size.
//
// The server's write deadline is armed when the fetch arrives, and a file may
// take longer than it. The deadline moves one window ahead before each chunk,
// so a slow transfer finishes and a device that stops reading is cut off.
func (p *upload) copyTo(
	ctx context.Context, w http.ResponseWriter, from io.Reader, size int64, idle time.Duration,
) error {
	control := http.NewResponseController(w)
	buf := make([]byte, chunkBytes)

	for p.sent < size {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("echo: send %s: %w", p.path, err)
		}

		// Armed before the read, so the window bounds the wait for the next
		// chunk and its write together.
		err := control.SetWriteDeadline(time.Now().Add(idle))
		if err != nil && !errors.Is(err, http.ErrNotSupported) {
			return fmt.Errorf("echo: arm the write deadline for %s: %w", p.path, err)
		}

		n, readErr := from.Read(buf[:min(int64(len(buf)), size-p.sent)])
		if n > 0 {
			if _, err = w.Write(buf[:n]); err != nil {
				return fmt.Errorf("echo: send %s: %w", p.path, err)
			}

			// Flushed, so the device has every chunk Sent counts even when the
			// next one is slow to come.
			if err = control.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
				return fmt.Errorf("echo: send %s: %w", p.path, err)
			}

			p.sent += int64(n)
			p.progress(false)
		}

		switch {
		case readErr == nil:
		case errors.Is(readErr, io.EOF) && p.sent < size:
			return fmt.Errorf("echo: read %s: %w", p.path, io.ErrUnexpectedEOF)
		case errors.Is(readErr, io.EOF):
			return nil
		default:
			return fmt.Errorf("echo: read %s: %w", p.path, readErr)
		}
	}

	return nil
}

// progress reports where the transfer has got to. landed says the device
// listed the whole file.
func (p *upload) progress(landed bool) {
	if p.report == nil {
		return
	}

	report := connectorapi.Progress{Total: p.content.Size(), Sent: p.sent}
	if landed {
		report.Received, report.Known = report.Total, true
	}

	p.report(report)
}
