package xbuddy_test

import (
	"bytes"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prusa3d/prusa-connect/internal/connector/xbuddy"
	"github.com/prusa3d/prusa-connect/internal/printer/simulator"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// slowFilament is how long the simulated printer takes to load or unload: past
// the 60s every other command waits, as a real load that heats first is.
const slowFilament = 3 * time.Minute

// withFilamentTool is a printer that reports its filament in the tree shape,
// as Buddy firmware 8.0 does, and takes duration to load or unload.
func withFilamentTool(duration time.Duration) rigOption {
	return withPrinter(func(cfg *simulator.Config) {
		cfg.ToolTree, cfg.FilamentDuration = true, duration
	})
}

// The firmware answers M701 and M702 with ACCEPTED at once and with FINISHED
// once the filament has moved, and refuses every other command until then. The
// caller is answered by FINISHED, with the new filament in the tool, and a
// command sent meanwhile waits for the load instead of being refused.
func TestALoadAndAnUnloadAreAnsweredWhenThePrinterFinishesThem(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		rig, session := startConnected(t, withFilamentTool(slowFilament))
		defer rig.stop(t)

		started := time.Now()
		loaded := make(chan error, 1)

		go func() {
			result, err := session.Do(rig.ctx, connectorapi.Command{
				Verb: xbuddy.VerbLoadFilament, Args: map[string]string{"filament": "PETG"},
			})
			if err == nil && !result.OK {
				t.Errorf("the printer refused the load: %s", result.Raw)
			}

			if err == nil && !bytes.Contains(result.Raw, []byte(`"FINISHED"`)) {
				t.Errorf("the load was answered by %s, want FINISHED", result.Raw)
			}

			loaded <- err
		}()

		time.Sleep(time.Second)
		synctest.Wait()

		info, err := session.Do(rig.ctx, connectorapi.Command{Verb: xbuddy.VerbSendInfo})
		if err != nil || !info.OK {
			t.Fatalf("SEND_INFO during a load: ok=%v err=%v raw=%s", info.OK, err, info.Raw)
		}

		if waited := time.Since(started); waited < slowFilament {
			t.Errorf("SEND_INFO went out %v into a load of %v, while the printer refuses it", waited, slowFilament)
		}

		if err = <-loaded; err != nil {
			t.Fatalf("load: %v", err)
		}

		if spool, _ := rig.printer.Spool("0"); spool.Material != "PETG" {
			t.Errorf("the tool holds %q once the load was answered, want PETG", spool.Material)
		}

		started = time.Now()

		unloaded, err := session.Do(rig.ctx, connectorapi.Command{Verb: xbuddy.VerbUnloadFilament})
		if err != nil || !unloaded.OK {
			t.Fatalf("unload: ok=%v err=%v raw=%s", unloaded.OK, err, unloaded.Raw)
		}

		if waited := time.Since(started); waited < slowFilament {
			t.Errorf("the unload was answered after %v, before the printer finished it", waited)
		}

		if spool, _ := rig.printer.Spool("0"); spool.Material != "" {
			t.Errorf("the tool holds %q once the unload was answered, want nothing", spool.Material)
		}
	})
}

// A load the printer never finishes, a person who never comes to the printer,
// still ends, at the filament deadline and not at the 60s of other commands.
func TestALoadThePrinterNeverFinishesEndsAtTheFilamentDeadline(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		rig, session := startConnected(t, withFilamentTool(time.Hour))
		defer rig.stop(t)

		started := time.Now()

		_, err := session.Do(rig.ctx, connectorapi.Command{Verb: xbuddy.VerbLoadFilament})
		if err == nil {
			t.Fatal("a load the printer never finished was reported carried out")
		}

		waited := time.Since(started)

		t.Logf("observed: the load ended after %v with %v", waited, err)

		if want := xbuddy.FilamentDeadline; waited < want || waited > want+settleAllowance {
			t.Errorf("the load waited %v, want about %v", waited, want)
		}

		assertUnansweredInTime(t, err)
	})
}

// With an MMU on, the firmware loads only the slot P names, and an M701
// without one does nothing. A load with no slot is refused, and the load
// reaches the slot the caller picked.
func TestALoadOnAnMMUReachesTheSlotPicked(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		rig, session := startConnected(t, withPrinter(func(cfg *simulator.Config) {
			cfg.ToolTree, cfg.MMU, cfg.FilamentDuration = true, true, slowFilament
		}))
		defer rig.stop(t)

		_, err := session.Do(rig.ctx, connectorapi.Command{
			Verb: xbuddy.VerbLoadFilament, Args: map[string]string{"filament": "PETG"},
		})
		if !fault.HasCode(err, connectorapi.ArgumentMissing.Code()) {
			t.Errorf("a load with no slot on an MMU answered %v, want ARGUMENT_MISSING", err)
		}

		result, err := session.Do(rig.ctx, connectorapi.Command{
			Verb: xbuddy.VerbLoadFilament, Args: map[string]string{"filament": "PETG", "slot": "2"},
		})
		if err != nil || !result.OK {
			t.Fatalf("load slot 2: ok=%v err=%v raw=%s", result.OK, err, result.Raw)
		}

		if spool, _ := rig.printer.Spool("0.2"); spool.Material != "PETG" {
			t.Errorf("slot 2 holds %q after the load, want PETG", spool.Material)
		}
	})
}

// A tool changer loads and unloads the head the caller names, and not the
// active one.
func TestALoadAndAnUnloadOnAToolChangerReachTheHeadPicked(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		rig, session := startConnected(t, withPrinter(func(cfg *simulator.Config) {
			cfg.Model, cfg.ToolTree, cfg.FilamentDuration = "XL", true, slowFilament
		}))
		defer rig.stop(t)

		result, err := session.Do(rig.ctx, connectorapi.Command{
			Verb: xbuddy.VerbLoadFilament, Args: map[string]string{"filament": "ASA", "tool": "3"},
		})
		if err != nil || !result.OK {
			t.Fatalf("load head 3: ok=%v err=%v raw=%s", result.OK, err, result.Raw)
		}

		if spool, _ := rig.printer.Spool("3"); spool.Material != "ASA" {
			t.Errorf("head 3 holds %q after the load, want ASA", spool.Material)
		}

		result, err = session.Do(rig.ctx, connectorapi.Command{
			Verb: xbuddy.VerbUnloadFilament, Args: map[string]string{"tool": "3"},
		})
		if err != nil || !result.OK {
			t.Fatalf("unload head 3: ok=%v err=%v raw=%s", result.OK, err, result.Raw)
		}

		if spool, _ := rig.printer.Spool("3"); spool.Material != "" {
			t.Errorf("head 3 holds %q after the unload, want nothing", spool.Material)
		}
	})
}

// The firmware offers the tag of the spool on the holder only to an M701 that
// names no filament. A load with no name takes the tag's spool, and a load that
// names a type takes that type and leaves the tag out.
func TestALoadWithNoNameTakesTheTagOfTheSpoolOnTheHolder(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		rig, session := startConnected(t, withFilamentTool(slowFilament))
		defer rig.stop(t)

		tagged := simulator.Spool{Material: "PETG", Tag: &simulator.Tag{
			InstanceUUID: "5e1f3c2a-0000-4000-8000-000000000001", Color: "#ff8000",
			FullWeight: 1000, FullLength: 330000,
		}}
		if err := rig.printer.LoadSpool("0", tagged); err != nil {
			t.Fatalf("put a tagged spool on the holder: %v", err)
		}

		if err := rig.printer.UnloadSpool("0"); err != nil {
			t.Fatalf("unload it: %v", err)
		}

		load := func(args map[string]string) simulator.Spool {
			t.Helper()

			result, err := session.Do(rig.ctx, connectorapi.Command{Verb: xbuddy.VerbLoadFilament, Args: args})
			if err != nil || !result.OK {
				t.Fatalf("load %v: ok=%v err=%v raw=%s", args, result.OK, err, result.Raw)
			}

			spool, _ := rig.printer.Spool("0")

			return spool
		}

		if spool := load(nil); spool.Material != "PETG" || spool.Tag == nil ||
			spool.Tag.InstanceUUID != tagged.Tag.InstanceUUID {
			t.Errorf("a load with no name loaded %+v, want the tagged PETG spool", spool)
		}

		if _, err := session.Do(rig.ctx, connectorapi.Command{Verb: xbuddy.VerbUnloadFilament}); err != nil {
			t.Fatalf("unload: %v", err)
		}

		if spool := load(map[string]string{"filament": "ASA"}); spool.Material != "ASA" || spool.Tag != nil {
			t.Errorf("a load of ASA loaded %+v, want ASA with no tag", spool)
		}
	})
}
