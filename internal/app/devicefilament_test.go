package app

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/printer/simulator"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/sdk/event"
)

// A filament load runs for as long as the person at the printer takes, which is
// longer than the request budget. The caller is answered pending as soon as the
// printer takes the load, and the command's record ends as succeeded when the
// printer finishes, and not as timed_out at the budget.
//
// It runs on the wall clock, because the printer is a simulator behind a real
// socket, which testing/synctest cannot hold. The budget is wide enough for a
// loaded runner to hand the printer the load, and the load is twice the budget.
func TestALoadLongerThanTheRequestBudgetEndsAsSucceeded(t *testing.T) {
	t.Parallel()

	const (
		budget = 5 * time.Second
		load   = 2 * budget
	)

	dir := t.TempDir()
	running := storingPastOn(t, dir, historyEngine{Name: "sqlite", Config: func(*testing.T, string) string {
		return lines(
			"core:",
			"  log:",
			"    level: error",
			"  api:",
			"    request_timeout: "+budget.String(),
			"resources:",
			"  history:",
			"    past:",
			"      type: sqlite",
			"      config:",
			"        path: "+historyFile(dir),
			"        retention:",
			`          raw: "0"`,
		)
	}})

	runSimulator(t, running, simulator.Config{
		Model: "MK4", Serial: "SIM-SLOWLOAD", ToolTree: true, FilamentDuration: load,
	}, "")

	var id string

	require.Eventually(t, func() bool {
		for _, one := range printers(t, running) {
			if one.Serial == "SIM-SLOWLOAD" && stateOf(t, running, one.ID) == "IDLE" {
				id = one.ID

				return true
			}
		}

		return false
	}, settle, 50*time.Millisecond, "the simulated printer never reported IDLE")

	sent := time.Now()
	got := running.call(t, http.MethodPost, "/api/v1/devices/"+id+"/commands",
		`{"verb":"core.command.load_filament","args":{"filament":"PETG"}}`)
	answeredAfter := time.Since(sent)

	require.Equal(t, http.StatusOK, got.status, got.body)

	var result httpapi.PrinterResult
	require.NoError(t, json.Unmarshal([]byte(got.body), &result))
	require.True(t, result.OK, got.body)
	require.True(t, result.Pending, "a load longer than the budget was not answered pending: %s", got.body)
	require.NotEmpty(t, result.CommandID)
	require.Less(t, answeredAfter, budget, "the caller waited for the load and not only for the printer to take it")

	var record httpapi.HistoryCommand

	require.Eventually(t, func() bool {
		read := running.get(t, "/api/v1/commands/"+result.CommandID)
		if read.status != http.StatusOK {
			return false
		}

		require.NoError(t, json.Unmarshal([]byte(read.body), &record))

		return record.Status != ""
	}, settle, 100*time.Millisecond, "the load's record never settled")

	t.Logf("observed: answered pending after %v, the record settled %s after %v",
		answeredAfter, record.Status, record.Settled.Sub(record.Requested))

	require.Equal(t, event.CommandSucceeded, record.Status)
	require.GreaterOrEqual(t, record.Settled.Sub(record.Requested), load,
		"the record settled before the printer finished the load")
}
