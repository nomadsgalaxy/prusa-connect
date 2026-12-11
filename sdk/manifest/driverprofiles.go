package manifest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// These limits bound one inline registry before the host's semantic loader.
// The byte limit covers the JSON value, not its enclosing manifest. Rows are
// bounded separately because range and spelling validation compare rows.
const (
	MaxDriverProfileBytes = 64 * 1024
	MaxDriverProfileRows  = 64
	MaxDriverProfileDepth = 16
	DriverProfileSchema   = 1
)

// ValidateDriverProfiles checks the inline declaration's shape and resource
// bounds. The host also applies its existing strict profile registry loader;
// this SDK package does not import the application's internal profile types.
// Omission preserves the existing no-profile declaration; explicit null does not.
func ValidateDriverProfiles(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	if len(raw) > MaxDriverProfileBytes {
		return fmt.Errorf("%w: driver.profiles exceeds %d bytes", ErrInvalid, MaxDriverProfileBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	depth := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: driver.profiles: %w", ErrInvalid, err)
		}
		if delim, ok := token.(json.Delim); ok {
			switch delim {
			case '{', '[':
				depth++
				if depth > MaxDriverProfileDepth {
					return fmt.Errorf("%w: driver.profiles exceeds depth %d", ErrInvalid, MaxDriverProfileDepth)
				}
			case '}', ']':
				depth--
			}
		}
	}
	var shape struct {
		Schema   int               `json:"schema"`
		Profiles []json.RawMessage `json:"profiles"`
		Aliases  []json.RawMessage `json:"aliases"`
		Bounds   []json.RawMessage `json:"bounds"`
	}
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		return fmt.Errorf("%w: driver.profiles must be a mapping", ErrInvalid)
	}
	if err := json.Unmarshal(raw, &shape); err != nil {
		return fmt.Errorf("%w: driver.profiles: %w", ErrInvalid, err)
	}
	if shape.Schema != DriverProfileSchema {
		return fmt.Errorf("%w: driver.profiles schema must be %d", ErrInvalid, DriverProfileSchema)
	}
	for name, rows := range map[string][]json.RawMessage{"profiles": shape.Profiles, "aliases": shape.Aliases, "bounds": shape.Bounds} {
		if len(rows) > MaxDriverProfileRows {
			return fmt.Errorf("%w: driver.profiles.%s exceeds %d rows", ErrInvalid, name, MaxDriverProfileRows)
		}
	}
	return nil
}
