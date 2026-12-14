package app

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/printer/echodevice"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/event"
)

// The machine of the echo dialect, which the demo runs beside the simulated
// Prusa printers, takes a file as the body of one request: the core hands the
// body to the connector, the machine fetches it once and lists it.

// echoStorage is the one storage of the echo machine.
const echoStorage = "memory"

// A file sent as the request body is on the machine's storage when the
// request answers.
func TestTheEchoMachineTakesAFileStraightFromTheRequest(t *testing.T) {
	t.Parallel()

	running, id := echoMachine(t, 1024)
	body := "G28\nG1 X10 Y10\n"

	sent := uploadToDevice(t, running, id, "memory/part.gcode", strings.NewReader(body), int64(len(body)))
	require.Equal(t, http.StatusOK, sent.status, sent.body)

	listing := deviceListing(t, running, id)
	require.Len(t, listing.Items, 1, "the file is not listed")
	require.Equal(t, "memory/part.gcode", listing.Items[0].Path)
	require.Equal(t, int64(len(body)), listing.Items[0].Size)

	storages := deviceStorages(t, running, id)
	require.NotNil(t, storages.Items[0].FreeSpace)
	require.Equal(t, int64(1024-len(body)), *storages.Items[0].FreeSpace)
}

// A file the storage has no room for is refused before the machine reads it.
func TestTheEchoMachineRefusesAFileItHasNoRoomFor(t *testing.T) {
	t.Parallel()

	running, id := echoMachine(t, 8)
	body := "G28\nG1 X10 Y10\n"

	sent := uploadToDevice(t, running, id, "memory/part.gcode", strings.NewReader(body), int64(len(body)))
	require.Equal(t, http.StatusConflict, sent.status, sent.body)

	var problem struct {
		Code   string            `json:"code"`
		Params map[string]string `json:"params"`
	}

	require.NoError(t, json.Unmarshal([]byte(sent.body), &problem))
	require.Equal(t, "core.printer/TRANSFER_REFUSED", problem.Code)
	require.Equal(t, "NO_SPACE", problem.Params["machine_reason"])
	require.Empty(t, deviceListing(t, running, id).Items)
}

// A body that stops before the end leaves nothing on the machine.
func TestTheEchoMachineKeepsNothingOfABodyThatStops(t *testing.T) {
	t.Parallel()

	running, id := echoMachine(t, 1<<20)
	frames := watchEvents(t, running)

	const size = 200_000

	stopping := io.MultiReader(strings.NewReader(strings.Repeat("G1 X1\n", size/12)),
		failingReader{errors.New("the browser went away")})

	sent := tryUploadToDevice(t, running, id, "memory/part.gcode", stopping, size)
	require.Nil(t, sent, "a request whose body stopped was answered")

	// With no history store the route lists running transfers only, so the
	// end is read off the event stream.
	require.Eventually(t, func() bool {
		for _, frame := range frames() {
			if strings.Contains(frame, event.TypeDeviceTransferSettled) &&
				strings.Contains(frame, `"state":"`+event.TransferFailed+`"`) {
				return true
			}
		}

		return false
	}, settle, 25*time.Millisecond, "the transfer never ended as failed")

	require.Empty(t, deviceListing(t, running, id).Items, "a file whose body stopped is listed")
}

// echoMachine starts a core with the echo connector and one echo machine on
// it, and waits until the machine has reported its storage.
func echoMachine(t *testing.T, capacity int64) (*process, string) {
	t.Helper()

	running := start(t, t.TempDir(), lines("core:", "  log:", "    level: error",
		"  connectors:", "    "+echoInstance+":", "      type: echo"))

	return running, attachEchoMachine(t, running, capacity, nil)
}

// attachEchoMachine runs one echo machine against running, trusting trust on
// an API served over TLS, and waits until it has reported its storage.
func attachEchoMachine(t *testing.T, running *process, capacity int64, trust *tls.Config) string {
	t.Helper()

	machine, err := echodevice.New(echodevice.Config{
		BaseURL: running.url(""), Connector: echoInstance,
		Vendor: "Echo", Model: "echo-1", Serial: "ECHO-FILES-01", Firmware: "1.0.0",
		Report: 50 * time.Millisecond, Capacity: capacity, TLS: trust,
	})
	require.NoError(t, err)

	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan error, 1)

	go func() { done <- machine.Run(ctx) }()

	t.Cleanup(func() {
		stop()
		<-done
	})

	var id string

	require.Eventually(t, func() bool {
		listed := printers(t, running)
		if len(listed) != 1 || !listed[0].Connected {
			return false
		}

		id = listed[0].ID

		return len(deviceStorages(t, running, id).Items) == 1
	}, settle, 25*time.Millisecond, "the echo machine never reported its storage")

	require.True(t, slices.Contains(printers(t, running)[0].Capabilities,
		string(connectorapi.VerbFileUploadSequential)), "the echo machine does not read a file once")

	return id
}

func deviceStorages(t *testing.T, running *process, id string) httpapi.DeviceStorages {
	t.Helper()

	read := running.get(t, "/api/v1/devices/"+id+"/storages")
	require.Equal(t, http.StatusOK, read.status, read.body)

	var storages httpapi.DeviceStorages
	require.NoError(t, json.Unmarshal([]byte(read.body), &storages))

	return storages
}

// deviceListing reads the echo machine's storage.
func deviceListing(t *testing.T, running *process, id string) httpapi.DeviceListing {
	t.Helper()

	read := running.get(t, "/api/v1/devices/"+id+"/files?path="+echoStorage)
	require.Equal(t, http.StatusOK, read.status, read.body)

	var listing httpapi.DeviceListing
	require.NoError(t, json.Unmarshal([]byte(read.body), &listing))
	require.False(t, listing.Reading, "the listing was still being read")

	return listing
}

func uploadToDevice(t *testing.T, running *process, id, path string, body io.Reader, size int64) answer {
	t.Helper()

	sent := tryUploadToDevice(t, running, id, path, body, size)
	require.NotNil(t, sent, "the upload got no answer")

	return *sent
}

// tryUploadToDevice sends body as the file, stating size as its length. It
// answers nil when the request did not complete.
func tryUploadToDevice(t *testing.T, running *process, id, path string, body io.Reader, size int64) *answer {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), http.MethodPut,
		running.url("/api/v1/devices/"+id+"/files/content?path="+path), body)
	require.NoError(t, err)

	request.ContentLength = size
	request.Header.Set("Content-Type", "application/octet-stream")

	response, err := running.do(request)
	if err != nil {
		return nil
	}

	defer func() { _ = response.Body.Close() }()

	read, err := io.ReadAll(response.Body)
	require.NoError(t, err)

	return &answer{status: response.StatusCode, body: string(read), header: response.Header}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }
