package capability

import (
	"github.com/prusa3d/prusa-connect/internal/printer/profile"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/stretchr/testify/require"
	"log/slog"
	"sync"
	"testing"
)

func TestProfileSnapshotsShareEpochClockButNotMutableData(t *testing.T) {
	root := NewResolver(profile.Registry{}, slog.New(slog.DiscardHandler))
	registry := profile.Registry{Schema: 1, Profiles: []profile.Profile{{Model: "Snapmaker U1", Firmware: profile.Range{From: "1.5.2", To: "1.5.3"}, Capabilities: connectorapi.Set{"core.command.send_state_info": {Flag: true}}}}}
	snapshot := root.WithProfiles(registry)
	delete(registry.Profiles[0].Capabilities, "core.command.send_state_info")
	identity := connectorapi.Identity{UnitUID: "synthetic", Model: "Snapmaker U1", Firmware: connectorapi.NewFirmwareLabel("1.5.2")}
	baseline := connectorapi.Set{"core.command.send_state_info": {Flag: true}}
	a := snapshot.Arrive(t.Context(), baseline, identity, nil)
	require.True(t, a.ProfileMatched)
	require.Len(t, a.Capabilities, 1)
	other := snapshot.WithProfiles(profile.Registry{})
	b := other.Arrive(t.Context(), baseline, identity, nil)
	require.Greater(t, b.Epoch, a.Epoch)
	epochs := make(chan uint64, 40)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { epochs <- snapshot.Arrive(t.Context(), baseline, identity, nil).Epoch })
		wg.Go(func() { epochs <- other.Arrive(t.Context(), baseline, identity, nil).Epoch })
	}
	wg.Wait()
	close(epochs)
	seen := map[uint64]bool{}
	for epoch := range epochs {
		require.False(t, seen[epoch])
		seen[epoch] = true
		require.Greater(t, epoch, b.Epoch)
	}
}
