package driverwire_test

import (
	"context"
	"testing"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

type probingDriver struct {
	*memDriver
	probe connectorapi.Set
}

type probingSession struct {
	connectorapi.Session
	probe connectorapi.Set
}

func (s probingSession) Probe() connectorapi.Set { return s.probe.Clone() }
func (d probingDriver) Connect(ctx context.Context, endpoint connectorapi.Endpoint, profile connectorapi.Set) (connectorapi.Session, error) {
	s, err := d.memDriver.Connect(ctx, endpoint, profile)
	if err != nil {
		return nil, err
	}
	return probingSession{Session: s, probe: d.probe}, nil
}

func TestOptionalProbeCrossesTheWireWithoutWidening(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		driver   connectorapi.Driver
		wantNil  bool
		wantInfo bool
	}{
		{name: "legacy session", driver: &memDriver{}, wantNil: true},
		{name: "nil probe", driver: probingDriver{memDriver: &memDriver{}}, wantNil: true},
		{name: "empty probe", driver: probingDriver{memDriver: &memDriver{}, probe: connectorapi.Set{}}},
		{name: "narrow probe", driver: probingDriver{memDriver: &memDriver{}, probe: connectorapi.Set{verbInfo: {Flag: true}}}, wantInfo: true},
		{name: "probe outside baseline", driver: probingDriver{memDriver: &memDriver{}, probe: connectorapi.Set{verbInfo: {Flag: true}, "core.command.raw_gcode": {Flag: true}}}, wantInfo: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote := overTheWire(t, tc.driver)
			s, err := remote.(connectorapi.Outbound).Connect(t.Context(), connectorapi.Endpoint{Address: "mem"}, remote.Baseline())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			reporter, ok := s.(connectorapi.ReportsProbe)
			if !ok {
				t.Fatal("wire session lost ReportsProbe")
			}
			got := reporter.Probe()
			if (got == nil) != tc.wantNil || got.Has(verbInfo) != tc.wantInfo || got.Has("core.command.raw_gcode") {
				t.Fatalf("unexpected probe: %#v", got)
			}
			if got != nil {
				got[verbUpload] = connectorapi.Value{Flag: true}
				if reporter.Probe().Has(verbUpload) {
					t.Fatal("caller changed the retained handshake probe")
				}
			}
		})
	}
}

func TestProbeCannotRestoreCapabilityRemovedByHostProfile(t *testing.T) {
	t.Parallel()
	remote := overTheWire(t, probingDriver{memDriver: &memDriver{}, probe: connectorapi.Set{verbInfo: {Flag: true}, verbUpload: {Flag: true}}})
	profile := connectorapi.Set{verbInfo: {Flag: true}}
	s, err := remote.(connectorapi.Outbound).Connect(t.Context(), connectorapi.Endpoint{Address: "mem"}, profile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	probe := s.(connectorapi.ReportsProbe).Probe()
	if !probe.Has(verbInfo) || probe.Has(verbUpload) {
		t.Fatalf("probe exceeded narrower host profile: %#v", probe)
	}
}
