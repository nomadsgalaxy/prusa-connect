package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/authz"
)

// fakePrinterAddress is the stored address as the routes see it.
type fakePrinterAddress struct {
	mu      sync.Mutex
	address string
	sets    int
}

func (f *fakePrinterAddress) PrinterAddress(context.Context) (PrinterAddressState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.state(), nil
}

func (f *fakePrinterAddress) SetPrinterAddress(_ context.Context, address string) (PrinterAddressState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.address = address
	f.sets++

	return f.state(), nil
}

func (f *fakePrinterAddress) EffectivePrinterAddress() string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.address
}

func (f *fakePrinterAddress) state() PrinterAddressState {
	source := PrinterAddressAutomatic
	if f.address != "" {
		source = PrinterAddressFromSettings
	}

	return PrinterAddressState{
		Address: f.address,
		Source:  source,
		Hosts: []PrinterAddressHost{{
			Address: "192.168.1.10", Interface: "eth0", Kind: "network", Origin: "http://192.168.1.10:8080",
		}},
	}
}

func printerAddressHandler(
	t *testing.T, grants GrantStore, principal string, settings PrinterAddressSettings,
) http.Handler {
	t.Helper()

	return discoveryServerWith(t, grants, principal, nil, &fakeReadiness{report: readyReport()},
		func(cfg *Config) { cfg.PrinterAddress = settings })
}

func TestAViewerReadsThePrinterAddress(t *testing.T) {
	t.Parallel()

	grants := &orgRoleGrants{}
	viewer := printerAddressHandler(t, grants, "user:viewer", &fakePrinterAddress{address: "http://192.168.1.50:8080"})
	rec := call(t, viewer, http.MethodGet, printerAddressPath, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var body PrinterAddressState
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, PrinterAddressState{
		Address: "http://192.168.1.50:8080",
		Source:  PrinterAddressFromSettings,
		Hosts: []PrinterAddressHost{{
			Address: "192.168.1.10", Interface: "eth0", Kind: "network", Origin: "http://192.168.1.10:8080",
		}},
	}, body)
	require.Equal(t, []authz.Object{linkKindObject(t)}, grants.objects,
		"the read is decided on the link resource kind")
}

func TestAViewerMayNotStoreThePrinterAddress(t *testing.T) {
	t.Parallel()

	settings := &fakePrinterAddress{}
	rec := call(t, printerAddressHandler(t, &orgRoleGrants{}, "user:viewer", settings),
		http.MethodPut, printerAddressPath, `{"address": "http://192.168.1.50:8080"}`)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Zero(t, settings.sets, "a refused caller changed the address")
}

// TestACallerWithNoRoleIsRefusedThePrinterAddress is a signed-in person the
// graph grants nothing: the addresses of this machine are not theirs to read.
func TestACallerWithNoRoleIsRefusedThePrinterAddress(t *testing.T) {
	t.Parallel()

	settings := &fakePrinterAddress{address: "http://192.168.1.50:8080"}
	handler := printerAddressHandler(t, &fakeGrantStore{}, "user:nobody", settings)

	rec := call(t, handler, http.MethodGet, printerAddressPath, "")
	body := requireProblem(t, rec, http.StatusForbidden)
	require.Equal(t, authz.CodeAccessDenied(), body.Code)
	require.NotContains(t, rec.Body.String(), "192.168.1.50")

	rec = call(t, handler, http.MethodPut, printerAddressPath, `{"address": "http://192.168.1.60:8080"}`)
	requireProblem(t, rec, http.StatusForbidden)
	require.Zero(t, settings.sets)
}

func TestAnAdministratorStoresThePrinterAddress(t *testing.T) {
	t.Parallel()

	settings := &fakePrinterAddress{}
	rec := call(t, printerAddressHandler(t, &orgRoleGrants{admin: true}, "user:admin", settings),
		http.MethodPut, printerAddressPath, `{"address": "http://192.168.1.50:8080"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "http://192.168.1.50:8080", settings.EffectivePrinterAddress())
}

func TestAServerWithNoPrinterAddressStoreReportsAutomaticAndRefusesAChange(t *testing.T) {
	t.Parallel()

	handler := printerAddressHandler(t, &orgRoleGrants{admin: true}, "user:admin", nil)

	rec := call(t, handler, http.MethodGet, printerAddressPath, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"source": "automatic", "hosts": [], "contained": false}`, rec.Body.String())

	rec = call(t, handler, http.MethodPut, printerAddressPath, `{"address": "http://192.168.1.50:8080"}`)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
}

// TestTheAppSettingsAnswerTheStoredAddressWithoutARestart holds the
// unauthenticated answer to the value in force, which a write changes.
func TestTheAppSettingsAnswerTheStoredAddressWithoutARestart(t *testing.T) {
	t.Parallel()

	settings := &fakePrinterAddress{}
	handler := printerAddressHandler(t, &orgRoleGrants{admin: true}, "user:admin", settings)

	rec := call(t, handler, http.MethodGet, appSettingsPath, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "printer_address")

	rec = call(t, handler, http.MethodPut, printerAddressPath, `{"address": "http://192.168.1.50:8080"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = call(t, handler, http.MethodGet, appSettingsPath, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"printer_address":"http://192.168.1.50:8080"`)
	require.NotContains(t, rec.Body.String(), "hosts", "the unauthenticated answer carries no address of this machine")
}
