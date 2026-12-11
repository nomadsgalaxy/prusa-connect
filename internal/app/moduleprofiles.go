package app

import (
	"encoding/json"
	"fmt"

	"github.com/prusa3d/prusa-connect/internal/printer/profile"
	"github.com/prusa3d/prusa-connect/sdk/manifest"
)

// moduleProfiles is the one loader for an installed driver's inline registry.
// Install and runtime binding use the same bounds and semantic
// validation; persisted JSON is not trusted merely because it decodes.
func moduleProfiles(raw json.RawMessage) (profile.Registry, error) {
	if len(raw) == 0 {
		return profile.Registry{}, nil
	}
	if err := manifest.ValidateDriverProfiles(raw); err != nil {
		return profile.Registry{}, fmt.Errorf("%w: %w", errBadDriverBlock, err)
	}
	held, err := profile.Load(raw)
	if err != nil {
		return profile.Registry{}, fmt.Errorf("%w: driver.profiles: %w", errBadDriverBlock, err)
	}
	return held, nil
}
