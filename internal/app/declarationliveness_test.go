package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/prusa3d/prusa-connect/internal/app/resource"
	"github.com/prusa3d/prusa-connect/internal/kernel/devicestate"
	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/deviceapi"
	"github.com/stretchr/testify/require"
)

func TestActivationLookupDoesNotOwnDeclarationCacheLock(t *testing.T) {
	p, f := declarationProvider(t)
	gate := make(chan struct{})
	entered := make(chan struct{})
	done := make(chan struct{})
	p.activation = func(ref.Ref) (string, bool) { close(entered); <-gate; return f.stamp, true }
	go func() { defer close(done); _ = p.Declarations() }()
	<-entered
	locked := make(chan struct{})
	go func() { p.mu.Lock(); p.mu.Unlock(); close(locked) }()
	select {
	case <-locked:
	case <-time.After(500 * time.Millisecond):
		close(gate)
		<-done
		<-locked
		t.Fatal("external activation lookup owns global declaration cache lock")
	}
	close(gate)
	<-done
}

func TestPrivateStampDenialsAtSDKBoundary(t *testing.T) {
	p, f := declarationProvider(t)
	d := httpapi.Device{ID: "synthetic", Driver: "native", Connected: true, Capabilities: []string{"core.command.start_print"}, State: httpapi.DeviceState{printerStatePath: json.RawMessage(`"READY"`)}}
	reader := moduleFleet{declarations: p, fleet: declarationReadFleet{device: d}}
	require.ErrorIs(t, reader.checkDeclaration(t.Context(), "synthetic-principal", d.ID), deviceapi.ErrDenied)
	require.False(t, reader.device(d).Ready)
	// A disconnected module must not borrow a similarly named static connector.
	var dialect connectorapi.Dialect
	require.NoError(t, json.Unmarshal(f.doc.Instances[0].Spec.Module.Driver.Dialect, &dialect))
	var err error
	p.base, err = devicestate.Place(devicestate.Declaration{Namespace: "prusa3d.xbuddy", Kind: ref.KindPrinter, Connector: "prusa3d.xbuddy/buddy", Instances: []string{"native"}, States: dialect.States})
	require.NoError(t, err)
	f.status.Serving = false
	d.DriverActivation = f.stamp
	require.False(t, (moduleFleet{declarations: p}).device(d).Ready)
	_, ok := p.stateFor(d)
	require.False(t, ok, "private module stamp cannot fall through to static state")
}

func TestSeparateDriverActivationCannotFollowDesiredDocument(t *testing.T) {
	p, f := declarationProvider(t)
	original := f.doc.Instances[0]
	second := original
	var err error
	second.Ref, err = ref.New(ref.KindDriver, "second")
	require.NoError(t, err)
	f.doc.Instances = append(f.doc.Instances, second)
	f.activations = map[ref.Ref]string{original.Ref: f.stamp, second.Ref: declarationStamp(second)}
	require.True(t, p.current("native", f.stamp))
	require.True(t, p.current("second", declarationStamp(second)))
	next := second
	next.UID = ref.UID{9}
	f.doc.Instances = []resource.Declaration{original, next}
	// The desired document changed; the independently observed child did not.
	require.False(t, p.current("second", declarationStamp(next)))
	require.True(t, p.current("native", f.stamp), "other driver retains its exact authority")
	f.activations[second.Ref] = declarationStamp(next)
	require.True(t, p.current("second", declarationStamp(next)))
}
