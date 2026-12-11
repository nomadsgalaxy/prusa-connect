package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/prusa3d/prusa-connect/internal/app/config/install"
	"github.com/prusa3d/prusa-connect/internal/app/resource"
	"github.com/prusa3d/prusa-connect/internal/kernel/devicestate"
	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/deviceapi"
	"github.com/stretchr/testify/require"
)

func inlineDeclaration(t *testing.T) resource.Declaration {
	t.Helper()
	instance, err := ref.New(ref.KindDriver, "native")
	require.NoError(t, err)
	return resource.Declaration{Ref: instance, Generation: 1, Spec: resource.Spec{Type: "com.github.aux.example.driver/native", Enabled: true, Runtime: install.RuntimeService,
		Module: &install.ModuleEntry{Driver: &install.DriverBlock{
			Dialect:  json.RawMessage(`{"needs":"address","states":{"states":[{"state":"IDLE","display_name":"Idle","accepts":["core.command.set_printer_ready"]},{"state":"READY","display_name":"Ready","accepts":["core.command.start_print"]}],"transitions":[{"from":"IDLE","to":"READY","verb":"core.command.set_printer_ready"},{"from":"READY","to":"IDLE"}]}}`),
			Baseline: json.RawMessage(`{"core.command.send_state_info":{"flag":true}}`), Profiles: json.RawMessage(inlineProfileFixture)}}}}
}

type declarationFixture struct {
	mu          sync.Mutex
	doc         resource.Document
	status      httpapi.ResourceStatus
	stamp       string
	activations map[ref.Ref]string
}

func declarationProvider(t *testing.T) (*driverDeclarations, *declarationFixture) {
	d := inlineDeclaration(t)
	f := &declarationFixture{doc: resource.Document{Version: "one", Instances: []resource.Declaration{d}}, status: httpapi.ResourceStatus{Serving: true, ObservedGeneration: 1}, stamp: declarationStamp(d)}
	p := &driverDeclarations{
		document: func() resource.Document { f.mu.Lock(); defer f.mu.Unlock(); return f.doc },
		status:   func(ref.Ref) (httpapi.ResourceStatus, bool) { f.mu.Lock(); defer f.mu.Unlock(); return f.status, true },
		activation: func(instance ref.Ref) (string, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.activations != nil {
				stamp, ok := f.activations[instance]
				return stamp, ok
			}
			return f.stamp, true
		},
	}
	return p, f
}

func TestInstalledInlineDeclarationEnrichesExistingFleetReader(t *testing.T) {
	p, f := declarationProvider(t)
	fleet := moduleFleet{declarations: p}
	device := httpapi.Device{DriverActivation: f.stamp, ID: "synthetic", Driver: "native", Connected: true, Capabilities: []string{"core.command.start_print"}, State: httpapi.DeviceState{printerStatePath: json.RawMessage(`"READY"`)}}
	got := fleet.device(device)
	require.True(t, got.Ready)
	require.Equal(t, []string{"core.command.start_print"}, got.Accepts)
	require.Len(t, p.Declarations(), 1)
	device.Connected = false
	got = fleet.device(device)
	require.False(t, got.Ready)
	require.Empty(t, got.Accepts)
	device.Connected = true
	// A declaration update cannot lend its authority to an old activation.
	f.mu.Lock()
	old := f.doc.Instances[0]
	next := old
	next.Generation = 2
	f.doc = resource.Document{Version: "two", Instances: []resource.Declaration{next}}
	f.status.ObservedGeneration = 2
	f.mu.Unlock()
	require.False(t, fleet.device(device).Ready)
	require.False(t, p.current("native", declarationStamp(old)))
	f.mu.Lock()
	f.stamp = declarationStamp(next)
	device.DriverActivation = f.stamp
	f.mu.Unlock()
	require.True(t, fleet.device(device).Ready)
	// The same Fleet reader sees disable and remove; no rebinding is needed.
	next.Spec.Enabled = false
	f.mu.Lock()
	f.doc = resource.Document{Version: "three", Instances: []resource.Declaration{next}}
	f.mu.Unlock()
	require.False(t, fleet.device(device).Ready)
	require.Empty(t, p.Declarations())
	f.mu.Lock()
	f.doc = resource.Document{Version: "four"}
	f.mu.Unlock()
	require.False(t, fleet.device(device).Ready)
}

func TestDeclarationWaitsForServingGenerationAndRejectsMalformedProfile(t *testing.T) {
	p, f := declarationProvider(t)
	f.mu.Lock()
	f.status.Serving = false
	f.mu.Unlock()
	_, ok := p.binding("native")
	require.True(t, ok, "initial endpoint can wait for its process")
	require.Empty(t, p.Declarations())
	require.False(t, p.current("native", f.stamp))
	f.mu.Lock()
	f.status.Serving = true
	f.status.ObservedGeneration = 0
	f.mu.Unlock()
	require.Empty(t, p.Declarations())
	f.mu.Lock()
	f.status.ObservedGeneration = 1
	f.mu.Unlock()
	require.Len(t, p.Declarations(), 1)
	f.mu.Lock()
	d := f.doc.Instances[0]
	module := *d.Spec.Module
	block := *module.Driver
	block.Profiles = json.RawMessage(`{"schema":999}`)
	module.Driver = &block
	d.Spec.Module = &module
	f.doc = resource.Document{Version: "refused", Instances: []resource.Declaration{d}}
	f.mu.Unlock()
	require.Empty(t, p.Declarations())
	_, ok = p.binding("native")
	require.False(t, ok)
}

func TestDeclarationSnapshotsAreClonedAndConcurrent(t *testing.T) {
	p, f := declarationProvider(t)
	rows := p.Declarations()
	rows[0].States.States[0].Name = "MUTATED"
	require.Equal(t, connectorapi.StateName("IDLE"), p.Declarations()[0].States.States[0].Name)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				p.Declarations()
				p.binding("native")
				p.current("native", "stale")
			}
		})
	}
	for i := range 100 {
		f.mu.Lock()
		f.status.Serving = i%2 == 0
		f.mu.Unlock()
	}
	wg.Wait()
}

type declarationCommandSession struct {
	connectorapi.Session
	calls int
}

func (s *declarationCommandSession) Do(context.Context, connectorapi.Command) (connectorapi.Result, error) {
	s.calls++
	return connectorapi.Result{OK: true}, nil
}
func TestOldDeclarationRefusesCommandsWithoutClosingInflightSession(t *testing.T) {
	p, f := declarationProvider(t)
	fake := &declarationCommandSession{}
	session := &declaredSession{Session: fake, declarations: p, name: "native", stamp: f.stamp}
	_, err := session.Do(t.Context(), connectorapi.Command{Verb: "core.command.start_print"})
	require.NoError(t, err)
	require.Equal(t, 1, fake.calls)
	f.mu.Lock()
	f.status.ObservedGeneration = 2
	f.mu.Unlock()
	_, err = session.Do(t.Context(), connectorapi.Command{Verb: "core.command.start_print"})
	require.ErrorIs(t, err, errDriverModuleDown)
	require.Equal(t, 1, fake.calls)
	_, err = session.Do(t.Context(), connectorapi.Command{Verb: "core.command.stop_print"})
	require.NoError(t, err)
	require.Equal(t, 2, fake.calls)
	require.Same(t, fake, session.Unwrap(), "reads and reconciliation retain the old transport")
}

func TestDeclarationNamespaceCollisionFailsClosed(t *testing.T) {
	p, f := declarationProvider(t)
	original := f.doc.Instances[0]
	other := original
	var err error
	other.Ref, err = ref.New(ref.KindDriver, "second")
	require.NoError(t, err)
	// Identical declarations of one installed type share a vocabulary row.
	f.mu.Lock()
	f.doc = resource.Document{Version: "same-type", Instances: []resource.Declaration{original, other}}
	f.activations = map[ref.Ref]string{original.Ref: declarationStamp(original), other.Ref: declarationStamp(other)}
	f.mu.Unlock()
	rows := p.Declarations()
	require.Len(t, rows, 1)
	require.Len(t, rows[0].Instances, 2)
	module := *other.Spec.Module
	block := *module.Driver
	block.Dialect = json.RawMessage(strings.Replace(string(block.Dialect), `"display_name":"Ready"`, `"display_name":"Different"`, 1))
	module.Driver = &block
	other.Spec.Module = &module
	f.mu.Lock()
	f.doc = resource.Document{Version: "collision", Instances: []resource.Declaration{original, other}}
	f.activations[other.Ref] = declarationStamp(other)
	f.mu.Unlock()
	require.Empty(t, p.Declarations())
	require.False(t, p.current("native", declarationStamp(original)))
	// A dynamic instance cannot claim a static connector's identity.
	p2, _ := declarationProvider(t)
	var dialect connectorapi.Dialect
	require.NoError(t, json.Unmarshal(original.Spec.Module.Driver.Dialect, &dialect))
	p2.base, err = devicestate.Place(devicestate.Declaration{Namespace: "prusa3d.xbuddy", Kind: ref.KindPrinter, Connector: "prusa3d.xbuddy/buddy", Instances: []string{"native"}, States: dialect.States})
	require.NoError(t, err)
	require.Empty(t, p2.Declarations())
	require.False(t, p2.current("native", declarationStamp(original)))
}

func TestNoStateDeclarationStillConnectsButCannotBeReady(t *testing.T) {
	p, f := declarationProvider(t)
	f.mu.Lock()
	d := f.doc.Instances[0]
	module := *d.Spec.Module
	block := *module.Driver
	block.Dialect = json.RawMessage(`{"needs":"address"}`)
	module.Driver = &block
	d.Spec.Module = &module
	f.doc = resource.Document{Version: "no-states", Instances: []resource.Declaration{d}}
	f.stamp = declarationStamp(d)
	f.mu.Unlock()
	_, ok := p.binding("native")
	require.True(t, ok)
	require.True(t, p.current("native", declarationStamp(d)))
	require.Empty(t, p.Declarations())
	state, ok := p.stateFor(httpapi.Device{ID: "synthetic", Driver: "native"})
	require.False(t, ok)
	require.Empty(t, state.States)
}

func TestEffectiveHoldInvalidatesWithoutNewDocumentVersion(t *testing.T) {
	p, f := declarationProvider(t)
	require.Len(t, p.Declarations(), 1)
	f.mu.Lock()
	d := f.doc.Instances[0]
	d.Spec.Enabled = false
	f.doc.Instances = []resource.Declaration{d}
	f.mu.Unlock()
	require.Empty(t, p.Declarations())
	_, ok := p.binding("native")
	require.False(t, ok)
}

type declarationReadFleet struct {
	moduleDevices
	device httpapi.Device
}

func (f declarationReadFleet) Get(context.Context, string, string) (httpapi.Device, error) {
	return f.device, nil
}
func TestSDKTransferPreflightDeniesStaleActivation(t *testing.T) {
	p, f := declarationProvider(t)
	reader := moduleFleet{declarations: p, fleet: declarationReadFleet{device: httpapi.Device{DriverActivation: f.stamp, ID: "synthetic", Driver: "native"}}}
	require.NoError(t, reader.checkDeclaration(t.Context(), "synthetic-principal", "synthetic"))
	f.mu.Lock()
	f.status.ObservedGeneration = 2
	f.mu.Unlock()
	require.ErrorIs(t, reader.checkDeclaration(t.Context(), "synthetic-principal", "synthetic"), deviceapi.ErrDenied)
}

func TestMissingLifecycleProviderFailsClosed(t *testing.T) {
	p := &driverDeclarations{}
	require.Empty(t, p.Declarations())
	require.False(t, p.current("native", "stale"))
}

func TestDeclarationBindingKeepsCapabilityEpochAcrossReconnectAndUpgrade(t *testing.T) {
	p, f := declarationProvider(t)
	identity := connectorapi.Identity{Model: "Snapmaker U1", UnitUID: "synthetic", Firmware: connectorapi.NewFirmwareLabel("1.5.2")}
	first, ok := p.binding("native")
	require.True(t, ok)
	a := first.resolver.Arrive(t.Context(), first.baseline, identity, nil)
	second, ok := p.binding("native")
	require.True(t, ok)
	b := second.resolver.Arrive(t.Context(), second.baseline, identity, nil)
	require.Greater(t, b.Epoch, a.Epoch)
	f.mu.Lock()
	d := f.doc.Instances[0]
	d.Generation++
	f.doc = resource.Document{Version: "upgrade", Instances: []resource.Declaration{d}}
	f.status.ObservedGeneration = d.Generation
	f.mu.Unlock()
	third, ok := p.binding("native")
	require.True(t, ok)
	c := third.resolver.Arrive(t.Context(), third.baseline, identity, nil)
	require.Greater(t, c.Epoch, b.Epoch)
}
