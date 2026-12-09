package app

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/app/config"
	"github.com/prusa3d/prusa-connect/internal/discovery"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpfault"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// storedPrinterAddress is the machine-owned file's printer address member.
type storedPrinterAddress struct {
	address  string
	recorded bool
	refuse   error
}

func (s *storedPrinterAddress) PrinterAddress() (address string, recorded bool, err error) {
	return s.address, s.recorded, nil
}

func (s *storedPrinterAddress) RecordPrinterAddress(address string) error {
	if s.refuse != nil {
		return s.refuse
	}

	s.address, s.recorded = address, true

	return nil
}

// newTestPrinterAddress builds the service over a core whose
// core.frontend.printer_address is configured, with the operator's file
// setting the key only when operatorFile is true.
func newTestPrinterAddress(
	t *testing.T, configured string, operatorFile bool, store *storedPrinterAddress,
) *printerAddressService {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.yaml")
	if operatorFile {
		write(t, path, lines("core:", "  frontend:", "    printer_address: "+configured))
	}

	var core config.Core
	core.API.Addr = ":8080"
	core.Frontend.PrinterAddress = configured

	service := newPrinterAddress(t.Context(), core, path, store, nil, slog.New(slog.DiscardHandler))
	service.hosts = func() ([]discovery.RankedAddress, bool) {
		return []discovery.RankedAddress{
			{Addr: netip.MustParseAddr("192.168.1.50"), Interface: "eth0", Kind: discovery.KindNetwork},
			{Addr: netip.MustParseAddr("172.17.0.1"), Interface: "docker0", Kind: discovery.KindVirtual},
		}, false
	}

	return service
}

// TestThePrinterAddressTakesTheOperatorFirstThenTheStoredValueThenTheSetupFile
// is the precedence the add-printer page and GET /api/v1/ui share.
func TestThePrinterAddressTakesTheOperatorFirstThenTheStoredValueThenTheSetupFile(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		configured   string
		operatorFile bool
		store        storedPrinterAddress
		address      string
		source       string
	}{
		{"the operator's file wins over a stored value", "http://10.0.0.1:8080", true,
			storedPrinterAddress{address: "http://10.0.0.2:8080", recorded: true},
			"http://10.0.0.1:8080", httpapi.PrinterAddressFromFile},
		{"a stored value wins over the setup file", "http://10.0.0.1:8080", false,
			storedPrinterAddress{address: "http://10.0.0.2:8080", recorded: true},
			"http://10.0.0.2:8080", httpapi.PrinterAddressFromSettings},
		{"a stored empty address wins over the setup file", "http://10.0.0.1:8080", false,
			storedPrinterAddress{recorded: true}, "", httpapi.PrinterAddressAutomatic},
		{"the setup file holds when nothing is stored", "http://10.0.0.1:8080", false,
			storedPrinterAddress{}, "http://10.0.0.1:8080", httpapi.PrinterAddressFromSetup},
		{"nothing set follows the server", "", false, storedPrinterAddress{}, "", httpapi.PrinterAddressAutomatic},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			service := newTestPrinterAddress(t, tc.configured, tc.operatorFile, &tc.store)

			state, err := service.PrinterAddress(t.Context())
			require.NoError(t, err)
			require.Equal(t, tc.address, state.Address)
			require.Equal(t, tc.source, state.Source)
			require.Equal(t, tc.address, service.EffectivePrinterAddress())
		})
	}
}

// TestAStoredAddressIsAppliedAtOnce is the write the page makes when a person
// replaces a stale address: the answer after it is the new address.
func TestAStoredAddressIsAppliedAtOnce(t *testing.T) {
	t.Parallel()

	store := &storedPrinterAddress{}
	service := newTestPrinterAddress(t, "", false, store)

	state, err := service.SetPrinterAddress(t.Context(), " http://192.168.1.50:8080 ")
	require.NoError(t, err)
	require.Equal(t, "http://192.168.1.50:8080", state.Address)
	require.Equal(t, httpapi.PrinterAddressFromSettings, state.Source)
	require.Equal(t, "http://192.168.1.50:8080", store.address)
	require.Equal(t, "http://192.168.1.50:8080", service.EffectivePrinterAddress())
}

// TestAnEmptyAddressOverridesTheSetupFile is the clear button: the wizard's
// address is replaced by "follow the server", and that survives a restart
// because the empty value is recorded.
func TestAnEmptyAddressOverridesTheSetupFile(t *testing.T) {
	t.Parallel()

	store := &storedPrinterAddress{}
	service := newTestPrinterAddress(t, "http://10.0.0.1:8080", false, store)

	state, err := service.SetPrinterAddress(t.Context(), "")
	require.NoError(t, err)
	require.Empty(t, state.Address)
	require.Equal(t, httpapi.PrinterAddressAutomatic, state.Source)
	require.True(t, store.recorded)
	require.Empty(t, service.EffectivePrinterAddress())
}

func TestTheOperatorsFileRefusesAChangeAndKeepsItsValue(t *testing.T) {
	t.Parallel()

	store := &storedPrinterAddress{}
	service := newTestPrinterAddress(t, "http://10.0.0.1:8080", true, store)

	_, err := service.SetPrinterAddress(t.Context(), "http://192.168.1.50:8080")
	require.Error(t, err)

	var refused *fault.Fault
	require.ErrorAs(t, err, &refused)
	require.Equal(t, httpfault.CodeResourceNotWritable(), refused.Code())
	require.False(t, store.recorded, "a refused write reached the file")
	require.Equal(t, "http://10.0.0.1:8080", service.EffectivePrinterAddress())
}

func TestAnAddressAPrinterCannotDialIsRefusedBeforeItIsStored(t *testing.T) {
	t.Parallel()

	for _, address := range []string{"http://localhost:8080", "192.168.1.50", "http://192.168.1.50/path", "ftp://host"} {
		store := &storedPrinterAddress{}
		service := newTestPrinterAddress(t, "", false, store)

		_, err := service.SetPrinterAddress(t.Context(), address)
		require.Error(t, err, address)
		require.False(t, store.recorded, address)
	}
}

func TestARefusedWriteLeavesThePrinterAddressAsItWas(t *testing.T) {
	t.Parallel()

	store := &storedPrinterAddress{
		address: "http://10.0.0.2:8080", recorded: true, refuse: errors.New("read-only file system"),
	}
	service := newTestPrinterAddress(t, "", false, store)

	_, err := service.SetPrinterAddress(t.Context(), "http://192.168.1.50:8080")
	require.Error(t, err)
	require.Equal(t, "http://10.0.0.2:8080", service.EffectivePrinterAddress())
}

// TestThePrinterAddressReachesTheAppSettingsWithoutARestart holds the running
// server to the rule that a stored address shows at GET /api/v1/ui on the next
// request, and that the operator's file stays in charge.
func TestThePrinterAddressReachesTheAppSettingsWithoutARestart(t *testing.T) {
	t.Parallel()

	running := start(t, t.TempDir(), lines("core:", "  log:", "    level: error"))

	require.Empty(t, uiPrinterAddress(t, running))

	put := running.put(t, "/api/v1/printer-address", `{"address": "http://192.0.2.10:8080"}`)
	require.Equal(t, http.StatusOK, put.status, put.body)
	require.Equal(t, "http://192.0.2.10:8080", uiPrinterAddress(t, running))

	put = running.put(t, "/api/v1/printer-address", `{"address": ""}`)
	require.Equal(t, http.StatusOK, put.status, put.body)
	require.Empty(t, uiPrinterAddress(t, running))
}

func TestARunningServerRefusesAChangeWhileTheOperatorsFileSetsTheAddress(t *testing.T) {
	t.Parallel()

	running := start(t, t.TempDir(), lines("core:", "  log:", "    level: error",
		"  frontend:", "    printer_address: http://192.0.2.50:8080"))

	put := running.put(t, "/api/v1/printer-address", `{"address": "http://192.0.2.10:8080"}`)
	require.Equal(t, http.StatusConflict, put.status, put.body)
	require.Equal(t, "http://192.0.2.50:8080", uiPrinterAddress(t, running))

	read := running.get(t, "/api/v1/printer-address")
	require.Equal(t, http.StatusOK, read.status, read.body)
	require.Contains(t, read.body, `"source":"operator_file"`)
}

func uiPrinterAddress(t *testing.T, running *process) string {
	t.Helper()

	read := running.get(t, "/api/v1/ui")
	require.Equal(t, http.StatusOK, read.status, read.body)

	var settings httpapi.AppSettings
	require.NoError(t, json.Unmarshal([]byte(read.body), &settings))

	return settings.PrinterAddress
}

// TestAnUnreadableOperatorFileKeepsTheAddressFromBeingReplaced pins that a
// file the server cannot parse may set the key, so a PUT is refused.
func TestAnUnreadableOperatorFileKeepsTheAddressFromBeingReplaced(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.yaml")
	write(t, path, "core: [unclosed\n")

	store := &storedPrinterAddress{}
	service := newPrinterAddress(t.Context(), config.Core{}, path, store, nil, slog.New(slog.DiscardHandler))

	_, err := service.SetPrinterAddress(t.Context(), "http://192.168.1.50:8080")
	require.Error(t, err)
	require.False(t, store.recorded)

	var refused *fault.Fault
	require.ErrorAs(t, err, &refused)
	require.Equal(t, httpfault.CodeResourceNotWritable(), refused.Code())
}

// TestEachHostCarriesTheOriginAPrinterDials is the origin a row of the settings
// screen stores. It comes from the listener the printers use: their own when
// the connector asks for one, the API's otherwise, and https only where that
// listener holds a certificate. A listener bound to one address answers at that
// address alone, and one bound to loopback answers to no other machine. The
// wanted origins are for 192.168.1.50 and 10.0.0.5, in that order.
func TestEachHostCarriesTheOriginAPrinterDials(t *testing.T) {
	t.Parallel()

	own := func(addr string, secure bool) []deviceListener {
		spec := connectorapi.DeviceListener{Addr: addr}
		if secure {
			spec.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
		}

		return []deviceListener{{spec: spec}}
	}

	everywhere := func(origin string) []string {
		return []string{"http://192.168.1.50:" + origin, "http://10.0.0.5:" + origin}
	}

	secured := config.TLS{Certificate: "c.pem", Key: "k.pem"}

	cases := []struct {
		name     string
		api      config.Listener
		printers []deviceListener
		want     []string
	}{
		{"no host", config.Listener{Addr: ":8080"}, nil, everywhere("8080")},
		{"the IPv4 wildcard", config.Listener{Addr: "0.0.0.0:8080"}, nil, everywhere("8080")},
		{"the IPv6 wildcard", config.Listener{Addr: "[::]:8080"}, nil, everywhere("8080")},
		{"the IPv4 wildcard in IPv6 form", config.Listener{Addr: "[::ffff:0.0.0.0]:8080"}, nil, everywhere("8080")},
		{"one address", config.Listener{Addr: "192.168.1.50:8080"}, nil, []string{"http://192.168.1.50:8080", ""}},
		{"IPv4 loopback", config.Listener{Addr: "127.0.0.1:8080"}, nil, []string{"", ""}},
		{"IPv6 loopback", config.Listener{Addr: "[::1]:8080"}, nil, []string{"", ""}},
		{"localhost", config.Listener{Addr: "localhost:8080"}, nil, []string{"", ""}},
		{
			"an encrypted API listener",
			config.Listener{
				Addr: "0.0.0.0:8481",
				TLS:  secured,
			},
			nil,
			[]string{"https://192.168.1.50:8481", "https://10.0.0.5:8481"},
		},
		{"an encrypted listener of their own", config.Listener{Addr: ":8080"}, own(":8443", true),
			[]string{"https://192.168.1.50:8443", "https://10.0.0.5:8443"}},
		{"a plain listener of their own beside an encrypted API", config.Listener{Addr: ":8080", TLS: secured},
			own("0.0.0.0:8090", false), everywhere("8090")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			core := config.Core{API: tc.api}
			service := newPrinterAddress(t.Context(), core, filepath.Join(t.TempDir(), "config.yaml"),
				&storedPrinterAddress{}, tc.printers, slog.New(slog.DiscardHandler))
			service.hosts = func() ([]discovery.RankedAddress, bool) {
				return []discovery.RankedAddress{
					{Addr: netip.MustParseAddr("192.168.1.50"), Interface: "eth0", Kind: discovery.KindNetwork},
					{Addr: netip.MustParseAddr("10.0.0.5"), Interface: "eth1", Kind: discovery.KindNetwork},
				}, false
			}

			state, err := service.PrinterAddress(t.Context())
			require.NoError(t, err)

			got := make([]string, 0, len(state.Hosts))
			for _, host := range state.Hosts {
				got = append(got, host.Origin)
			}

			require.Equal(t, tc.want, got)
		})
	}
}

// TestAServerInAContainerListsNoAddresses is the answer when every address of
// this machine is the container's own: none is one a printer can dial.
func TestAServerInAContainerListsNoAddresses(t *testing.T) {
	t.Parallel()

	service := newTestPrinterAddress(t, "", false, &storedPrinterAddress{})
	service.hosts = func() ([]discovery.RankedAddress, bool) {
		return []discovery.RankedAddress{
			{Addr: netip.MustParseAddr("172.17.0.2"), Interface: "eth0", Kind: discovery.KindNetwork},
		}, true
	}

	state, err := service.PrinterAddress(t.Context())
	require.NoError(t, err)
	require.Empty(t, state.Hosts)
	require.True(t, state.Contained)
}
