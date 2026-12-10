package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/authz"
)

const deviceGroups = "/api/v1/device-groups"

// TestAGroupIsCreatedFromTheBodyAndAnsweredBack is the create working: the
// graph is handed the name and the caller, and the answer is the group as it
// now stands, with an empty printer list rather than a missing one.
func TestAGroupIsCreatedFromTheBodyAndAnsweredBack(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{}
	handler := serverWithGrants(t, graph).Handler()

	rec := call(t, handler, http.MethodPost, deviceGroups, `{"name":"Showroom"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"id":"g-1","name":"Showroom","devices":[],"administer":true}`, rec.Body.String())
	require.Equal(t, []string{"Showroom"}, graph.groupNames)
	require.Equal(t, "user:operator", graph.callers[0].String())
}

// TestAGroupNameIsRefusedEmptyOrTooLong keeps a name nobody can read off a
// page out of the graph.
func TestAGroupNameIsRefusedEmptyOrTooLong(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{}
	handler := serverWithGrants(t, graph).Handler()

	for _, name := range []string{"", "   ", strings.Repeat("x", 65)} {
		body, err := json.Marshal(map[string]string{"name": name})
		require.NoError(t, err)

		rec := call(t, handler, http.MethodPost, deviceGroups, string(body))
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())

		rec = call(t, handler, http.MethodPut, deviceGroups+"/g-1", string(body))
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
	}

	require.Empty(t, graph.groupNames, "a refused name reached the graph")
}

// TestTheGroupListIsWhatTheGraphAnswers reads the list through. Which groups
// and which printers the caller sees is the graph's decision.
func TestTheGroupListIsWhatTheGraphAnswers(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{groups: []authz.DeviceGroup{
		{ID: "g-1", Name: "Annex", Administer: true},
		{ID: "g-2", Name: "Floor", Devices: []string{"p1", "p2"}},
	}}

	rec := call(t, serverWithGrants(t, graph).Handler(), http.MethodGet, deviceGroups, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"items":[
		{"id":"g-1","name":"Annex","devices":[],"administer":true},
		{"id":"g-2","name":"Floor","devices":["p1","p2"],"administer":false}
	]}`, rec.Body.String())
}

// TestAGroupIsRenamedAndDeletedByThePathItNames holds the two writes on one
// group to the id the path carries, with the name trimmed.
func TestAGroupIsRenamedAndDeletedByThePathItNames(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{}
	handler := serverWithGrants(t, graph).Handler()

	rec := call(t, handler, http.MethodPut, deviceGroups+"/g-1", `{"name":"  Lab  "}`)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	rec = call(t, handler, http.MethodDelete, deviceGroups+"/g-1", "")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	require.Equal(t, []string{"rename g-1 Lab", "delete g-1"}, graph.groupChanges)
}

// TestAGroupRefusalIsTheGraphs passes the graph's refusal through unchanged,
// so a caller who does not administer the group reads what the graph said.
func TestAGroupRefusalIsTheGraphs(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{refuse: grantRefusal(t)}
	handler := serverWithGrants(t, graph).Handler()

	for _, request := range []struct{ method, path, body string }{
		{http.MethodGet, deviceGroups, ""},
		{http.MethodPost, deviceGroups, `{"name":"Mine"}`},
		{http.MethodPut, deviceGroups + "/g-1", `{"name":"Mine"}`},
		{http.MethodDelete, deviceGroups + "/g-1", ""},
	} {
		requireProblem(t, call(t, handler, request.method, request.path, request.body), http.StatusForbidden)
	}
}

// TestEveryGroupRouteRefusesACallerWithNoIdentity is the refusal half of the
// identity seam on this surface.
func TestEveryGroupRouteRefusesACallerWithNoIdentity(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{}
	handler := serverWithGrantsAs(t, graph, "").Handler()

	for _, request := range []struct{ method, path, body string }{
		{http.MethodGet, deviceGroups, ""},
		{http.MethodPost, deviceGroups, `{"name":"Mine"}`},
		{http.MethodPut, deviceGroups + "/g-1", `{"name":"Mine"}`},
		{http.MethodDelete, deviceGroups + "/g-1", ""},
	} {
		requireProblem(t, call(t, handler, request.method, request.path, request.body), http.StatusUnauthorized)
	}

	require.Empty(t, graph.callers)
}
