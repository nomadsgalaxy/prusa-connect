package httpapi

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/authz"
)

const signInRules = "/api/v1/sign-in-rules"

// TestASignInRuleIsWrittenReadAndReviewed carries each operation through to
// the graph with the caller and the path's ids.
func TestASignInRuleIsWrittenReadAndReviewed(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{
		signInRules:   []authz.SignInRule{{ID: "r-1", IDPGroup: "farm", DeviceGroup: "g-1", Role: authz.RelOperator}},
		signInReviews: []authz.SignInReview{{Principal: "nora", RuleID: "r-1", State: authz.ReviewPending}},
	}
	handler := serverWithGrants(t, graph).Handler()

	rec := call(t, handler, http.MethodGet, signInRules, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"groups_claim":"","groups_from_ldap":false,
		"items":[{"id":"r-1","idp_group":"farm","device_group":"g-1","role":"operator","auto":false}],
		"reviews":[{"principal":"nora","rule_id":"r-1","state":"pending"}]}`, rec.Body.String())

	rec = call(
		t,
		handler,
		http.MethodPost,
		signInRules,
		`{"idp_group":"farm","device_group":"g-1","role":"viewer","auto":true}`,
	)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.JSONEq(
		t,
		`{"id":"r-1","idp_group":"farm","device_group":"g-1","role":"viewer","auto":true}`,
		rec.Body.String(),
	)

	rec = call(t, handler, http.MethodPost, signInRules, `{"idp_group":"farm","role":"owner"}`)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())

	rec = call(t, handler, http.MethodPatch, signInRules+"/r-1", `{"auto":true}`)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	rec = call(t, handler, http.MethodPut, signInRules+"/r-1/reviews/nora", `{"approve":true}`)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	rec = call(t, handler, http.MethodDelete, signInRules+"/r-1", "")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	require.Equal(t, []string{
		"rule farm g-1 viewer true", "rule auto r-1 true", "review r-1 nora true", "rule delete r-1",
	}, graph.groupChanges)
	require.Equal(t, "user:operator", graph.callers[0].String())
}

// TestOnlyTheOrgAdminSeesTheSignInRules passes the graph's refusal through.
func TestOnlyTheOrgAdminSeesTheSignInRules(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{refuse: grantRefusal(t)}

	rec := call(t, serverWithGrants(t, graph).Handler(), http.MethodGet, signInRules, "")
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}
