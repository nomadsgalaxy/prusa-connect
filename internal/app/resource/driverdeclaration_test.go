package resource

import (
	"encoding/json"
	"github.com/prusa3d/prusa-connect/internal/app/config/install"
	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestInlineProfileEditMovesGenerationAndPlannedRestart(t *testing.T) {
	instance, err := ref.New(ref.KindDriver, "native")
	require.NoError(t, err)
	var beforeBlock, afterBlock install.DriverBlock
	require.NoError(t, json.Unmarshal([]byte(`{"dialect":{"needs":"address"},"baseline":{},"profiles":{"schema":1,"profiles":[]}}`), &beforeBlock))
	require.NoError(t, json.Unmarshal([]byte(`{"dialect":{"needs":"address"},"baseline":{},"profiles":{"schema":1,"profiles":[],"generated_by":"changed"}}`), &afterBlock))
	before := Spec{Type: "com.github.aux.example.driver/native", Enabled: true, Runtime: install.RuntimeService, Module: &install.ModuleEntry{Driver: &beforeBlock}}
	after := before
	module := *before.Module
	module.Driver = &afterBlock
	after.Module = &module
	require.False(t, before.Equal(after))
	require.NotEqual(t, before.Digest(), after.Digest())
	plan := Diff(Document{Instances: []Declaration{{Ref: instance, Spec: before}}}, Document{Instances: []Declaration{{Ref: instance, Spec: after}}})
	require.Len(t, plan.Steps, 1)
	require.Equal(t, OutcomeRestart, plan.Steps[0].Outcome)
}
