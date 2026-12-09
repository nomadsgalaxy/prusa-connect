package resource_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestThePrinterAddressIsAbsentUntilAPersonSetsIt leaves
// core.frontend.printer_address in charge on a server nobody has touched.
func TestThePrinterAddressIsAbsentUntilAPersonSetsIt(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	address, recorded, err := h.store.PrinterAddress()
	require.NoError(t, err)
	require.False(t, recorded)
	require.Empty(t, address)
}

// TestTheRecordedPrinterAddressIsReadBackEvenWhenEmpty stores an empty
// address too, because a person who cleared an address the setup file wrote
// has made a choice, and it has to outlive a restart.
func TestTheRecordedPrinterAddressIsReadBackEvenWhenEmpty(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	require.NoError(t, h.store.RecordTimeServerEnabled(true))
	require.NoError(t, h.store.RecordPrinterAddress("http://192.168.1.50:8080"))

	address, recorded, err := h.store.PrinterAddress()
	require.NoError(t, err)
	require.True(t, recorded)
	require.Equal(t, "http://192.168.1.50:8080", address)

	require.NoError(t, h.store.RecordPrinterAddress(""))

	address, recorded, err = h.store.PrinterAddress()
	require.NoError(t, err)
	require.True(t, recorded, "an empty address is a recorded choice")
	require.Empty(t, address)

	enabled, _, err := h.store.TimeServerEnabled()
	require.NoError(t, err)
	require.True(t, enabled, "the write changed another member of the file")

	var onDisk map[string]json.RawMessage

	content, err := os.ReadFile(h.paths.Overlay)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(content, &onDisk))
	require.JSONEq(t, `{"address": ""}`, string(onDisk["printer_address"]))
}
