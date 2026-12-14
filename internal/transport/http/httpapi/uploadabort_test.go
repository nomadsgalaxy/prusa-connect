package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// abortedRead is what abortingFleet saw of the request it was handed.
type abortedRead struct {
	// alive is whether the request's context was alive when it came.
	alive bool
	// abortable is whether the body implemented ReadAborter.
	abortable bool
	// waited is the error of the read that waited for the client when the
	// abort came, and took is how long it went on after the abort.
	waited error
	took   time.Duration
	// later is the error of a read made after the abort.
	later error
}

// abortingFleet reads the first chunk of a body and then waits in a read for a
// client that sends nothing more. It aborts that read, as the device plane
// does when a transfer stops.
type abortingFleet struct {
	*fakeFleet

	reads chan abortedRead
}

func (f abortingFleet) SendBody(ctx context.Context, _ string, _ string, _ DeviceFileBody, body io.Reader) (
	DeviceTransfer, error,
) {
	seen := abortedRead{alive: ctx.Err() == nil}

	defer func() { f.reads <- seen }()

	if _, err := readHead(body); err != nil {
		return DeviceTransfer{}, err
	}

	aborter, ok := body.(ReadAborter)
	seen.abortable = ok

	if !ok {
		return DeviceTransfer{}, errors.New("the body cannot be aborted")
	}

	waiting := make(chan error, 1)

	go func() {
		_, err := body.Read(make([]byte, 1024))
		waiting <- err
	}()

	select {
	case err := <-waiting:
		seen.waited = err

		return DeviceTransfer{}, errors.New("the read did not wait for the client")
	case <-time.After(100 * time.Millisecond):
	}

	aborted := time.Now()

	aborter.AbortRead()

	select {
	case seen.waited = <-waiting:
		seen.took = time.Since(aborted)
	case <-time.After(5 * time.Second):
		seen.took = time.Since(aborted)
	}

	_, seen.later = body.Read(make([]byte, 1024))

	return DeviceTransfer{}, connectorapi.TransferFailed.New("a caller stopped the transfer")
}

// An abort ends a read that waits for a client which stopped sending, over
// HTTP/1.1 and over HTTP/2, long before the upload window, and a later read
// fails at once. Over HTTP/1.1 the connection is closed after the answer, and
// over HTTP/2 only the stream ends. Either way the client's next request
// starts with a live context.
func TestAnAbortEndsAReadThatWaitsForTheClientOverBothProtocols(t *testing.T) {
	t.Parallel()

	for _, h2 := range []bool{false, true} {
		t.Run("h2="+strconv.FormatBool(h2), func(t *testing.T) {
			t.Parallel()

			fleet := abortingFleet{
				fakeFleet: &fakeFleet{printer: Device{ID: "pknown"}},
				reads:     make(chan abortedRead, 1),
			}
			handler := serverWithUploadWindow(t, noStorages{}, fleet, time.Minute).Handler()

			listener := httptest.NewUnstartedServer(handler)
			listener.EnableHTTP2 = h2
			listener.StartTLS()
			t.Cleanup(listener.Close)

			for _, upload := range []string{"first", "second"} {
				// The client sends the first chunk and then nothing, with the
				// connection open.
				client, sending := io.Pipe()
				t.Cleanup(func() { _ = sending.Close() })

				go func() { _, _ = sending.Write([]byte(strings.Repeat("G", 32<<10))) }()

				req, err := http.NewRequestWithContext(t.Context(), http.MethodPut,
					listener.URL+"/api/v1/devices/pknown/files/content?path=usb/"+upload+".bin", client)
				require.NoError(t, err)

				req.ContentLength = 1 << 20

				res, err := listener.Client().Do(req)
				require.NoError(t, err)

				_, _ = io.Copy(io.Discard, res.Body)
				_ = res.Body.Close()

				seen := <-fleet.reads
				require.True(t, seen.alive, "the %s upload started with an ended context", upload)
				require.True(t, seen.abortable, "the body does not implement ReadAborter")
				require.ErrorIs(t, seen.waited, ErrReadAborted)
				require.Less(t, seen.took, time.Second, "the read went on after the abort")
				require.ErrorIs(t, seen.later, ErrReadAborted)

				require.NotEqual(t, http.StatusOK, res.StatusCode)

				if h2 {
					require.Equal(t, 2, res.ProtoMajor)
					require.NotEqual(t, "close", res.Header.Get("Connection"))
				} else {
					require.Equal(t, 1, res.ProtoMajor)
					require.True(t, res.Close, "the connection was kept after an abort")
				}
			}
		})
	}
}

// An abort sets a deadline already past, and no later read arms one again. A
// body read to its end is not aborted, because net/http then reads the
// connection on its own.
func TestAnAbortedBodyIsNeverArmedAgainAndAReadBodyIsNotAborted(t *testing.T) {
	t.Parallel()

	writer := &deadlineWriter{ResponseWriter: httptest.NewRecorder()}
	body := &progressReader{
		inner: strings.NewReader("G28\nG1 X10\n"), control: http.NewResponseController(writer), window: time.Minute,
	}

	_, err := body.Read(make([]byte, 4))
	require.NoError(t, err)

	body.AbortRead()

	require.Equal(t, abortedAt, writer.reads[len(writer.reads)-1])

	set := len(writer.reads)

	_, err = body.Read(make([]byte, 4))
	require.ErrorIs(t, err, ErrReadAborted)
	require.Len(t, writer.reads, set, "a read after the abort armed the deadline again: %v", writer.reads)

	whole := &deadlineWriter{ResponseWriter: httptest.NewRecorder()}
	read := &progressReader{
		inner: strings.NewReader("G28\n"), control: http.NewResponseController(whole), window: time.Minute,
	}

	_, err = io.ReadAll(read)
	require.NoError(t, err)

	read.AbortRead()

	require.False(t, read.wasAborted())
	require.NotContains(t, whole.reads, abortedAt)
}

// An aborted upload closes an HTTP/1.1 connection after the answer and leaves
// an HTTP/2 connection alone. An upload that was not aborted keeps its
// connection over both.
func TestAnAbortClosesAnHTTP1ConnectionAndNoOther(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		major   int
		aborted bool
		closes  bool
	}{
		{name: "aborted over HTTP/1.1", major: 1, aborted: true, closes: true},
		{name: "aborted over HTTP/2", major: 2, aborted: true, closes: false},
		{name: "read over HTTP/1.1", major: 1, aborted: false, closes: false},
		{name: "read over HTTP/2", major: 2, aborted: false, closes: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodPut, "/api/v1/devices/pknown/files/content", nil)
			req.ProtoMajor = tc.major
			rec := httptest.NewRecorder()
			ctx := context.WithValue(context.WithValue(t.Context(), requestKey{}, req), writerKey{}, rec)

			body := &progressReader{
				inner:   strings.NewReader("G28\n"),
				control: http.NewResponseController(&deadlineWriter{ResponseWriter: rec}),
				window:  time.Minute,
			}

			if tc.aborted {
				body.AbortRead()
			}

			closeAfterAbort(ctx, body)

			require.Equal(t, tc.closes, rec.Header().Get("Connection") == "close")
		})
	}
}

// bufferedFleet reads a body except its last bytes, which have already reached
// the server, then aborts its reads and refuses the file.
type bufferedFleet struct {
	*fakeFleet

	left int64
}

func (f bufferedFleet) SendBody(_ context.Context, _ string, _ string, upload DeviceFileBody, body io.Reader) (
	DeviceTransfer, error,
) {
	if _, err := io.ReadFull(body, make([]byte, upload.Size-f.left)); err != nil {
		return DeviceTransfer{}, err
	}

	aborter, ok := body.(ReadAborter)
	if !ok {
		return DeviceTransfer{}, errors.New("the body cannot be aborted")
	}

	aborter.AbortRead()

	return DeviceTransfer{}, connectorapi.TransferFailed.New("a caller stopped the transfer")
}

// An abort between two reads closes an HTTP/1.1 connection after the answer.
// The rest of the body has already reached the server here, so net/http would
// read it without the connection. The route still closes the connection after
// any abort. One that lands as the body ends cuts net/http's own read of the
// connection, and no test can time that without a sleep.
func TestAnAbortBetweenTwoReadsClosesAnHTTP1Connection(t *testing.T) {
	t.Parallel()

	fleet := bufferedFleet{fakeFleet: &fakeFleet{printer: Device{ID: "pknown"}}, left: 100}
	listener := httptest.NewTLSServer(serverWithUploadWindow(t, noStorages{}, fleet, time.Minute).Handler())
	t.Cleanup(listener.Close)

	// The whole request fits one TLS record, so the rest of the body reaches
	// the server together with its first bytes.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut,
		listener.URL+"/api/v1/devices/pknown/files/content?path=usb/part.bin",
		strings.NewReader(strings.Repeat("G", 900)))
	require.NoError(t, err)

	res, err := listener.Client().Do(req)
	require.NoError(t, err)

	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()

	require.NotEqual(t, http.StatusOK, res.StatusCode)
	require.Equal(t, 1, res.ProtoMajor)
	require.True(t, res.Close, "the connection was kept after an abort")
}

// readingFleet reads a whole body, aborts it after its last byte as a stop
// that comes too late does, and lands the file. It records whether each
// request's context was alive.
type readingFleet struct {
	*fakeFleet

	alive chan bool
}

func (f readingFleet) SendBody(
	ctx context.Context, principal string, id string, upload DeviceFileBody, body io.Reader,
) (DeviceTransfer, error) {
	f.alive <- ctx.Err() == nil

	got, err := io.ReadAll(body)
	if err != nil {
		return DeviceTransfer{}, err
	}

	if aborter, ok := body.(ReadAborter); ok {
		aborter.AbortRead()
	}

	return f.fakeFleet.SendBody(ctx, principal, id, upload, strings.NewReader(string(got)))
}

// An abort after the last byte leaves an HTTP/1.1 connection fit for the next
// request: it is reused, and the next request's context is alive.
func TestAnAbortAfterTheLastByteKeepsTheConnection(t *testing.T) {
	t.Parallel()

	fleet := readingFleet{fakeFleet: &fakeFleet{printer: Device{ID: "pknown"}}, alive: make(chan bool, 2)}
	handler := serverWithUploadWindow(t, noStorages{}, fleet, time.Minute).Handler()

	listener := httptest.NewUnstartedServer(handler)
	listener.StartTLS()
	t.Cleanup(listener.Close)

	reused := make([]bool, 0, 2)

	for range 2 {
		trace := &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) { reused = append(reused, info.Reused) },
		}

		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(t.Context(), trace), http.MethodPut,
			listener.URL+"/api/v1/devices/pknown/files/content?path=usb/part.bin", strings.NewReader("G28\n"))
		require.NoError(t, err)

		res, err := listener.Client().Do(req)
		require.NoError(t, err)

		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()

		require.Equal(t, http.StatusOK, res.StatusCode)
		require.False(t, res.Close, "the answer closed the connection")
		require.True(t, <-fleet.alive, "the request started with its connection's context ended")
	}

	require.Equal(t, []bool{false, true}, reused, "the second request did not reuse the connection")
}
