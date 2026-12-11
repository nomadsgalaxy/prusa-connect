package manifest_test

import (
	"encoding/json"
	"github.com/prusa3d/prusa-connect/sdk/manifest"
	"strings"
	"testing"
)

func TestInlineProfilesAreAnOptionalDriverDeclaration(t *testing.T) {
	registry := `{"schema":1,"profiles":[]}`
	block := strings.TrimSuffix(goodDriver, "}") + `,"profiles":` + registry + `}`
	held, err := manifest.Parse("module.yaml", []byte(withDriver(block)), decode)
	if err != nil {
		t.Fatalf("valid inline declaration rejected: %v", err)
	}
	raw, err := jsonDriver(held.Driver)
	if err != nil {
		t.Fatal(err)
	}
	var tree map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &tree); err != nil {
		t.Fatal(err)
	}
	var declared map[string]any
	if err := json.Unmarshal(tree["profiles"], &declared); err != nil {
		t.Fatal(err)
	}
	if declared["schema"] != float64(1) || len(declared["profiles"].([]any)) != 0 {
		t.Fatalf("profile declaration lost: %s", raw)
	}
}

func jsonDriver(value any) (string, error) { raw, err := json.Marshal(value); return string(raw), err }
