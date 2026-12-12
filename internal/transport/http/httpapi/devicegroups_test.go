package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/authz"
	"github.com/prusa3d/prusa-connect/sdk/fault"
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
	require.JSONEq(
		t,
		`{"id":"g-1","name":"Showroom","devices":[],"administer":true,"default":false,"manage":true,"new_person_role":"none","new_person_group":""}`,
		rec.Body.String(),
	)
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
		{ID: "g-1", Name: "Annex", Administer: true, Manage: true},
		{ID: "g-2", Name: "Floor", Devices: []string{"p1", "p2"}},
	}}

	rec := call(t, serverWithGrants(t, graph).Handler(), http.MethodGet, deviceGroups, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"items":[
		{"id":"g-1","name":"Annex","devices":[],"administer":true,"default":false,"manage":true,"new_person_role":"none","new_person_group":""},
		{"id":"g-2","name":"Floor","devices":["p1","p2"],"administer":false,"default":false,"manage":false,"new_person_role":"none","new_person_group":""}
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

// TestTheDefaultGroupIsChosenAndClearedByThePathItNames holds the two writes on
// the default to the group the path carries, with adopting off unless the body
// asks for it.
func TestTheDefaultGroupIsChosenAndClearedByThePathItNames(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{}
	handler := serverWithGrants(t, graph).Handler()

	rec := call(t, handler, http.MethodPut, deviceGroups+"/g-1/default", "")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	rec = call(t, handler, http.MethodPut, deviceGroups+"/g-2/default", `{"adopt_ungrouped":true}`)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	rec = call(t, handler, http.MethodDelete, deviceGroups+"/g-2/default", "")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	require.Equal(t, []string{"default g-1 false", "default g-2 true", "clear g-2"}, graph.groupChanges)
}

// TestTheNewPersonRoleIsSetWithTheDefault holds the role new people get to the
// body: left out it is not touched, none clears it, and a role outside the
// group roles is refused before the store is asked.
func TestTheNewPersonRoleIsSetWithTheDefault(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{}
	handler := serverWithGrants(t, graph).Handler()

	rec := call(t, handler, http.MethodPut, deviceGroups+"/g-1/default", `{"new_person_role":"operator"}`)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	rec = call(t, handler, http.MethodPut, deviceGroups+"/g-1/default", `{"new_person_role":"none"}`)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	requireProblem(t, call(t, handler, http.MethodPut, deviceGroups+"/g-1/default", `{"new_person_role":"admin"}`),
		http.StatusUnprocessableEntity)

	// The group is set only when the body names it; an empty name clears it.
	rec = call(t, handler, http.MethodPut, deviceGroups+"/g-1/default", `{"new_person_group":"members"}`)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	rec = call(t, handler, http.MethodPut, deviceGroups+"/g-1/default", `{"new_person_group":""}`)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	require.Equal(t, []string{
		"default g-1 false", "new person g-1 operator", "default g-1 false", "new person g-1 ",
		"default g-1 false", "new person group g-1 members", "default g-1 false", "new person group g-1 ",
	}, graph.groupChanges)
}

// TestTheDefaultGroupIsMarkedInTheList is the read: a page shows which group
// new printers join.
func TestTheDefaultGroupIsMarkedInTheList(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{groups: []authz.DeviceGroup{{ID: "g-1", Name: "Pool", Default: true}}}

	rec := call(t, serverWithGrants(t, graph).Handler(), http.MethodGet, deviceGroups, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(
		t,
		`{"items":[{"id":"g-1","name":"Pool","devices":[],"administer":false,"default":true,"manage":false,"new_person_role":"none","new_person_group":""}]}`,
		rec.Body.String(),
	)
}

// TestDeletingTheDefaultGroupIsAConflict maps the graph's refusal to the 409
// the operation publishes, so a client knows to choose another default first.
func TestDeletingTheDefaultGroupIsAConflict(t *testing.T) {
	t.Parallel()

	graph := &fakeGrantStore{
		refuse: fault.New(authz.CodeDefaultGroupInUse(), "the default printer group cannot be deleted"),
	}

	requireProblem(t, call(t, serverWithGrants(t, graph).Handler(), http.MethodDelete, deviceGroups+"/g-1", ""),
		http.StatusConflict)

	document := map[string]any{}
	require.NoError(t, json.Unmarshal(renderedDocument(t, newTestServer(t)), &document))

	paths, ok := document["paths"].(map[string]any)
	require.True(t, ok)
	operation, ok := paths["/api/v1/device-groups/{group_id}"].(map[string]any)["delete"].(map[string]any)
	require.True(t, ok)
	require.Contains(t, operation["responses"], "409", "the document does not say a delete can be refused with 409")
}
