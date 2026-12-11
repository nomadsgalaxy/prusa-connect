package manifest_test

import (
	"errors"
	"github.com/prusa3d/prusa-connect/sdk/manifest"
	"strings"
	"testing"
)

func TestInlineProfileResourceBounds(t *testing.T) {
	for name, registry := range map[string]string{
		"null":              `null`,
		"path":              `"profiles.json"`,
		"future schema":     `{"schema":2,"profiles":[]}`,
		"too many profiles": `{"schema":1,"profiles":[` + strings.TrimSuffix(strings.Repeat(`{},`, manifest.MaxDriverProfileRows+1), ",") + `]}`,
		"too many aliases":  `{"schema":1,"aliases":[` + strings.TrimSuffix(strings.Repeat(`{},`, manifest.MaxDriverProfileRows+1), ",") + `]}`,
		"too many bounds":   `{"schema":1,"bounds":[` + strings.TrimSuffix(strings.Repeat(`{},`, manifest.MaxDriverProfileRows+1), ",") + `]}`,
		"too many bytes":    `{"schema":1,"generated_by":"` + strings.Repeat("x", manifest.MaxDriverProfileBytes) + `"}`,
		"too deep":          `{"schema":1,"profiles":` + strings.Repeat("[", manifest.MaxDriverProfileDepth) + `0` + strings.Repeat("]", manifest.MaxDriverProfileDepth) + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			block := strings.TrimSuffix(goodDriver, "}") + `,"profiles":` + registry + `}`
			_, err := manifest.Parse("module.yaml", []byte(withDriver(block)), decode)
			if !errors.Is(err, manifest.ErrInvalid) {
				t.Fatalf("got %v", err)
			}
		})
	}
	// The documented inclusive row and byte bounds are accepted by this structural check.
	rows := `{"schema":1,"profiles":[` + strings.TrimSuffix(strings.Repeat(`{},`, manifest.MaxDriverProfileRows), ",") + `]}`
	if err := manifest.ValidateDriverProfiles([]byte(rows)); err != nil {
		t.Fatal(err)
	}
	raw := `{"schema":1,"generated_by":""}`
	raw = strings.Replace(raw, `""`, `"`+strings.Repeat("x", manifest.MaxDriverProfileBytes-len(raw))+`"`, 1)
	if len(raw) != manifest.MaxDriverProfileBytes {
		t.Fatal(len(raw))
	}
	if err := manifest.ValidateDriverProfiles([]byte(raw)); err != nil {
		t.Fatal(err)
	}
}
