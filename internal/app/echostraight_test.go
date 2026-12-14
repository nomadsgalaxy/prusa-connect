package app

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
)

// The file a browser sends straight to an echo machine, end to end. The API is
// served over TLS, over HTTP/1.1 and over HTTP/2, with the device plane and
// the echo driver. The echo machine fetches the file over TLS too.

// echoMachineOverTLS is echoMachine with the API served over TLS. Its client
// speaks HTTP/2 when h2 is set and HTTP/1.1 otherwise.
func echoMachineOverTLS(t *testing.T, capacity int64, h2 bool) (*process, string) {
	t.Helper()

	dir := t.TempDir()
	pki := issue(t, dir)

	write(t, filepath.Join(dir, "config.yaml"), lines("core:", "  log:", "    level: error",
		"  api:", "    tls:",
		"      certificate: "+slashed(pki.certificate),
		"      key: "+slashed(pki.key),
		"  connectors:", "    "+echoInstance+":", "      type: echo"))
	recordOpenSetup(t, dir)

	protocols := []string{"http/1.1"}
	if h2 {
		protocols = []string{"h2", "http/1.1"}
	}

	running := launch(t, dir)
	running.origin = "https://"
	running.client = &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{
			RootCAs: pki.pool, ServerName: printerName, MinVersion: tls.VersionTLS12, NextProtos: protocols,
		},
		ForceAttemptHTTP2: h2,
	}}

	waitUntilReady(t, running)

	// A listener that stopped offering HTTP/2 would turn the HTTP/2 runs into
	// HTTP/1.1 ones, and they would still pass. The first answer says which
	// protocol the client got.
	probe, err := http.NewRequestWithContext(t.Context(), http.MethodGet, running.url("/api/v1/health"), nil)
	require.NoError(t, err)

	answered, err := running.do(probe)
	require.NoError(t, err)

	_, _ = io.Copy(io.Discard, answered.Body)
	_ = answered.Body.Close()

	major := 1
	if h2 {
		major = 2
	}

	require.Equal(t, major, answered.ProtoMajor, "the client spoke %s", answered.Proto)

	trust := &tls.Config{RootCAs: pki.pool, ServerName: printerName, MinVersion: tls.VersionTLS12}

	return running, attachEchoMachine(t, running, capacity, trust)
}

// runningTransfers lists the transfers the printer runs.
func runningTransfers(t *testing.T, running *process, id string) []httpapi.DeviceTransfer {
	t.Helper()

	read := running.get(t, "/api/v1/devices/"+id+"/transfers")
	require.Equal(t, http.StatusOK, read.status, read.body)

	var listed struct {
		Items []httpapi.DeviceTransfer `json:"items"`
	}

	require.NoError(t, json.Unmarshal([]byte(read.body), &listed))

	return listed.Items
}

// sendsNext checks the printer takes the next file, so the transfer before it
// freed the printer.
func sendsNext(t *testing.T, running *process, id string) {
	t.Helper()

	next := uploadToDevice(t, running, id, "memory/next.gcode", strings.NewReader("G28\n"), 4)
	require.Equal(t, http.StatusOK, next.status, "the printer was not free for the next file: %s", next.body)
}

// A client that goes away part way through the body ends its transfer, over
// HTTP/1.1 and over HTTP/2. The machine keeps nothing and takes the next file.
func TestTheEchoMachineDropsABodyWhoseClientLeft(t *testing.T) {
	t.Parallel()

	for _, h2 := range []bool{false, true} {
		t.Run("h2="+strconv.FormatBool(h2), func(t *testing.T) {
			t.Parallel()

			running, id := echoMachineOverTLS(t, 1<<20, h2)

			const size = 200_000

			leaving := io.MultiReader(strings.NewReader(strings.Repeat("G1 X1\n", 64<<10/6)),
				failingReader{errors.New("the browser went away")})

			require.Nil(t, tryUploadToDevice(t, running, id, "memory/part.gcode", leaving, size),
				"a request whose client left was answered")

			// The end is read off the listing, asked again until the transfer
			// is gone. A single event stream would share the connection with
			// the failed request over HTTP/2.
			require.Eventually(t, func() bool { return len(runningTransfers(t, running, id)) == 0 },
				settle, 25*time.Millisecond, "the transfer never ended")

			require.Empty(t, deviceListing(t, running, id).Items, "a file whose client left is listed")
			sendsNext(t, running, id)
		})
	}
}

// A client that stops sending part way through the body and keeps its
// connection open is stopped through the stop route at once. It does not get
// the minute its upload window would give it, over HTTP/1.1 or HTTP/2. The
// machine keeps nothing and takes the next file.
func TestTheStopRouteEndsAStalledUploadToTheEchoMachine(t *testing.T) {
	t.Parallel()

	for _, h2 := range []bool{false, true} {
		t.Run("h2="+strconv.FormatBool(h2), func(t *testing.T) {
			t.Parallel()

			running, id := echoMachineOverTLS(t, 1<<20, h2)

			// The client sends more than the head the server checks, then
			// nothing, with the connection open.
			client, sending := io.Pipe()
			t.Cleanup(func() { _ = sending.Close() })

			go func() { _, _ = sending.Write([]byte(strings.Repeat("G1 X1\n", 64<<10/6))) }()

			request, err := http.NewRequestWithContext(t.Context(), http.MethodPut,
				running.url("/api/v1/devices/"+id+"/files/content?path=memory/part.gcode"), client)
			require.NoError(t, err)

			request.ContentLength = 200_000

			// The status, or 0 when the request got no answer.
			answered := make(chan int, 1)

			go func() {
				response, doErr := running.do(request)
				if doErr != nil {
					answered <- 0

					return
				}

				_, _ = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
				answered <- response.StatusCode
			}()

			var transfers []httpapi.DeviceTransfer

			require.Eventually(t, func() bool {
				transfers = runningTransfers(t, running, id)

				return len(transfers) == 1 && transfers[0].BytesSent > 0
			}, settle, 25*time.Millisecond, "the upload never reached the machine")

			stop := running.call(
				t,
				http.MethodPost,
				"/api/v1/devices/"+id+"/transfers/"+transfers[0].TransferID+"/stop",
				"",
			)
			require.Less(t, stop.status, http.StatusMultipleChoices, stop.body)

			select {
			case status := <-answered:
				require.NotZero(t, status, "the stopped upload got no answer")
				require.NotEqual(t, http.StatusOK, status, "the stopped upload landed")
			case <-time.After(5 * time.Second):
				t.Fatal("the stop did not end the upload that waited for its client")
			}

			require.Empty(t, runningTransfers(t, running, id), "the transfer still runs")
			require.Empty(t, deviceListing(t, running, id).Items, "a stopped file is listed")
			sendsNext(t, running, id)
		})
	}
}
