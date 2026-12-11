package app

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/prusa3d/prusa-connect/internal/printer/capability"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/stretchr/testify/require"
)

const boundReadyBaseline = `{"core.command.send_state_info":{"flag":true},` +
	`"core.command.set_printer_ready":{"flag":true},` +
	`"core.command.set_printer_ready#session_id":{"flag":true,"kind":"string","required":true,"state_source":{"path":"/vendor/readiness","field":"session_id"}},` +
	`"core.command.set_printer_ready#epoch":{"flag":true,"kind":"integer","required":true,"min":1,"has_min":true,"state_source":{"path":"/vendor/readiness","field":"epoch"}}}`

// The install-time decoder is strict; it must accept the new field and still
// refuse any other unknown one.
func TestDriverBlockAcceptsAStateSourceAndStillRefusesUnknownFields(t *testing.T) {
	baseline, err := driverOf(json.RawMessage(`{"needs":"address"}`), json.RawMessage(boundReadyBaseline))
	require.NoError(t, err)
	require.Equal(t, &connectorapi.StateSource{Path: "/vendor/readiness", Field: "epoch"},
		baseline["core.command.set_printer_ready#epoch"].StateSource)

	for _, raw := range []string{
		strings.Replace(boundReadyBaseline, `"state_source":{"path"`, `"state_sourcex":{"path"`, 1),
		strings.Replace(boundReadyBaseline, `"field":"epoch"}`, `"field":"epoch","extra":1}`, 1),
	} {
		_, err = driverOf(json.RawMessage(`{"needs":"address"}`), json.RawMessage(raw))
		require.ErrorIs(t, err, errBadDriverBlock)
	}
}

// Through the real resolver: a profile that repeats the source keeps it; a
// profile without it keeps the verb and the required argument but no source.
func TestResolvedCapabilitiesCarryAStateSourceOnlyWhenTheProfileAgrees(t *testing.T) {
	baseline, err := driverOf(json.RawMessage(`{"needs":"address"}`), json.RawMessage(boundReadyBaseline))
	require.NoError(t, err)
	identity := connectorapi.Identity{Model: "Snapmaker U1", Firmware: connectorapi.NewFirmwareLabel("1.5.2")}
	profileWith := `{"schema":1,"profiles":[{"model":"Snapmaker U1","device_type_id":"","firmware_device_type_id":"","firmware":{"from":"1.5.2","to":"1.5.3"},"capabilities":` + boundReadyBaseline + `}]}`

	for name, raw := range map[string]string{
		"agrees":  profileWith,
		"lacks":   strings.ReplaceAll(strings.ReplaceAll(profileWith, `,"state_source":{"path":"/vendor/readiness","field":"session_id"}`, ""), `,"state_source":{"path":"/vendor/readiness","field":"epoch"}`, ""),
		"differs": strings.Replace(profileWith, `"field":"epoch"`, `"field":"generation"`, 1),
	} {
		registry, err := moduleProfiles([]byte(raw))
		require.NoError(t, err, name)
		result := capability.NewResolver(registry, slog.New(slog.DiscardHandler)).Resolve(t.Context(), baseline, identity, nil, 1)
		require.True(t, result.ProfileMatched, name)
		require.True(t, result.Capabilities.Has(connectorapi.VerbSetPrinterReady), name)
		epoch := result.Capabilities["core.command.set_printer_ready#epoch"]
		require.True(t, epoch.Required, name)
		if name == "agrees" {
			require.Equal(t, &connectorapi.StateSource{Path: "/vendor/readiness", Field: "epoch"}, epoch.StateSource)
		} else {
			require.Nil(t, epoch.StateSource, name)
		}
	}
}
