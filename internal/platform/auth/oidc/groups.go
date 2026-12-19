package oidc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// errGroupsShape reports a groups claim that is neither a string nor a list of
// strings, which means the claim name points at something else.
var errGroupsShape = errors.New("the groups claim is not a list of names")

// groupsOf reads a person's groups from a token or userinfo payload. The claim
// is looked up by its whole name first, so a namespaced claim such as
// https://example.com/groups works, and then as a dotted path, so a nested one
// such as realm_access.roles works. It answers whether the claim was there.
func groupsOf(payload []byte, claim string) ([]string, bool, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(payload, &top); err != nil {
		return nil, false, err
	}

	value, ok := top[claim]
	if !ok {
		value, ok = nested(top, claim)
	}

	if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return nil, false, nil
	}

	var one string
	if json.Unmarshal(value, &one) == nil {
		return names([]string{one}), true, nil
	}

	var list []string
	if err := json.Unmarshal(value, &list); err != nil {
		return nil, false, fmt.Errorf("%w: %s", errGroupsShape, claim)
	}

	return names(list), true, nil
}

// nested follows a dotted path through objects.
func nested(top map[string]json.RawMessage, path string) (json.RawMessage, bool) {
	keys := strings.Split(path, ".")
	current := top

	for i, key := range keys {
		value, ok := current[key]
		if !ok {
			return nil, false
		}

		if i == len(keys)-1 {
			return value, true
		}

		current = nil
		if json.Unmarshal(value, &current) != nil {
			return nil, false
		}
	}

	return nil, false
}

// names drops blanks and the spaces around each name.
func names(in []string) []string {
	out := make([]string, 0, len(in))

	for _, name := range in {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}

	return out
}

// GroupsEnabled says whether this client reads a groups claim at all.
func (c *Client) GroupsEnabled() bool { return c.config.GroupsClaim != "" }

// Groups is the person's groups at the issuer. The ID token is read first. An
// issuer that puts the claim only in userinfo, as Authelia does, is asked there
// with the access token. A person the issuer names in no group answers none.
func (c *Client) Groups(ctx context.Context, claims Claims, accessToken string) ([]string, error) {
	if claims.GroupsSent || c.meta.UserinfoEndpoint == "" || accessToken == "" {
		return claims.Groups, nil
	}

	body, err := c.userInfoBody(ctx, claims.Subject, accessToken)
	if err != nil {
		return nil, err
	}

	groups, _, err := groupsOf(body, c.config.GroupsClaim)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUserInfo, err)
	}

	return groups, nil
}
