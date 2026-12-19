package oidc

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestGroupsOfReadsEveryShapeAnIssuerSends holds the claim shapes the issuers
// send: a list, one string, a namespaced name, a nested path, and none at all.
func TestGroupsOfReadsEveryShapeAnIssuerSends(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, payload, claim string
		groups               []string
		sent                 bool
	}{
		{"a list", `{"groups":["a"," b ",""]}`, "groups", []string{"a", "b"}, true},
		{"one string", `{"groups":"a"}`, "groups", []string{"a"}, true},
		{
			"a namespaced name",
			`{"https://example.com/groups":["a"]}`,
			"https://example.com/groups",
			[]string{"a"},
			true,
		},
		{"a nested path", `{"realm_access":{"roles":["a"]}}`, "realm_access.roles", []string{"a"}, true},
		{"no claim", `{"sub":"x"}`, "groups", nil, false},
		{"a null claim", `{"groups":null}`, "groups", nil, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			groups, sent, err := groupsOf([]byte(c.payload), c.claim)
			require.NoError(t, err)
			require.Equal(t, c.sent, sent)
			require.Equal(t, c.groups, groups)
		})
	}

	_, _, err := groupsOf([]byte(`{"groups":{"a":1}}`), "groups")
	require.ErrorIs(t, err, errGroupsShape, "a claim of another shape must be refused")
}
