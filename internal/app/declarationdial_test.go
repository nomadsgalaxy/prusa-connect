package app

import (
	"context"
	"errors"
	"github.com/prusa3d/prusa-connect/internal/app/resource"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

type unavailableDeclaredDriver struct{}

func (unavailableDeclaredDriver) Baseline() connectorapi.Set { return connectorapi.Set{} }
func (unavailableDeclaredDriver) Connect(context.Context, connectorapi.Endpoint, connectorapi.Set) (connectorapi.Session, error) {
	return nil, errors.New("synthetic unavailable transport")
}
func TestModuleBindingRefreshesOnEveryReconnectAttempt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	loops := newDials(discard(), nil, fastLadder())
	calls := 0
	initial := dialledConnector{driver: unavailableDeclaredDriver{}}
	loops.modules = func(name string) (dialledConnector, bool) {
		require.Equal(t, "native", name)
		calls++
		if calls == 3 {
			cancel()
		}
		return initial, true
	}
	loops.dial(ctx, resource.Endpoint{Name: "synthetic", Connector: "native", Address: "no-network"}, initial)
	require.Equal(t, 3, calls)
}
