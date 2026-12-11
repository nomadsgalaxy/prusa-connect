package resourcehost_test

import (
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/prusa3d/prusa-connect/internal/app/resource"
	"github.com/prusa3d/prusa-connect/internal/app/resourcehost"
	"github.com/prusa3d/prusa-connect/internal/extension/supervisor"
	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/stretchr/testify/require"
)

func TestServingChildIdentitySurvivesHeldRemoveReaddAndReconnect(t *testing.T) {
	w := newWiredWith(t, nil, func(cfg *resourcehost.Config) {
		cfg.Policy = func(kind ref.Kind, d resource.Declaration) supervisor.Policy {
			policy := promptPolicy(kind, d)
			if kind == ref.KindDriver {
				policy.Breaker = nil
			}
			return policy
		}
	})
	plugin := install(t)
	instance, err := ref.New(ref.KindDriver, "example")
	require.NoError(t, err)
	config := fmt.Sprintf(`resources:
  driver:
    example:
      type: %s
      runtime: service
      enabled: true
      service:
        path: %s
        checksum: %s
        contract_major: 1
`, pluginType, filepath.ToSlash(plugin.dir), plugin.checksum)
	w.writeFile(config)
	require.NoError(t, w.store.Reload(t.Context()))
	require.Empty(t, w.store.Document().Failures)

	w.waitReady(instance)
	old := w.store.Document().Instances[0]
	oldStamp, ok := w.host.DriverDeclaration(instance)
	require.True(t, ok)
	require.Equal(t, resourcehost.DeclarationStamp(old), oldStamp)
	var printing atomic.Bool
	printing.Store(true)
	w.host.HoldDrivers(func(ref.Ref) []string {
		if printing.Load() {
			return []string{"synthetic-print"}
		}
		return nil
	})
	w.writeFile("resources: {}\n")
	require.NoError(t, w.store.Reload(t.Context()))
	held, ok := w.host.DriverDeclaration(instance)
	require.True(t, ok)
	require.Equal(t, oldStamp, held)
	w.writeFile(config)
	require.NoError(t, w.store.Reload(t.Context()))
	next := w.store.Document().Instances[0]
	require.NotEqual(t, old.UID, next.UID)
	require.Equal(t, old.Generation, next.Generation)
	held, ok = w.host.DriverDeclaration(instance)
	require.True(t, ok)
	require.Equal(t, oldStamp, held, "held old child cannot impersonate the new UID")
	require.NotEqual(t, resourcehost.DeclarationStamp(next), held)
	// A supervisor reconnect while held rebuilds the old adopted spec.
	before, _ := w.host.Status(instance)
	require.True(t, w.host.Restart(instance))
	w.await(func() bool {
		stamp, serving := w.host.DriverDeclaration(instance)
		status, _ := w.host.Status(instance)
		return serving && stamp == oldStamp && status.Attempt > before.Attempt
	}, "old held child reconnect", func() string { return w.describe(instance) })
	// Explicitly release the synthetic hold, then apply the current declaration.
	printing.Store(false)
	require.NoError(t, w.host.Reconcile(t.Context(), resource.Plan{Steps: []resource.Step{{Ref: instance, Previous: old, Desired: next, Outcome: resource.OutcomeReplace}}}))
	w.await(func() bool {
		stamp, serving := w.host.DriverDeclaration(instance)
		return serving && stamp == resourcehost.DeclarationStamp(next)
	}, "new installed identity serving", func() string { return w.describe(instance) })
}
