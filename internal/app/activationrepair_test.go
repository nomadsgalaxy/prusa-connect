package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/prusa3d/prusa-connect/internal/app/config/install"
	"github.com/prusa3d/prusa-connect/internal/app/resourcehost"
	"github.com/prusa3d/prusa-connect/internal/extension/host"
	"github.com/prusa3d/prusa-connect/internal/extension/registry"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/driverwire"
	"github.com/prusa3d/prusa-connect/sdk/extension"
	"github.com/prusa3d/prusa-connect/sdk/wirerpc"
	"reflect"
	"testing"
	"time"

	"github.com/prusa3d/prusa-connect/internal/app/resource"
	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/sdk/deviceapi"
	"github.com/stretchr/testify/require"
)

func TestNewUIDCannotBorrowOldServingActivation(t *testing.T) {
	p, f := declarationProvider(t)
	old := f.doc.Instances[0]
	require.True(t, p.current("native", declarationStamp(old)))
	next := old
	next.UID = ref.UID{1}
	f.mu.Lock()
	f.doc = resource.Document{Version: "readded", Instances: []resource.Declaration{next}}
	f.mu.Unlock()
	require.False(t, p.current("native", declarationStamp(next)), "new UID requires its own serving process, not only generation one")
}

type interleavedActivationFleet struct {
	moduleDevices
	snapshot httpapi.Device
	after    func()
}

func (f *interleavedActivationFleet) Get(context.Context, string, string) (httpapi.Device, error) {
	snapshot := f.snapshot
	f.after()
	return snapshot, nil
}
func (f *interleavedActivationFleet) List(context.Context, string, httpapi.DeviceQuery) (httpapi.DevicePage, error) {
	snapshot := f.snapshot
	f.after()
	return httpapi.DevicePage{Items: []httpapi.Device{snapshot}, Total: 1}, nil
}

func TestCompleteFleetReadsCannotBorrowNewActivationForOldSnapshot(t *testing.T) {
	for _, method := range []string{"Get", "List"} {
		t.Run(method, func(t *testing.T) {
			p, f := declarationProvider(t)
			next := f.doc.Instances[0]
			old := next
			module := *old.Spec.Module
			block := *module.Driver
			block.Dialect = json.RawMessage(`{"needs":"address","states":{"states":[{"state":"IDLE","display_name":"Idle","accepts":["core.command.start_print"]},{"state":"READY","display_name":"Ready","accepts":[]}],"transitions":[{"from":"READY","to":"IDLE","verb":"core.command.set_printer_ready"},{"from":"IDLE","to":"READY"}]}}`)
			module.Driver = &block
			old.Spec.Module = &module
			f.doc.Instances = []resource.Declaration{old}
			f.stamp = declarationStamp(old)
			entry := &device{id: "synthetic", driver: "native", declaration: declarationStamp(old)}
			oldDevice := entry.render("", nil, nil, 0, nil, httpapi.DeviceLink{}, nil, false)
			oldDevice.Connected = true
			oldDevice.CapabilityEpoch = 1
			oldDevice.Capabilities = []string{"core.command.start_print"}
			oldDevice.State = httpapi.DeviceState{printerStatePath: json.RawMessage(`"READY"`)}
			// In the old declaration READY takes no verb and is not the ready target.
			require.False(t, (moduleFleet{declarations: p}).device(oldDevice).Ready)
			underlying := &interleavedActivationFleet{snapshot: oldDevice}
			underlying.after = func() {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.doc = resource.Document{Version: "new", Instances: []resource.Declaration{next}}
				f.stamp = declarationStamp(next)
				newEntry := &device{id: "synthetic", driver: "native", declaration: f.stamp}
				newDevice := newEntry.render("", nil, nil, 0, nil, httpapi.DeviceLink{}, nil, false)
				newDevice.Connected = true
				newDevice.Capabilities = []string{"core.command.start_print"}
				newDevice.CapabilityEpoch = 2
				newDevice.State = httpapi.DeviceState{printerStatePath: json.RawMessage(`"IDLE"`)}
				underlying.snapshot = newDevice
			}
			fleet := moduleFleet{declarations: p, fleet: underlying}
			var out deviceapi.Device
			if method == "Get" {
				var err error
				out, err = fleet.Get(t.Context(), deviceapi.GetParams{Principal: "person:test", ID: "synthetic"})
				require.NoError(t, err)
			} else {
				page, err := fleet.List(t.Context(), deviceapi.ListParams{Principal: "person:test"})
				require.NoError(t, err)
				out = page.Items[0]
			}
			require.False(t, out.Ready, "new activation is IDLE, old READY was not ready: mixed authority is valid at neither point")
			require.Empty(t, out.Accepts)
			require.EqualValues(t, 1, out.CapabilityEpoch)
			latest, err := fleet.Get(t.Context(), deviceapi.GetParams{Principal: "person:test", ID: "synthetic"})
			require.NoError(t, err)
			require.False(t, latest.Ready)
			require.EqualValues(t, 2, latest.CapabilityEpoch)
			require.Empty(t, latest.Accepts)
		})
	}
}

type activationPeer struct {
	stamp string
	calls int
}

func (p *activationPeer) DriverDeclaration() string { return p.stamp }
func (p *activationPeer) DriverPeer() (driverwire.Peer, <-chan struct{}) {
	p.calls++
	return p, make(chan struct{})
}
func (p *activationPeer) Call(context.Context, wirerpc.Method, any) (json.RawMessage, error) {
	return nil, errors.New("synthetic peer reached")
}
func (p *activationPeer) Open() (*wirerpc.Stream, error) {
	return nil, errors.New("no synthetic stream")
}
func (p *activationPeer) Close() error { return nil }

func TestConnectBindsTheSelectedPeerToTheCheckedActivation(t *testing.T) {
	p, f := declarationProvider(t)
	old := f.doc.Instances[0]
	peer := &activationPeer{stamp: declarationStamp(old)}
	typ, err := registry.Declare(ref.KindDriver, "activationfixture", extension.Doc{Summary: "A synthetic driver peer.", Description: "It records whether a mismatched process is reached.", Version: "1.0.0", Contract: registry.Contract, Stability: extension.StabilityExperimental}, func(context.Context, host.Handle, registry.Spec) (*activationPeer, error) { return peer, nil })
	require.NoError(t, err)
	reg, err := registry.NewFrom(typ)
	require.NoError(t, err)
	h, err := resourcehost.New(resourcehost.Config{Registry: reg, Logger: discard()})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = h.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	declared := old
	declared.Spec = resource.Spec{Type: typ.Name(), Enabled: true, Runtime: install.RuntimeBuiltin}
	require.NoError(t, h.Reconcile(t.Context(), resource.Plan{Steps: []resource.Step{{Ref: old.Ref, Outcome: resource.OutcomeStart, Desired: declared}}}))
	require.Eventually(t, func() bool { state, ok := h.Status(old.Ref); return ok && state.Serving }, settle, time.Millisecond)
	next := old
	next.UID = ref.UID{1}
	f.doc = resource.Document{Version: "next", Instances: []resource.Declaration{next}}
	f.stamp = declarationStamp(next)
	require.True(t, p.current("native", f.stamp), "declaration check can precede a peer change")
	m := moduleDriver{declarations: p, stamp: f.stamp, instance: old.Ref, host: h, client: driverwire.NewClient()}
	_, err = m.Connect(t.Context(), connectorapi.Endpoint{}, nil)
	require.ErrorIs(t, err, errDriverModuleDown)
	require.Zero(t, peer.calls, "identity mismatch must reject before even taking the old peer")
}

func TestDelayedOldDepartureCannotReplaceNewActivationSnapshot(t *testing.T) {
	old := &device{id: "synthetic", driver: "native", declaration: "old"}
	next := &device{id: "synthetic", driver: "native", declaration: "new"}
	plane := &devices{entries: map[string]*device{"synthetic": next}, departed: map[string]*device{}}
	plane.retire(old)
	require.Same(t, next, plane.entries["synthetic"])
	require.Empty(t, plane.departed)
	rendered := next.render("", nil, nil, 0, nil, httpapi.DeviceLink{}, nil, false)
	// Private metadata must survive rendering but never enter either public wire.
	field := reflect.ValueOf(rendered).FieldByName("DriverActivation")
	require.True(t, field.IsValid())
	require.Equal(t, "new", field.String())
	raw, err := json.Marshal(rendered)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "DriverActivation")
	require.NotContains(t, string(raw), `"new"`)
	raw, err = json.Marshal(moduleDevice(rendered))
	require.NoError(t, err)
	require.NotContains(t, string(raw), `"new"`)
}
