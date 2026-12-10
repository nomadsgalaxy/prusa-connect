package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"time"
)

// The server's read and write deadlines bound a request that stalls, and a file
// is the one body that may rightly take longer than either. A deadline moved
// on every chunk still cuts off a peer that has stopped and lets a slow one
// finish. The event stream does the same when it re-arms its write deadline on
// every flush (events.go).
//
// The window is per chunk and not per request, so a transfer of any length is
// served and a peer that says nothing for this long is still cut off. An upload
// takes Config.UploadIdleWindow instead, which is this when it is not set.
const transferIdleWindow = 60 * time.Second

// drainWindow bounds how long a refused upload's body is read: enough for the
// rest of a file already on its way over a LAN, and too short for a client
// that trickles bytes to hold a handler.
const drainWindow = 10 * time.Second

// http2Major is the major version of HTTP/2, the first whose deadlines are
// timers on a stream rather than checks made when the connection is read.
const http2Major = 2

// ErrNoConnectionControl reports a handler that cannot reach the connection's
// deadlines, which is a server this package did not build.
var ErrNoConnectionControl = errors.New("httpapi: the handler cannot reach the connection")

// uploadBody is the request body, bounded, with the read deadline moved as the
// bytes arrive and the write deadline lifted.
//
// The bound is still the middleware's: this reads what MaxBytesReader already
// wrapped, so a body over the limit is refused with the limit in the refusal
// wherever it is read. What this adds is time, which the middleware cannot
// give.
//
// The write deadline is lifted for the whole request. The answer is written
// once the handler's work is done, and a printer may confirm a file long after
// its last byte. Over HTTP/2 the write deadline is a timer on the stream, and
// when it expires the server resets the stream, even while nothing is written.
// The request's budget bounds the work instead.
//
// The read deadline cuts off a client that stops sending. Over HTTP/1.1 it is
// moved one window ahead at once, because the server reads the rest of a small
// body before it writes a refusal the handler gave early. Over HTTP/2 it is
// lifted until the first read. The work before it, such as asking a printer
// for its files, may take longer than a window, and the timer would close the
// body before it is opened. An early refusal that is not drained ends the
// stream over HTTP/2 and reads nothing more. A refusal that discardRefusedBody
// drains sets a read deadline of its own.
func uploadBody(ctx context.Context) (io.Reader, error) {
	request := requestFrom(ctx)
	if request == nil {
		return nil, ErrNoConnectionControl
	}

	writer := writerFrom(ctx)
	if writer == nil {
		return request.Body, nil
	}

	control := http.NewResponseController(writer)
	window := uploadWindowFrom(ctx)

	if err := control.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return nil, fmt.Errorf("lift the write deadline: %w", err)
	}

	readBy := time.Time{}
	if request.ProtoMajor < http2Major {
		readBy = time.Now().Add(window)
	}

	if err := control.SetReadDeadline(readBy); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return nil, fmt.Errorf("move the read deadline: %w", err)
	}

	return &progressReader{
		inner: request.Body, control: control, window: window, timer: request.ProtoMajor >= http2Major,
	}, nil
}

// progressReader moves the read deadline forward on every chunk that arrives.
type progressReader struct {
	inner   io.Reader
	control *http.ResponseController
	window  time.Duration
	// timer is set over HTTP/2, where the read deadline is a timer on the
	// stream that runs on once a read has returned.
	timer bool
}

func (r *progressReader) Read(out []byte) (int, error) {
	// Armed before the read and not after it, so the window bounds waiting for
	// the next chunk and not the gap between two that already arrived.
	err := r.control.SetReadDeadline(time.Now().Add(r.window))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		return 0, fmt.Errorf("arm the read deadline: %w", err)
	}

	read, err := r.inner.Read(out)
	if err != nil && !errors.Is(err, io.EOF) {
		return read, fmt.Errorf("read the request body: %w", err)
	}

	// Over HTTP/2 the timer is lifted again once the read returns. A driver may
	// take longer than a window before its next read, and flow control holds
	// the client meanwhile, so the timer would close the body of a client that
	// is still sending. Over HTTP/1.1 the deadline stays: it is what bounds the
	// read of an unread rest after an early refusal.
	if r.timer {
		lift := r.control.SetReadDeadline(time.Time{})
		if lift != nil && !errors.Is(lift, http.ErrNotSupported) {
			return read, fmt.Errorf("lift the read deadline: %w", lift)
		}
	}

	return read, err //nolint:wrapcheck // io.EOF reaches the caller as itself.
}

// discardRefusedBody reads what a refused upload left of its body, for at
// most window, and closes the connection after the answer (ADR-20261113-4ds
// rule 10).
//
// A browser sends the whole body before it reads the answer. A server that
// answers and closes while bytes are still arriving resets the connection,
// and the browser then reports the reset and loses the refusal. The raw body
// is read and not the upload's progress reader, so one deadline bounds the
// whole drain and a client that trickles bytes cannot move it. The body is
// still bounded by the upload bound. A drain that the deadline, the bound or
// the end of the request cuts short leaves the reset, which is the price of a
// slow or oversized refused upload.
func discardRefusedBody(ctx context.Context, window time.Duration) {
	request, writer := requestFrom(ctx), writerFrom(ctx)
	if request == nil || writer == nil {
		return
	}

	writer.Header().Set("Connection", "close")

	control := http.NewResponseController(writer)
	if err := control.SetReadDeadline(time.Now().Add(window)); err != nil {
		return
	}

	stop := context.AfterFunc(ctx, func() { _ = control.SetReadDeadline(time.Now()) })
	defer stop()

	// A read that fails ends the drain; the refusal is the answer either way.
	_, _ = io.Copy(io.Discard, request.Body)
}

// liftWriteDeadline clears the connection's write deadline for a handler whose
// response is written only once the work it started has finished.
//
// A printer transfer runs for as long as the file and the machine take, and the
// server's WriteTimeout is armed when the request arrives. There is nothing to
// re-arm per chunk here: the bytes leave over the printer's own connection, so
// this handler makes no progress an idle window could measure, and the caller's
// context is what bounds the wait.
func liftWriteDeadline(ctx context.Context) error {
	writer := writerFrom(ctx)
	if writer == nil {
		return nil
	}

	err := http.NewResponseController(writer).SetWriteDeadline(time.Time{})
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("lift the write deadline: %w", err)
	}

	return nil
}

// serveDownload writes one object to the client, with a length, a modification
// time and range support, and moves the write deadline as the bytes leave.
//
// http.ServeContent answers a Range header, so the standard library serves a
// client that resumes an interrupted download.
func serveDownload(
	writer http.ResponseWriter, request *http.Request,
	name string, modified time.Time, content io.ReadSeeker,
) {
	control := http.NewResponseController(writer)

	if err := control.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		// Nothing to do about it and nothing to say to the client: the write
		// still works, and the server's own deadline is what then bounds it.
		_ = err
	}

	// The type is set here so ServeContent never sniffs it: a .g file whose
	// first bytes look like HTML would otherwise be served as text/html and run
	// as script in this origin. Stored files are anyone-with-upload content, so
	// they are also sandboxed and never sniffed by the browser either.
	kind := mime.TypeByExtension(path.Ext(name))
	if kind == "" {
		kind = "application/octet-stream"
	}

	writer.Header().Set("Content-Type", kind)

	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Content-Security-Policy", inertPolicy)
	writer.Header().Set("Content-Disposition",
		mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(name)}))

	// headMiddleware handed this handler a GET. ServeContent answers a HEAD with
	// the headers alone, but only when it is told it is one.
	if headOf(request.Context()) {
		request = request.Clone(request.Context())
		request.Method = http.MethodHead
	}

	http.ServeContent(writer, request, name, modified, &progressSeeker{
		inner:   content,
		writer:  writer,
		control: control,
	})
}

// progressSeeker moves the write deadline forward on every chunk ServeContent
// reads out of it.
//
// The deadline is moved here and not around the writer, because ServeContent
// owns the writing. This type sees only the reads, and ServeContent makes one
// read per chunk it writes.
type progressSeeker struct {
	inner   io.ReadSeeker
	writer  http.ResponseWriter
	control *http.ResponseController
}

func (s *progressSeeker) Read(out []byte) (int, error) {
	if err := s.control.SetWriteDeadline(time.Now().Add(transferIdleWindow)); err != nil &&
		!errors.Is(err, http.ErrNotSupported) {
		return 0, fmt.Errorf("arm the write deadline: %w", err)
	}

	read, err := s.inner.Read(out)
	if err != nil && !errors.Is(err, io.EOF) {
		return read, fmt.Errorf("read the object: %w", err)
	}

	return read, err //nolint:wrapcheck // io.EOF reaches ServeContent as itself.
}

func (s *progressSeeker) Seek(offset int64, whence int) (int64, error) {
	at, err := s.inner.Seek(offset, whence)
	if err != nil {
		return at, fmt.Errorf("seek the object: %w", err)
	}

	return at, nil
}
