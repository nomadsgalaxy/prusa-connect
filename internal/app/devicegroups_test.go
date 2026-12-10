package app

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/authz"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
)

// TestTheFleetListNarrowsToOneGroup is the printer list read for one area: a
// person who sees the whole fleet asks for one group and gets its printers,
// and a group they cannot see answers nothing rather than an error, the way a
// tag nobody carries does.
func TestTheFleetListNarrowsToOneGroup(t *testing.T) {
	t.Parallel()

	const admin = "user:root"

	graph := newGraph(t)
	plane := planeOn(t, graph)
	inside := arrive(t, plane, "SIM-GROUP-IN")
	outside := arrive(t, plane, "SIM-GROUP-OUT")

	require.NoError(t, graph.Write(t.Context(), tuple(t, authz.TypeOrg, bootstrapOrg, authz.RelAdmin, admin)))

	root, err := authz.ParseSubject(admin)
	require.NoError(t, err)

	showroom, err := graph.CreateDeviceGroup(t.Context(), root, "Showroom")
	require.NoError(t, err)

	_, err = graph.WriteGrant(t.Context(), root,
		tuple(t, authz.TypeDevice, inside, authz.RelGroup, "device_group:"+showroom.ID))
	require.NoError(t, err)

	page, err := plane.List(t.Context(), admin, httpapi.DeviceQuery{})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{inside, outside}, deviceIDs(page))
	require.Equal(t, []httpapi.DeviceFilterValue{{Value: showroom.ID, Label: "Showroom", Count: 1}},
		groupFacet(t, page), "the toolbar offers the group by its name, with the printers it would list")

	page, err = plane.List(t.Context(), admin, httpapi.DeviceQuery{Groups: []string{showroom.ID}})
	require.NoError(t, err)
	require.Equal(t, []string{inside}, deviceIDs(page))
	require.Equal(t, 1, page.Total)

	page, err = plane.List(t.Context(), admin, httpapi.DeviceQuery{Groups: []string{"no-such-group"}})
	require.NoError(t, err)
	require.Empty(t, deviceIDs(page))
	require.Contains(t, groupFacet(t, page), httpapi.DeviceFilterValue{Value: "no-such-group"},
		"a chosen group nobody can see is kept as it was sent, with no name")
}

func groupFacet(t *testing.T, page httpapi.DevicePage) []httpapi.DeviceFilterValue {
	t.Helper()

	for _, filter := range page.Filters {
		if filter.Param == "group" {
			return filter.Values
		}
	}

	t.Fatal("the listing offers no group filter")

	return nil
}

func deviceIDs(page httpapi.DevicePage) []string {
	out := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		out = append(out, item.ID)
	}

	return out
}

// TestAPrinterArrivingForTheFirstTimeJoinsTheDefaultGroup is the catch-all on
// the path a real printer takes: admitted by a driver, it is listed in the
// org's default group without anybody placing it.
func TestAPrinterArrivingForTheFirstTimeJoinsTheDefaultGroup(t *testing.T) {
	t.Parallel()

	const admin = "user:root"

	graph := newGraph(t)
	plane := planeOn(t, graph)
	before := arrive(t, plane, "SIM-DEFAULT-BEFORE")

	require.NoError(t, graph.Write(t.Context(), tuple(t, authz.TypeOrg, bootstrapOrg, authz.RelAdmin, admin)))

	root, err := authz.ParseSubject(admin)
	require.NoError(t, err)

	pool, err := graph.CreateDeviceGroup(t.Context(), root, "Pool")
	require.NoError(t, err)
	require.NoError(t, graph.SetDefaultDeviceGroup(t.Context(), root, pool.ID, false))

	after := arrive(t, plane, "SIM-DEFAULT-AFTER")

	page, err := plane.List(t.Context(), admin, httpapi.DeviceQuery{Groups: []string{pool.ID}})
	require.NoError(t, err)
	require.Equal(t, []string{after}, deviceIDs(page),
		"the printer admitted before the default was chosen moved, or the new one did not join")
	require.NotEqual(t, before, after)
}
