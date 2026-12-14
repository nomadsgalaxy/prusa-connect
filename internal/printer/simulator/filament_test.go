package simulator_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prusa3d/prusa-connect/internal/printer/simulator"
)

// TestALoadOverTheWireRunsAsABackgroundGCode is the lifecycle of M701 on Buddy
// firmware: ACCEPTED at once, BUSY while it heats and loads, every other
// command refused meanwhile, then FINISHED and an INFO with the new material.
func TestALoadOverTheWireRunsAsABackgroundGCode(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		messages := make(chan observed, 64)
		sessions := make(chan string, 8)

		host := newHost(t)
		host.onMessage = func(fingerprint string, payload map[string]any) {
			messages <- observed{fingerprint: fingerprint, payload: payload}
		}
		host.onSession = func(fingerprint string) { sessions <- fingerprint }

		printer, err := simulator.New(simulator.Config{
			Model: "COREONE", BaseURL: host.baseURL(), Dial: host.dial, ToolTree: true,
			IdlePeriod: time.Second, FilamentDuration: 4 * time.Second,
		})
		if err != nil {
			t.Fatalf("new printer: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())

		if registerErr := printer.Register(ctx); registerErr != nil {
			t.Fatalf("register: %v", registerErr)
		}

		done := make(chan error, 1)
		go func() { done <- printer.Run(ctx) }()

		<-sessions

		load, err := host.sendGCode(printer.Fingerprint(), `M701 S"PETG" W2`)
		if err != nil {
			t.Fatalf("load: send: %v", err)
		}

		if accepted := awaitEvent(t, messages, "ACCEPTED"); accepted["state"] != "BUSY" {
			t.Errorf("the ACCEPTED for a load carries state %v, want BUSY", accepted["state"])
		}

		if _, err = host.send(printer.Fingerprint(), "SEND_INFO", nil); err != nil {
			t.Fatalf("info: send: %v", err)
		}

		if rejected := awaitEvent(t, messages, "REJECTED"); rejected["reason"] != nil {
			t.Errorf("a command during a load is refused with reason %v, want none", rejected["reason"])
		}

		finished := awaitEvent(t, messages, "FINISHED")
		if id, _ := finished["command_id"].(float64); uint32(id) != load {
			t.Errorf("FINISHED answers command %v, want %d", finished["command_id"], load)
		}

		info := awaitEvent(t, messages, "INFO")
		tools, _ := info["data"].(map[string]any)["tools"].(map[string]any)
		instance, _ := tools["0"].(map[string]any)["material_package_instance"].(map[string]any)
		material, _ := instance["package"].(map[string]any)["material"].(map[string]any)

		if material["abbreviation"] != "PETG" {
			t.Errorf("the INFO after the load reports %v, want PETG", instance)
		}

		if got := printer.State(); got != "IDLE" {
			t.Errorf("the printer reports %s after the load, want IDLE", got)
		}

		cancel()
		<-done
		host.stop()
	})
}
