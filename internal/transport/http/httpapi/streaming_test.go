package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// deadlineWriter records what a handler did to the connection's deadlines.
//
// It is the writer the handler is given rather than a fake of the controller,
// because http.NewResponseController reaches the connection through exactly
// these two methods: a handler that moved a deadline some other way would not be
// moving the one the server armed.
type deadlineWriter struct {
	http.ResponseWriter

	reads  []time.Time
	writes []time.Time
	fail   error
}

func (w *deadlineWriter) SetReadDeadline(at time.Time) error {
	w.reads = append(w.reads, at)

	return nil
}

func (w *deadlineWriter) SetWriteDeadline(at time.Time) error {
	w.writes = append(w.writes, at)

	return nil
}

func (w *deadlineWriter) Write(p []byte) (int, error) {
	if w.fail != nil {
		return 0, w.fail
	}

	return w.ResponseWriter.Write(p) //nolint:wrapcheck // the recorder's own error, unaltered.
}

// serveRecordingDeadlines runs one request and returns what the handler did to
// the deadlines beside the response it wrote.
func serveRecordingDeadlines(
	handler http.Handler, req *http.Request,
) (*deadlineWriter, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	writer := &deadlineWriter{ResponseWriter: rec}

	handler.ServeHTTP(writer, req)

	return writer, rec
}

// cleared reports whether the zero time, which is no deadline at all, is among
// the values that were set.
func cleared(set []time.Time) bool {
	for _, at := range set {
		if at.IsZero() {
			return true
		}
	}

	return false
}

// armed reports whether a real deadline is among the values that were set.
func armed(set []time.Time) bool {
	for _, at := range set {
		if !at.IsZero() {
			return true
		}
	}

	return false
}

// An upload over HTTP/1.1 moves the read deadline one window ahead and re-arms
// it as the bytes arrive, so a client that stops sending is cut off even when
// the handler refuses before it reads. The write deadline is lifted and never
// armed again: the answer comes once the handler's work is done, whenever that
// is.
func TestAnUploadArmsTheReadDeadlineAndLiftsTheWriteDeadline(t *testing.T) {
	t.Parallel()

	stores := &fakeStorages{}
	handler := serverWithStores(t, stores).Handler()

	req := httptest.NewRequest(http.MethodPut,
		storagesPathPrefix+"/bench/content?path=part.gcode", strings.NewReader("G28\nG1 X10\n"))

	writer, rec := serveRecordingDeadlines(handler, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "G28\nG1 X10\n", string(stores.saved))

	require.False(t, cleared(writer.reads), "the read deadline was cleared, so a stalled client is never cut off")
	require.True(t, armed(writer.reads), "the read deadline was never re-armed per chunk")
	require.True(t, cleared(writer.writes), "the write deadline was never lifted")
	require.False(t, armed(writer.writes), "the write deadline was armed, so a slow answer is cut off")

	t.Logf("observed: %d read deadlines and %d write deadlines moved over one upload",
		len(writer.reads), len(writer.writes))
}

// Over HTTP/2 the read deadline is lifted until the body is first read, and
// armed per chunk from then on. A deadline there is a timer on the stream, so
// one armed before the handler reads would close the body during the work
// that comes first.
func TestAnUploadOverHTTP2ArmsTheReadDeadlineOnlyAtItsFirstRead(t *testing.T) {
	t.Parallel()

	stores := &fakeStorages{}
	handler := serverWithStores(t, stores).Handler()

	req := httptest.NewRequest(http.MethodPut,
		storagesPathPrefix+"/bench/content?path=part.gcode", strings.NewReader("G28\n"))
	req.Proto, req.ProtoMajor, req.ProtoMinor = "HTTP/2.0", 2, 0

	writer, rec := serveRecordingDeadlines(handler, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotEmpty(t, writer.reads)
	require.True(t, writer.reads[0].IsZero(), "the read deadline was armed before the first read: %v", writer.reads)
	require.True(t, armed(writer.reads), "the read deadline was never armed per chunk")
	require.False(t, armed(writer.writes), "the write deadline was armed: %v", writer.writes)
}

// slowStorages takes longer than the upload window before it reads the body,
// between its first read and the rest, and after its last byte. A handler that
// asks a printer first, a driver that waits for its device after a chunk, and
// a printer that confirms the file late all do so.
type slowStorages struct {
	*fakeStorages

	pause time.Duration
}

func (s slowStorages) Save(
	ctx context.Context, principal string, storage string, path string, body io.Reader, replace bool,
) (SaveResult, error) {
	time.Sleep(s.pause)

	head, err := readHead(body)
	if err != nil {
		return SaveResult{}, err
	}

	time.Sleep(s.pause)

	saved, err := s.fakeStorages.Save(
		ctx, principal, storage, path, io.MultiReader(bytes.NewReader(head), body), replace,
	)

	time.Sleep(s.pause)

	return saved, err
}

// readHead reads the first chunk of a body, as a driver reads before it waits
// for its device.
func readHead(body io.Reader) ([]byte, error) {
	head := make([]byte, 32<<10)

	read, err := io.ReadFull(body, head)
	if err != nil {
		return nil, fmt.Errorf("read the first chunk: %w", err)
	}

	return head[:read], nil
}

// bigBody is larger than an HTTP/2 stream's flow-control window, so a client
// that sent it is still sending while the handler waits, and an expired read
// timer has a body to close.
func bigBody() string { return strings.Repeat("G1 X10\n", 600_000) }

// serverWithUploadWindow is serverWithStores with a short upload window, so a
// test sees a deadline expire.
func serverWithUploadWindow(t *testing.T, stores Storages, devices DeviceFleet, window time.Duration) *Server {
	t.Helper()

	server, err := New(Config{
		Version:          "test",
		Principals:       fixedPrincipal("user:operator"),
		Resources:        seededStore(),
		Presets:          seededPresets(),
		Endpoints:        seededEndpoints(),
		Grants:           &fakeGrantStore{},
		Sessions:         newFakeSessions(),
		Accounts:         &fakeAccounts{},
		Readiness:        &fakeReadiness{report: readyReport()},
		Devices:          devices,
		Stores:           stores,
		Events:           noEvents{},
		UploadIdleWindow: window,
	})
	require.NoError(t, err)

	return server
}

// putOverTLS sends one PUT to handler over a real TLS listener, over HTTP/2
// when h2 is set and over HTTP/1.1 otherwise, and returns the status. A reset
// stream is an error here, which is what an expired write deadline does to the
// answer over HTTP/2.
func putOverTLS(t *testing.T, handler http.Handler, h2 bool, target string, body string) (int, error) {
	t.Helper()

	listener := httptest.NewUnstartedServer(handler)
	listener.EnableHTTP2 = h2
	listener.StartTLS()
	t.Cleanup(listener.Close)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, listener.URL+target, strings.NewReader(body))
	require.NoError(t, err)

	res, err := listener.Client().Do(req)
	if err != nil {
		return 0, err //nolint:wrapcheck // the client's own error is what the test reads.
	}

	defer func() { _ = res.Body.Close() }()

	_, _ = io.Copy(io.Discard, res.Body)

	want := 1
	if h2 {
		want = 2
	}

	require.Equal(t, want, res.ProtoMajor, "the request did not go over the protocol the case names")

	return res.StatusCode, nil
}

// An upload whose handler takes longer than the window before it reads the
// body, between two reads, and after the last byte, is answered over HTTP/1.1
// and over HTTP/2 alike. Over HTTP/2 the deadlines are timers on the stream: a
// read timer that runs while nothing reads closes the body, and a write timer
// left armed resets the stream.
func TestAnUploadSlowerThanTheWindowIsAnsweredOverBothProtocols(t *testing.T) {
	t.Parallel()

	const window = 200 * time.Millisecond

	for _, h2 := range []bool{false, true} {
		t.Run("h2="+strconv.FormatBool(h2), func(t *testing.T) {
			t.Parallel()

			stores := slowStorages{fakeStorages: &fakeStorages{}, pause: 3 * window}
			handler := serverWithUploadWindow(t, stores, noPrinters{}, window).Handler()

			body := bigBody()

			status, err := putOverTLS(t, handler, h2, storagesPathPrefix+"/bench/content?path=part.gcode", body)
			require.NoError(t, err, "the upload was cut off")
			require.Equal(t, http.StatusOK, status)
			require.Len(t, stores.saved, len(body))
		})
	}
}

// refusingStorages refuses every upload before it reads a byte of the body, as
// a handler does that refuses early.
type refusingStorages struct {
	*fakeStorages
}

func (refusingStorages) Save(context.Context, string, string, string, io.Reader, bool) (SaveResult, error) {
	return SaveResult{}, fault.StorageNotFound.New("no storage of that name")
}

// A client that states a length and stops sending is cut off within the window
// when the handler refuses before it reads. Over HTTP/1.1 the server reads the
// rest of a small body before it writes the refusal, and with no read deadline
// that read waits for the client forever.
func TestAClientThatStopsSendingIsCutOffWhenTheHandlerRefusesFirst(t *testing.T) {
	t.Parallel()

	const window = 200 * time.Millisecond

	handler := serverWithUploadWindow(t, refusingStorages{&fakeStorages{}}, noPrinters{}, window).Handler()

	listener := httptest.NewServer(handler)
	t.Cleanup(listener.Close)

	conn, err := net.Dial("tcp", listener.Listener.Addr().String())
	require.NoError(t, err)

	t.Cleanup(func() { _ = conn.Close() })

	_, err = io.WriteString(conn, "PUT "+storagesPathPrefix+"/bench/content?path=part.gcode HTTP/1.1\r\n"+
		"Host: printer\r\nContent-Length: 1000\r\n\r\nG28\n")
	require.NoError(t, err)

	// Well past the window and far short of forever.
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(20*window)))

	_, err = io.Copy(io.Discard, conn)
	require.NoError(t, err, "the server still held the connection of a client that stopped sending")
}

// Sending a file to a printer lifts the write deadline before the transfer
// starts.
//
// There is nothing to re-arm: the bytes leave over the printer's own
// connection, so this handler makes no progress an idle window could measure
// and the response is written only when the printer says the file arrived.
func TestSendingAFileToAPrinterLiftsTheWriteDeadline(t *testing.T) {
	t.Parallel()

	var atSend []time.Time

	fleet := &fakeFleet{printer: Device{ID: "pknown"}}
	writer := &deadlineWriter{}

	hooked := sendingFleet{fakeFleet: fleet, onSend: func() { atSend = writer.writes }}
	handler := serverWithFleet(t, hooked).Handler()

	req := httptest.NewRequest(http.MethodPost, devicesPath+"/pknown/files",
		strings.NewReader(`{"storage":"bench","source":"part.gcode","path":"usb/part.gcode"}`))
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	writer.ResponseWriter = rec
	handler.ServeHTTP(writer, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, fleet.sent, 1)
	require.True(t, cleared(atSend), "the transfer started with the server's write deadline still armed")

	t.Logf("observed: write deadlines %v were in place when the transfer began", atSend)
}

// sendingFleet is a fleet that says when the transfer started, so the deadline
// can be read at that moment rather than after the response.
type sendingFleet struct {
	*fakeFleet

	onSend func()
}

func (f sendingFleet) Send(
	ctx context.Context, principal string, id string, upload DeviceUpload,
) (DeviceTransfer, error) {
	f.onSend()

	return f.fakeFleet.Send(ctx, principal, id, upload)
}

// A HEAD is answered with the headers a GET would carry and without reading
// the object: the router sees a GET, so serveDownload has to restore the method
// or ServeContent copies the whole file into a body net/http then discards.
func TestAHeadDownloadAnswersTheHeadersWithoutReadingTheObject(t *testing.T) {
	t.Parallel()

	body := "0123456789"

	served := &fakeStorages{object: body}
	handler := serverWithStores(t, served).Handler()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodHead,
		storagesPathPrefix+"/bench/content?path=part.gcode", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, strconv.Itoa(len(body)), rec.Header().Get("Content-Length"))
	require.Empty(t, rec.Body.String())
	require.Zero(t, served.reads, "a HEAD read the object")
	require.Equal(t, 1, served.closes, "the object was not closed after a HEAD")
}

// A download answers a Range request from the standard library and closes the
// object either way: when the client read all of it, and when the client went
// away part of the way through.
func TestADownloadAnswersARangeAndClosesTheObject(t *testing.T) {
	t.Parallel()

	body := "0123456789"

	served := &fakeStorages{object: body}
	handler := serverWithStores(t, served).Handler()

	req := httptest.NewRequest(http.MethodGet, storagesPathPrefix+"/bench/content?path=part.gcode", nil)
	req.Header.Set("Range", "bytes=2-5")

	_, rec := serveRecordingDeadlines(handler, req)

	require.Equal(t, http.StatusPartialContent, rec.Code)
	require.Equal(t, "2345", rec.Body.String())
	require.Equal(t, "bytes 2-5/10", rec.Header().Get("Content-Range"))
	require.Equal(t, 1, served.closes, "the object was not closed after a range was served")

	// The client that goes away mid-body. The write fails, ServeContent stops,
	// and the handle still has to be given back: a download that leaked one
	// would hold a file open for as long as the process lives.
	aborted := &fakeStorages{object: body}
	handler = serverWithStores(t, aborted).Handler()

	rec = httptest.NewRecorder()
	gone := &deadlineWriter{ResponseWriter: rec, fail: errors.New("the client went away")}

	handler.ServeHTTP(gone, httptest.NewRequest(http.MethodGet,
		storagesPathPrefix+"/bench/content?path=part.gcode", nil))

	require.Equal(t, 1, aborted.closes, "the object was not closed after the client went away")

	t.Logf("observed: closed on both paths, %d bytes served as %d", served.closes, rec.Code)
}

// A stored file whose bytes are HTML is never served as HTML: the type comes
// from the name and not from sniffing, and the file is a sandboxed attachment,
// so an uploaded page cannot run script in this origin. A .g has no MIME
// mapping anywhere, which is what made ServeContent sniff it.
func TestADownloadOfHTMLBytesIsNotServedAsHTML(t *testing.T) {
	t.Parallel()

	served := &fakeStorages{object: "<html><script>alert(document.domain)</script>"}
	handler := serverWithStores(t, served).Handler()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		storagesPathPrefix+"/bench/content?path=xss.g", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "application/octet-stream", rec.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	require.Contains(t, rec.Header().Get("Content-Security-Policy"), "sandbox")
	require.Equal(t, `attachment; filename=xss.g`, rec.Header().Get("Content-Disposition"))
}

// A client that trickles the body of a refused upload does not hold the
// handler: the drain ends at its window however often a byte arrives.
func TestADrainEndsAtItsWindowWhateverTheClientSends(t *testing.T) {
	t.Parallel()

	const window = 200 * time.Millisecond

	released := make(chan time.Duration, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(context.WithValue(r.Context(), requestKey{}, r), writerKey{}, w)
		began := time.Now()
		discardRefusedBody(ctx, window)
		released <- time.Since(began)
		w.WriteHeader(http.StatusConflict)
	}))
	t.Cleanup(server.Close)

	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", server.Listener.Addr().String())
	require.NoError(t, err)

	defer func() { _ = conn.Close() }()

	_, err = io.WriteString(conn, "PUT /upload HTTP/1.1\r\nHost: x\r\nContent-Length: 1000000\r\n\r\n")
	require.NoError(t, err)

	trickling, stop := context.WithCancel(t.Context())
	defer stop()

	go func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()

		for {
			select {
			case <-trickling.Done():
				return
			case <-tick.C:
				if _, written := conn.Write([]byte{'G'}); written != nil {
					return
				}
			}
		}
	}()

	select {
	case took := <-released:
		require.Less(t, took, window+time.Second, "the drain outlived its window")
	case <-time.After(window + 3*time.Second):
		t.Fatal("a trickling client still holds the handler")
	}
}
