package resourcehost_test

// Independent reviewer probes (not part of the candidate).

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prusa3d/prusa-connect/internal/app/resource"
	"github.com/prusa3d/prusa-connect/internal/app/resourcehost"
	"github.com/prusa3d/prusa-connect/internal/extension/supervisor"
	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/stretchr/testify/require"
)

func probeDriverConfig(t *testing.T, plugin *installed) string {
	return fmt.Sprintf(`resources:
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
}

func probeWired(t *testing.T, tune func(*supervisor.Policy)) *wired {
	return newWiredWith(t, nil, func(cfg *resourcehost.Config) {
		cfg.Policy = func(kind ref.Kind, d resource.Declaration) supervisor.Policy {
			policy := promptPolicy(kind, d)
			if kind == ref.KindDriver {
				policy.Breaker = nil
				if tune != nil {
					tune(&policy)
				}
			}
			return policy
		}
	})
}

// The real release goroutine (not a hand-written Reconcile) must apply a held
// Start for a readded UID once the printing callback reports no print.
func TestIndependentHeldReaddReleasesThroughRealReleaseLoop(t *testing.T) {
	w := probeWired(t, nil)
	plugin := install(t)
	instance, err := ref.New(ref.KindDriver, "example")
	require.NoError(t, err)
	config := probeDriverConfig(t, plugin)
	w.writeFile(config)
	require.NoError(t, w.store.Reload(t.Context()))
	w.waitReady(instance)
	old := w.store.Document().Instances[0]
	oldStamp, ok := w.host.DriverDeclaration(instance)
	require.True(t, ok)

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
	w.writeFile(config)
	require.NoError(t, w.store.Reload(t.Context()))
	next := w.store.Document().Instances[0]
	require.NotEqual(t, old.UID, next.UID)
	held, ok := w.host.DriverDeclaration(instance)
	require.True(t, ok)
	require.Equal(t, oldStamp, held, "old child must still serve while printing")

	// Still held after a second remove/readd cycle: the newest step wins.
	w.writeFile("resources: {}\n")
	require.NoError(t, w.store.Reload(t.Context()))
	w.writeFile(config)
	require.NoError(t, w.store.Reload(t.Context()))
	latest := w.store.Document().Instances[0]
	require.NotEqual(t, next.UID, latest.UID)
	held, ok = w.host.DriverDeclaration(instance)
	require.True(t, ok)
	require.Equal(t, oldStamp, held)

	printing.Store(false)
	start := time.Now()
	require.Eventually(t, func() bool {
		stamp, serving := w.host.DriverDeclaration(instance)
		return serving && stamp == resourcehost.DeclarationStamp(latest)
	}, 45*time.Second, 100*time.Millisecond, "real release loop did not apply the newest readd")
	t.Logf("released after %s", time.Since(start))
}

// A held remove with no readd must stop the child when the print ends.
func TestIndependentHeldRemoveStopsThroughRealReleaseLoop(t *testing.T) {
	w := probeWired(t, nil)
	plugin := install(t)
	instance, err := ref.New(ref.KindDriver, "example")
	require.NoError(t, err)
	w.writeFile(probeDriverConfig(t, plugin))
	require.NoError(t, w.store.Reload(t.Context()))
	w.waitReady(instance)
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
	_, ok := w.host.DriverDeclaration(instance)
	require.True(t, ok)
	printing.Store(false)
	require.Eventually(t, func() bool {
		_, serving := w.host.DriverDeclaration(instance)
		return !serving
	}, 45*time.Second, 100*time.Millisecond)
}

// Host.DriverDeclaration passes context.Background(). With the bulkhead full,
// it waits for a slot with no deadline of its own, beyond CallTimeout.
func TestIndependentDriverDeclarationWaitOnFullBulkhead(t *testing.T) {
	w := probeWired(t, func(p *supervisor.Policy) {
		p.Concurrency = 1
		p.CallTimeout = 200 * time.Millisecond
	})
	plugin := install(t)
	instance, err := ref.New(ref.KindDriver, "example")
	require.NoError(t, err)
	w.writeFile(probeDriverConfig(t, plugin))
	require.NoError(t, w.store.Reload(t.Context()))
	w.waitReady(instance)
	_, ok := w.host.DriverDeclaration(instance)
	require.True(t, ok)

	runner, ok := w.host.Instance(instance)
	require.True(t, ok)
	release := make(chan struct{})
	entered := make(chan struct{})
	go func() {
		_ = supervisor.CallVoid(context.Background(), runner, "reviewer_slot", func(context.Context, any) error {
			close(entered)
			<-release // ignores its context, like a wedged route handler
			return nil
		})
	}()
	<-entered

	done := make(chan time.Duration, 1)
	began := time.Now()
	go func() {
		_, _ = w.host.DriverDeclaration(instance)
		done <- time.Since(began)
	}()
	select {
	case d := <-done:
		t.Logf("DriverDeclaration returned after %s with the bulkhead full", d)
	case <-time.After(10 * 200 * time.Millisecond):
		close(release)
		d := <-done
		t.Fatalf("DriverDeclaration still waiting after 10x CallTimeout with a full bulkhead; returned only %s after the slot freed", d)
	}
	close(release)
}

// Saturation belongs to one driver call lane, not declaration observations.
// Cancelled admission and shutdown must also leave no borrowed authority.
func TestDeclarationMultiDriverSaturationCancellationAndShutdown(t *testing.T) {
	w := probeWired(t, func(p *supervisor.Policy) { p.Concurrency = 1; p.CallTimeout = 200 * time.Millisecond })
	plugin := install(t)
	first, _ := ref.New(ref.KindDriver, "example")
	second, _ := ref.New(ref.KindDriver, "second")
	config := probeDriverConfig(t, plugin)
	// Both instances use the same reviewed synthetic module, with separate lanes.
	config += fmt.Sprintf(`    second:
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
	w.waitReady(first)
	w.waitReady(second)
	expected := map[ref.Ref]string{}
	for _, d := range w.store.Document().Instances {
		expected[d.Ref] = resourcehost.DeclarationStamp(d)
	}
	runner, ok := w.host.Instance(first)
	require.True(t, ok)
	release := make(chan struct{})
	entered := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_ = supervisor.CallVoid(context.Background(), runner, "saturated", func(context.Context, any) error { close(entered); <-release; return nil })
	}()
	<-entered
	defer func() { close(release); <-finished }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	called := false
	err := supervisor.CallVoid(ctx, runner, "cancelled_waiter", func(context.Context, any) error { called = true; return nil })
	require.Error(t, err)
	require.False(t, called)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			for _, r := range []ref.Ref{first, second} {
				stamp, serving := w.host.DriverDeclaration(r)
				if !serving || stamp != expected[r] {
					t.Errorf("wrong authority for %s: %q serving=%v", r, stamp, serving)
					return
				}
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("declaration reads blocked on saturated driver")
	}
	// Stop after releasing the intentionally uncooperative call; shutdown may
	// legitimately wait for transport work, declaration reads may not wait for it.
}

func TestDeclarationConcurrentReplacementAndShutdown(t *testing.T) {
	w := probeWired(t, nil)
	plugin := install(t)
	instance, _ := ref.New(ref.KindDriver, "example")
	config := probeDriverConfig(t, plugin)
	w.writeFile(config)
	require.NoError(t, w.store.Reload(t.Context()))
	w.waitReady(instance)
	allowed := map[string]bool{resourcehost.DeclarationStamp(w.store.Document().Instances[0]): true}
	observations := make(chan string, 10000)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			stamp, ok := w.host.DriverDeclaration(instance)
			if ok {
				select {
				case observations <- stamp:
				default:
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()
	for range 3 {
		w.writeFile("resources: {}\n")
		require.NoError(t, w.store.Reload(t.Context()))
		w.writeFile(config)
		require.NoError(t, w.store.Reload(t.Context()))
		allowed[resourcehost.DeclarationStamp(w.store.Document().Instances[0])] = true
		w.waitReady(instance)
	}
	w.stop()
	close(stop)
	<-done
	close(observations)
	for stamp := range observations {
		require.True(t, allowed[stamp], "stamp must come from an actual serving child: %s", stamp)
	}
	_, ok := w.host.DriverDeclaration(instance)
	require.False(t, ok, "stopped child grants no declaration")
}
