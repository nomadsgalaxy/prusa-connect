package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/transport/http/httpfault"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// serverWithFleetBounded is serverWithFleet with an upload bound of its own.
func serverWithFleetBounded(t *testing.T, fleet DeviceFleet, uploadBytes int64) *Server {
	t.Helper()

	server, err := New(Config{
		Version:        "test",
		Principals:     fixedPrincipal("user:operator"),
		Resources:      seededStore(),
		Presets:        seededPresets(),
		Endpoints:      seededEndpoints(),
		Grants:         &fakeGrantStore{},
		Sessions:       newFakeSessions(),
		Accounts:       &fakeAccounts{},
		Readiness:      &fakeReadiness{report: readyReport()},
		Devices:        fleet,
		Stores:         noStorages{},
		Events:         noEvents{},
		MaxUploadBytes: uploadBytes,
	})
	require.NoError(t, err)

	return server
}

func deviceUpload(
	t *testing.T,
	handler http.Handler,
	query string,
	body *countingReader,
	length int64,
) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPut, "/api/v1/devices/pknown/files/content?"+query, body)
	req.ContentLength = length

	if length >= 0 {
		req.Header.Set("Content-Length", strconv.FormatInt(length, 10))
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	return rec
}

// The body goes to the printer as it is, and the answer names where it landed.
func TestADeviceUploadSendsTheBody(t *testing.T) {
	t.Parallel()

	fleet := &fakeFleet{printer: Device{ID: "pknown"}}
	handler := serverWithFleet(t, fleet).Handler()

	body := &countingReader{Reader: strings.NewReader("G28\n")}
	rec := deviceUpload(t, handler, "path=usb/part.gcode&keep_both=true", body, 4)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, fleet.bodies, 1)
	require.Equal(t, "G28\n", fleet.bodies[0].body)
	require.Equal(t, DeviceFileBody{Path: "usb/part.gcode", Size: 4, KeepBoth: true}, fleet.bodies[0].upload)

	var answer struct {
		Path     string         `json:"path"`
		Transfer DeviceTransfer `json:"transfer"`
	}

	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &answer))
	require.Equal(t, "usb/part.gcode", answer.Path)
	require.Empty(t, answer.Transfer.Storage)
}

// A body of no stated length is refused before a byte of it is read: a printer
// that takes the file in one pass makes room for it first.
func TestADeviceUploadWithNoLengthIsRefusedUnread(t *testing.T) {
	t.Parallel()

	fleet := &fakeFleet{printer: Device{ID: "pknown"}}
	handler := serverWithFleet(t, fleet).Handler()

	body := &countingReader{Reader: strings.NewReader("G28\n")}
	rec := deviceUpload(t, handler, "path=usb/part.gcode", body, -1)

	require.Equal(t, http.StatusLengthRequired, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), httpfault.CodeLengthRequired().String())
	require.Zero(t, body.read, "the body was read before the refusal")
	require.Empty(t, fleet.bodies)
}

// A request with no Content-Length header is refused too, although net/http
// reads its length as 0: an empty file would otherwise replace a printer's file.
func TestADeviceUploadWithNoLengthHeaderIsRefused(t *testing.T) {
	t.Parallel()

	fleet := &fakeFleet{printer: Device{ID: "pknown"}}
	handler := serverWithFleet(t, fleet).Handler()

	req := httptest.NewRequest(
		http.MethodPut,
		"/api/v1/devices/pknown/files/content?path=usb/part.gcode&replace=true",
		nil,
	)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusLengthRequired, rec.Code, rec.Body.String())
	require.Empty(t, fleet.bodies)
}

// replace and keep_both together are refused, naming the query parameter.
func TestADeviceUploadWithReplaceAndKeepBothIsRefused(t *testing.T) {
	t.Parallel()

	fleet := &fakeFleet{printer: Device{ID: "pknown"}}
	handler := serverWithFleet(t, fleet).Handler()

	body := &countingReader{Reader: strings.NewReader("G28\n")}
	rec := deviceUpload(t, handler, "path=usb/part.gcode&replace=true&keep_both=true", body, 4)

	require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "query.keep_both")
	require.Zero(t, body.read)
}

// A path a printer would store under another name is refused before the body
// is read, naming the query parameter, and the body is not drained.
func TestADeviceUploadToAPathAPrinterWouldShortenIsRefusedUnread(t *testing.T) {
	t.Parallel()

	for _, at := range []string{"usb/part.gcode/", "usb/part.gcode.", "usb/part.gcode%20", "usb/part.gcode%09", "usb/part.gcode%00.txt", "%20usb/part.gcode"} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()

			fleet := &fakeFleet{printer: Device{ID: "pknown"}}
			body := &countingReader{Reader: strings.NewReader("G28\n")}
			rec := deviceUpload(t, serverWithFleet(t, fleet).Handler(), "path="+at, body, 4)

			require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), "query.path")
			require.Zero(t, body.read)
			require.Empty(t, fleet.bodies)
			require.NotEqual(t, "close", rec.Header().Get("Connection"))
		})
	}
}

// failingFleet reads the whole body and then fails the transfer, as a printer
// does that took every byte and refused the file.
type failingFleet struct {
	*fakeFleet

	err error
}

func (f failingFleet) SendBody(_ context.Context, _ string, _ string, _ DeviceFileBody, body io.Reader) (
	DeviceTransfer, error,
) {
	if _, err := io.Copy(io.Discard, body); err != nil {
		return DeviceTransfer{}, err
	}

	return DeviceTransfer{}, f.err
}

// A transfer that fails after its last byte is still answered: the write
// deadline is lifted before the body is read and never armed again, not per
// chunk either.
func TestAFailedDeviceUploadLiftsTheWriteDeadline(t *testing.T) {
	t.Parallel()

	refusal := connectorapi.TransferFailed.New("the transfer did not finish")
	fleet := failingFleet{fakeFleet: &fakeFleet{printer: Device{ID: "pknown"}}, err: refusal}
	handler := serverWithFleet(t, fleet).Handler()

	req := httptest.NewRequest(http.MethodPut, "/api/v1/devices/pknown/files/content?path=usb/part.gcode",
		strings.NewReader("G28\n"))
	req.Header.Set("Content-Length", "4")

	writer, rec := serveRecordingDeadlines(handler, req)

	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.True(t, armed(writer.reads), "the body was never read")
	require.True(t, cleared(writer.writes), "the write deadline was never lifted")
	require.False(t, armed(writer.writes), "the write deadline was armed: %v", writer.writes)
}

// slowFleet takes longer than the upload window before it reads the body,
// between its first read and the rest, and after its last byte. The app asks
// the printer for its files first, a driver may wait for its device after a
// chunk, and a printer may confirm the file late.
type slowFleet struct {
	*fakeFleet

	pause time.Duration
}

func (f slowFleet) SendBody(
	ctx context.Context, principal string, id string, upload DeviceFileBody, body io.Reader,
) (DeviceTransfer, error) {
	time.Sleep(f.pause)

	head, err := readHead(body)
	if err != nil {
		return DeviceTransfer{}, err
	}

	time.Sleep(f.pause)

	transfer, err := f.fakeFleet.SendBody(ctx, principal, id, upload, io.MultiReader(bytes.NewReader(head), body))

	time.Sleep(f.pause)

	return transfer, err
}

// A printer that is slow before the body, between two reads and after its last
// byte still gets its answer, over HTTP/1.1 and over HTTP/2 alike. Over HTTP/2
// a deadline is a timer on the stream. A read deadline armed too early closes
// the body before it is read, and a write deadline left armed resets the stream
// although the file landed.
func TestASlowPrinterIsAnsweredOverBothProtocols(t *testing.T) {
	t.Parallel()

	const window = 200 * time.Millisecond

	for _, h2 := range []bool{false, true} {
		t.Run("h2="+strconv.FormatBool(h2), func(t *testing.T) {
			t.Parallel()

			fleet := &fakeFleet{printer: Device{ID: "pknown"}}
			handler := serverWithUploadWindow(t, noStorages{}, slowFleet{fakeFleet: fleet, pause: 3 * window}, window).
				Handler()

			body := bigBody()

			status, err := putOverTLS(t, handler, h2, "/api/v1/devices/pknown/files/content?path=usb/part.gcode", body)
			require.NoError(t, err, "the upload was cut off")
			require.Equal(t, http.StatusOK, status)
			require.Len(t, fleet.bodies, 1)
			require.Len(t, fleet.bodies[0].body, len(body))
		})
	}
}

// An upload refused before its body is read keeps a read deadline, so a client
// that stops sending is cut off.
func TestARefusedUploadKeepsAReadDeadline(t *testing.T) {
	t.Parallel()

	handler := serverWithFleet(t, noPrinters{}).Handler()

	req := httptest.NewRequest(http.MethodPut, "/api/v1/devices/punknown/files/content?path=usb/part.gcode",
		strings.NewReader("G28\n"))
	req.Header.Set("Content-Length", "4")

	writer, rec := serveRecordingDeadlines(handler, req)

	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	require.True(t, armed(writer.reads), "no read deadline was armed")
	require.False(t, cleared(writer.reads), "the read deadline was cleared before the refusal")
}

// An upload to a printer takes the bound an upload to a storage takes, and a
// length over it is refused unread.
func TestADeviceUploadDeclaredOverTheBoundIsRefusedUnread(t *testing.T) {
	t.Parallel()

	fleet := &fakeFleet{printer: Device{ID: "pknown"}}
	handler := serverWithFleetBounded(t, fleet, 8).Handler()

	body := &countingReader{Reader: strings.NewReader(strings.Repeat("G", 4096))}
	rec := deviceUpload(t, handler, "path=usb/part.gcode", body, 4096)

	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), httpfault.CodeUploadTooLarge().String())
	require.Zero(t, body.read, "the body was read before the refusal")
	require.Empty(t, fleet.bodies)
}

// A printer without the key is refused before a byte of the body is read, and
// the refusal is the answer.
func TestARefusalBeforeTheOpenReadsNoBody(t *testing.T) {
	t.Parallel()

	refusal := connectorapi.CapabilityNotSupported.New("the printer does not have that capability")
	fleet := &fakeFleet{printer: Device{ID: "pknown"}, refuse: refusal}
	handler := serverWithFleet(t, fleet).Handler()

	body := &countingReader{Reader: strings.NewReader("G28\n")}
	rec := deviceUpload(t, handler, "path=usb/part.gcode", body, 4)

	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "CAPABILITY_NOT_SUPPORTED")
	require.Zero(t, body.read, "the body was read before the refusal")
}

// refusedOn is the path the refusals below name, as the app sets it.
var refusedOn = []fault.Param{fault.StringParam("path", "usb/part.gcode")}

// A refusal of the file itself, sent straight, reaches a client that sends
// the whole body before it reads the answer, as a browser does. The
// connection is not used again. The client is a bare connection because Go's
// own client reads an early answer while it is still sending.
func TestAnEarlyRefusalReachesAClientStillSendingAFileStraight(t *testing.T) {
	t.Parallel()

	// More than the socket buffers of a loopback connection hold, so the
	// client is still writing when the server answers.
	body := bytes.Repeat([]byte("G1 X1\n"), 32<<20/6)

	for name, tc := range map[string]struct {
		code   *fault.Definition
		status int
	}{
		"taken name":  {fault.PrinterFileNameTaken, http.StatusConflict},
		"not a print": {fault.StorageNotAPrintFile, http.StatusBadRequest},
		"no room":     {connectorapi.TransferRefused, http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			fleet := &fakeFleet{printer: Device{ID: "pknown"}, refuse: tc.code.New("refused").With(refusedOn...)}
			server := httptest.NewServer(serverWithFleet(t, fleet).Handler())
			t.Cleanup(server.Close)

			conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", server.Listener.Addr().String())
			require.NoError(t, err)

			defer func() { _ = conn.Close() }()

			req, err := http.NewRequestWithContext(t.Context(), http.MethodPut,
				server.URL+"/api/v1/devices/pknown/files/content?path=usb/part.gcode", bytes.NewReader(body))
			require.NoError(t, err)
			require.NoError(t, req.Write(conn), "the server cut the body off")

			resp, err := http.ReadResponse(bufio.NewReader(conn), req)
			require.NoError(t, err, "the client read no answer")

			defer func() { _ = resp.Body.Close() }()

			answer, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, tc.status, resp.StatusCode, string(answer))
			require.Contains(t, string(answer), tc.code.Code().String())
			require.True(t, resp.Close, "the answer does not close the connection")
		})
	}
}

// A refusal of a file that is not a print is answered over HTTP/1.1 and over
// HTTP/2, where the drain's deadline is a timer on the stream, and the drain
// does not reset the stream. Go's client reads an early answer by itself, so
// this checks the drain does no harm, not that it runs.
func TestAnEarlyRefusalOfAFileSentStraightIsAnsweredOverBothProtocols(t *testing.T) {
	t.Parallel()

	for _, h2 := range []bool{false, true} {
		t.Run("h2="+strconv.FormatBool(h2), func(t *testing.T) {
			t.Parallel()

			refusal := fault.StorageNotAPrintFile.New("refused").With(refusedOn...)
			handler := serverWithFleet(t, &fakeFleet{printer: Device{ID: "pknown"}, refuse: refusal}).Handler()

			status, err := putOverTLS(t, handler, h2, "/api/v1/devices/pknown/files/content?path=usb/part.gcode",
				bigBody())
			require.NoError(t, err, "the refusal was lost")
			require.Equal(t, http.StatusBadRequest, status)
		})
	}
}

// Only a refusal of the file itself drains the rest of a file sent straight
// and closes the connection. A refusal about the caller or the printer, and a
// transfer that failed with no read of its body aborted, answer at once and
// keep the connection open.
func TestOnlyARefusalOfTheFileItselfDrainsAFileSentStraight(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		refused error
		drains  bool
	}{
		"taken name":      {fault.PrinterFileNameTaken.New("refused").With(refusedOn...), true},
		"not a print":     {fault.StorageNotAPrintFile.New("refused").With(refusedOn...), true},
		"forbidden":       {fault.AuthSessionRequired.New("refused"), false},
		"no key":          {connectorapi.CapabilityNotSupported.New("refused"), false},
		"no room":         {connectorapi.TransferRefused.New("refused"), true},
		"transfer failed": {connectorapi.TransferFailed.New("refused"), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			fleet := &fakeFleet{printer: Device{ID: "pknown"}, refuse: tc.refused}
			body := &countingReader{Reader: strings.NewReader("G28\n")}
			rec := deviceUpload(t, serverWithFleet(t, fleet).Handler(), "path=usb/part.gcode", body, 4)

			require.NotEqual(t, http.StatusOK, rec.Code)
			require.Equal(t, tc.drains, rec.Header().Get("Connection") == "close",
				"the answer to %s closes the connection: %q", name, rec.Header().Get("Connection"))
		})
	}
}
