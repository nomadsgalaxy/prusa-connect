package diskstore

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The predicate is strict: only a name the store itself would create is
// hidden, so a user's file that merely contains ".part-" stays visible.
func TestTempNameShape(t *testing.T) {
	t.Parallel()

	root, err := openStore(t.TempDir())
	require.NoError(t, err)

	opened, err := root.open()
	require.NoError(t, err)

	t.Cleanup(func() { _ = opened.Close() })

	created, f, err := createTemp(opened, ".", "big.gcode")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	suffix := strings.Repeat("A", tempSuffixLength)

	cases := []struct {
		name string
		base string
		want bool
	}{
		{"a name createTemp made", created, true},
		{"exactly the suffix length", ".x.gcode.part-" + suffix, true},
		{"one character too many", ".x.gcode.part-" + suffix + "B", false},
		{"two characters too many", ".x.gcode.part-" + suffix + "BC", false},
		{"one character too few", ".x.gcode.part-" + suffix[:tempSuffixLength-1], false},
		{"a user's file with a long upper-case word", ".photo.part-SUMMERHOLIDAYSINTHEMOUNTAINS", false},
		{"lower-case suffix", ".x.gcode.part-" + strings.ToLower(suffix), false},
		{"no leading dot", "x.gcode.part-" + suffix, false},
		{"empty name before the marker", "..part-" + suffix, false},
		{"marker inside a user's name", ".notes.part-1.gcode", false},
		{"short suffix", ".x.part-abc", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, isTemp(tc.base))
		})
	}
}

func TestOwnTemp(t *testing.T) {
	t.Parallel()

	rest := strings.Repeat("A", tempSuffixLength-ownerLength)
	foreign := strings.Repeat("A", ownerLength)

	if owner == foreign {
		foreign = strings.Repeat("B", ownerLength)
	}

	cases := []struct {
		name string
		base string
		want bool
	}{
		{"carries this process's tag", ".x.gcode" + tempMarker + owner + rest, true},
		{"carries another tag", ".x.gcode" + tempMarker + foreign + rest, false},
		{"tag only in the file name", "." + owner + tempMarker + foreign + rest, false},
		{"tag but not the temporary shape", ".x.gcode" + tempMarker + owner, false},
		{"not a temporary name", "x.gcode", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, ownTemp(tc.base))
		})
	}
}
