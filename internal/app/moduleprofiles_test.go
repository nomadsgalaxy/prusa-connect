package app

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/prusa3d/prusa-connect/internal/printer/capability"
	"github.com/prusa3d/prusa-connect/internal/printer/profile"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/manifest"
	"github.com/stretchr/testify/require"
)

// Synthetic capability sets test resolver bounds; they are not a hardware capability claim.
const inlineProfileFixture = `{"schema":1,"profiles":[{"model":"Snapmaker U1","device_type_id":"","firmware_device_type_id":"","firmware":{"from":"1.5.2","to":"1.5.3"},"capabilities":{"core.command.send_state_info":{"flag":true}}}]}`

func TestInlineProfilesUseExistingSemanticValidation(t *testing.T) {
	require.Equal(t, profile.CurrentSchema, manifest.DriverProfileSchema)
	registry, err := moduleProfiles([]byte(inlineProfileFixture))
	require.NoError(t, err)
	require.Len(t, registry.Profiles, 1)
	for _, raw := range []string{
		strings.Replace(inlineProfileFixture, `"schema":1`, `"schema":2`, 1),
		strings.Replace(inlineProfileFixture, `"flag":true`, `"flag":false`, 1),
		strings.Replace(inlineProfileFixture, `"from":"1.5.2"`, `"from":"unknown"`, 1),
		strings.Replace(inlineProfileFixture, `"model":`, `"unrecognized":true,"model":`, 1),
	} {
		_, err := moduleProfiles([]byte(raw))
		require.ErrorIs(t, err, errBadDriverBlock)
	}
	// The real administrative installer check, not only the helper, refuses malformed semantics.
	held := manifest.Manifest{Driver: &manifest.Driver{Dialect: json.RawMessage(`{"needs":"address"}`), Baseline: json.RawMessage(`{"core.command.send_state_info":{"flag":true}}`), Profiles: json.RawMessage(strings.Replace(inlineProfileFixture, `"flag":true`, `"flag":false`, 1))}}
	require.Error(t, installableUnder(ref.KindDriver, held))
}

func TestInlineProfileRecognizesOnlyCoveredFirmwareAndCannotWiden(t *testing.T) {
	registry, err := moduleProfiles([]byte(inlineProfileFixture))
	require.NoError(t, err)
	resolver := capability.NewResolver(registry, slog.New(slog.DiscardHandler))
	baseline := connectorapi.Set{"core.command.send_state_info": {Flag: true}, "core.command.set_printer_ready": {Flag: true}}
	identity := connectorapi.Identity{Model: "Snapmaker U1", Firmware: connectorapi.NewFirmwareLabel("1.5.2")}
	result := resolver.Resolve(t.Context(), baseline, identity, nil, 1)
	require.True(t, result.ProfileMatched)
	require.Len(t, result.Capabilities, 1)
	// A known profile does not override a stricter baseline or live probe.
	require.Empty(t, resolver.Resolve(t.Context(), connectorapi.Set{}, identity, nil, 2).Capabilities)
	require.Empty(t, resolver.Resolve(t.Context(), baseline, identity, connectorapi.Set{}, 3).Capabilities)
	for _, firmware := range []string{"", "unknown", "1.5.1", "1.5.3", "2.0.0"} {
		identity.Firmware = connectorapi.NewFirmwareLabel(firmware)
		require.False(t, resolver.Resolve(t.Context(), baseline, identity, nil, 4).ProfileMatched)
	}
	identity.Model = "MINI"
	identity.Firmware = connectorapi.NewFirmwareLabel("1.5.2")
	require.False(t, resolver.Resolve(t.Context(), baseline, identity, nil, 5).ProfileMatched)
	// Load returns fresh owned maps: mutating one parse cannot change the next.
	delete(registry.Profiles[0].Capabilities, "core.command.send_state_info")
	again, err := moduleProfiles([]byte(inlineProfileFixture))
	require.NoError(t, err)
	require.True(t, again.Profiles[0].Capabilities["core.command.send_state_info"].Flag)
}

func TestInstalledDriverDeclarationOwnsManifestBytes(t *testing.T) {
	offered := &manifest.Driver{Dialect: json.RawMessage(`{"needs":"address"}`), Baseline: json.RawMessage(`{}`), Profiles: json.RawMessage(inlineProfileFixture)}
	recorded := driverBlockOf(offered)
	offered.Profiles[0] = '!'
	offered.Dialect[0] = '!'
	offered.Baseline[0] = '!'
	require.True(t, json.Valid(recorded.Profiles))
	require.True(t, json.Valid(recorded.Dialect))
	require.True(t, json.Valid(recorded.Baseline))
}
