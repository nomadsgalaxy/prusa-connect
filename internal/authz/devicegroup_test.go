package authz

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
)

// groupFixtureTuples is a server after its first run with four printers: one
// org, its administrator, and the people the cases below give access to.
//
//	root    is the org admin
//	olga    is an org viewer blocked off p-two
//	sam     holds manager on p-four and nothing else
//	mallory holds nothing
//
// p-other belongs to another org, so it is the device a group of this org may
// not take in.
var groupFixtureTuples = []string{
	"org:local#admin@user:root",
	"org:local#viewer@user:olga",
	"device:p-one#org@org:local",
	"device:p-two#org@org:local",
	"device:p-three#org@org:local",
	"device:p-four#org@org:local",
	"device:p-other#org@org:other",
	"device:p-two#blocked@user:olga",
	"device:p-four#manager@user:sam",
	"device:p-other#manager@user:root",
}

func seedGroupFixture(tb testing.TB, e engine) *Store {
	tb.Helper()

	store := newStore(tb, e)
	require.NoError(tb, store.UpsertDevices(tb.Context(),
		DeviceRow{ID: "p-one", Name: "One"}, DeviceRow{ID: "p-two", Name: "Two"},
		DeviceRow{ID: "p-three", Name: "Three"}, DeviceRow{ID: "p-four", Name: "Four"},
		DeviceRow{ID: "p-other", Name: "Other"}))
	require.NoError(tb, store.Write(tb.Context(), mustTuples(tb, groupFixtureTuples...)...))

	return store
}

// inGroup is the tuple that puts one device into one group.
func inGroup(tb testing.TB, device, group string) Tuple {
	tb.Helper()

	return mustTuple(tb, "device:"+device+"#group@device_group:"+group)
}

// onGroup is a tuple written on one group.
func onGroup(tb testing.TB, group, relation, subject string) Tuple {
	tb.Helper()

	return mustTuple(tb, "device_group:"+group+"#"+relation+"@"+subject)
}

func requireCan(tb testing.TB, store *Store, who string, action Action, device string, want bool) {
	tb.Helper()

	allowed, err := store.Can(tb.Context(), subjectOf(tb, who), action, deviceOf(tb, device))
	require.NoError(tb, err)
	require.Equalf(tb, want, allowed, "%s %s on %s", who, action, device)
}

// TestAGrantOnAGroupReachesEveryPrinterInIt is the issue in one case: a role
// written once on a group reaches the printers in it, a printer added later is
// covered straight away, and one taken out is not.
func TestAGrantOnAGroupReachesEveryPrinterInIt(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		showroom, err := store.CreateDeviceGroup(t.Context(), root, "Showroom")
		require.NoError(t, err)
		require.Equal(t, "Showroom", showroom.Name)
		require.Empty(t, showroom.Devices)

		_, err = store.WriteGrant(t.Context(), root, inGroup(t, "p-one", showroom.ID))
		require.NoError(t, err)
		_, err = store.WriteGrant(t.Context(), root, onGroup(t, showroom.ID, "operator", "user:mallory"))
		require.NoError(t, err)

		requireCan(t, store, "user:mallory", ActionOperate, "p-one", true)
		requireCan(t, store, "user:mallory", ActionConfigure, "p-one", false)
		requireCan(t, store, "user:mallory", ActionObserve, "p-three", false)

		_, err = store.WriteGrant(t.Context(), root, inGroup(t, "p-three", showroom.ID))
		require.NoError(t, err)
		requireCan(t, store, "user:mallory", ActionOperate, "p-three", true)

		require.NoError(t, store.WithdrawGrant(t.Context(), root, inGroup(t, "p-one", showroom.ID)))
		requireCan(t, store, "user:mallory", ActionObserve, "p-one", false)
		requireCan(t, store, "user:mallory", ActionOperate, "p-three", true)
	})
}

// TestABlockOnOnePrinterOverridesAGroupGrant holds the rule the org role
// already follows: a block on one printer removes whatever reaches it from
// above, a group grant included.
func TestABlockOnOnePrinterOverridesAGroupGrant(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		floor, err := store.CreateDeviceGroup(t.Context(), root, "Floor")
		require.NoError(t, err)

		for _, device := range []string{"p-one", "p-two"} {
			_, err = store.WriteGrant(t.Context(), root, inGroup(t, device, floor.ID))
			require.NoError(t, err)
		}

		_, err = store.WriteGrant(t.Context(), root, onGroup(t, floor.ID, "operator", "user:olga"))
		require.NoError(t, err)

		requireCan(t, store, "user:olga", ActionOperate, "p-one", true)
		requireCan(t, store, "user:olga", ActionObserve, "p-two", false)
	})
}

// TestAPrinterInTwoGroupsTakesTheHigherRole is the resolution rule read over
// two groups: the highest role by any path wins, and leaving one group leaves
// the other's.
func TestAPrinterInTwoGroupsTakesTheHigherRole(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
		require.NoError(t, err)
		lab, err := store.CreateDeviceGroup(t.Context(), root, "Lab")
		require.NoError(t, err)

		for _, write := range []Tuple{
			inGroup(t, "p-three", pool.ID),
			inGroup(t, "p-three", lab.ID),
			onGroup(t, pool.ID, "viewer", "user:mallory"),
			onGroup(t, lab.ID, "manager", "user:mallory"),
		} {
			_, err = store.WriteGrant(t.Context(), root, write)
			require.NoError(t, err)
		}

		requireCan(t, store, "user:mallory", ActionConfigure, "p-three", true)

		require.NoError(t, store.WithdrawGrant(t.Context(), root, inGroup(t, "p-three", lab.ID)))
		requireCan(t, store, "user:mallory", ActionConfigure, "p-three", false)
		requireCan(t, store, "user:mallory", ActionObserve, "p-three", true)
	})
}

// TestOnlyAnAdministratorChangesAGroup is the permission half. The org admin
// creates, renames and deletes a group. A manager of the group administers its
// grants and may put a printer they already manage into it, the way a
// printer's manager administers the printer's grants. Nobody else may do
// either, and a refusal for a group that is not there reads as one for a group
// the caller may not touch.
func TestOnlyAnAdministratorChangesAGroup(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")
		sam := subjectOf(t, "user:sam")
		mallory := subjectOf(t, "user:mallory")

		_, err := store.CreateDeviceGroup(t.Context(), mallory, "Mine")
		requireCode(t, err, CodeAccessDenied())

		_, err = store.CreateDeviceGroup(t.Context(), sam, "Mine")
		requireCode(t, err, CodeAccessDenied())

		group, err := store.CreateDeviceGroup(t.Context(), root, "Showroom")
		require.NoError(t, err)

		// sam manages p-four and not the group, so he may not put it in.
		_, err = store.WriteGrant(t.Context(), sam, inGroup(t, "p-four", group.ID))
		requireCode(t, err, CodeAccessDenied())

		_, err = store.WriteGrant(t.Context(), sam, onGroup(t, group.ID, "viewer", "user:mallory"))
		requireCode(t, err, CodeAccessDenied())

		_, err = store.Grants(t.Context(), sam, objectOf(t, TypeDeviceGroup, group.ID))
		requireCode(t, err, CodeAccessDenied())

		require.Error(t, store.RenameDeviceGroup(t.Context(), mallory, group.ID, "Taken"))
		require.Error(t, store.DeleteDeviceGroup(t.Context(), mallory, group.ID))

		// Once root makes him a manager of the group, he administers its grants
		// and may bring in the printer he already manages.
		_, err = store.WriteGrant(t.Context(), root, onGroup(t, group.ID, "manager", "user:sam"))
		require.NoError(t, err)

		_, err = store.WriteGrant(t.Context(), sam, inGroup(t, "p-four", group.ID))
		require.NoError(t, err)

		_, err = store.WriteGrant(t.Context(), sam, onGroup(t, group.ID, "viewer", "user:mallory"))
		require.NoError(t, err)
		requireCan(t, store, "user:mallory", ActionObserve, "p-four", true)

		// The group's name and its existence stay the org admin's.
		requireCode(t, store.RenameDeviceGroup(t.Context(), sam, group.ID, "Sam's"), CodeAccessDenied())
		requireCode(t, store.DeleteDeviceGroup(t.Context(), sam, group.ID), CodeAccessDenied())

		// He may not withdraw the grant he administers with, as on a printer.
		err = store.WithdrawGrant(t.Context(), sam, onGroup(t, group.ID, "manager", "user:sam"))
		requireCode(t, err, CodeAccessDenied())

		hidden := problemOf(t, store.RenameDeviceGroup(t.Context(), mallory, group.ID, "x"))
		missing := problemOf(t, store.RenameDeviceGroup(t.Context(), mallory, "no-such-group", "x"))
		require.Equal(t,
			replaceID(missing, "no-such-group"), replaceID(hidden, group.ID),
			"a refusal for a group the caller may not touch must read as one for a group that is not there")
	})
}

// TestTheStructureOfAGroupIsNotWritableThroughTheSurface keeps the two
// structure edges out of a caller's hands. The org edge is written when the
// group is created and says who administers it, so withdrawing it would leave
// a group nobody can change. A parent edge would nest groups, which nothing
// shows yet.
func TestTheStructureOfAGroupIsNotWritableThroughTheSurface(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		outer, err := store.CreateDeviceGroup(t.Context(), root, "Outer")
		require.NoError(t, err)
		inner, err := store.CreateDeviceGroup(t.Context(), root, "Inner")
		require.NoError(t, err)

		err = store.WithdrawGrant(t.Context(), root, onGroup(t, inner.ID, "org", "org:local"))
		requireCode(t, err, CodeAccessDenied())

		_, err = store.WriteGrant(t.Context(), root, onGroup(t, inner.ID, "parent", "device_group:"+outer.ID))
		requireCode(t, err, CodeAccessDenied())

		_, err = store.WriteGrant(t.Context(), root, onGroup(t, inner.ID, "org", "org:other"))
		requireCode(t, err, CodeAccessDenied())
	})
}

// TestAGroupTakesInOnlyPrintersOfItsOwnOrg refuses the one membership that
// would widen who administers a printer: a group carries its org, so a printer
// of another org joining it would put that printer under this org's admins.
func TestAGroupTakesInOnlyPrintersOfItsOwnOrg(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		group, err := store.CreateDeviceGroup(t.Context(), root, "Showroom")
		require.NoError(t, err)

		_, err = store.WriteGrant(t.Context(), root, inGroup(t, "p-other", group.ID))
		requireCode(t, err, CodeAccessDenied())
	})
}

// TestDeletingAGroupTakesItsGrantsAndPrintersWithIt holds what a delete does to
// access: everything the group conferred goes with it in one change, and no
// tuple is left naming an id that no longer has a name.
func TestDeletingAGroupTakesItsGrantsAndPrintersWithIt(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		group, err := store.CreateDeviceGroup(t.Context(), root, "Showroom")
		require.NoError(t, err)

		for _, write := range []Tuple{
			inGroup(t, "p-one", group.ID),
			onGroup(t, group.ID, "operator", "user:mallory"),
		} {
			_, err = store.WriteGrant(t.Context(), root, write)
			require.NoError(t, err)
		}

		before := store.Epoch()

		require.NoError(t, store.DeleteDeviceGroup(t.Context(), root, group.ID))
		require.Greater(t, store.Epoch(), before, "a delete that took access moved no generation")

		requireCan(t, store, "user:mallory", ActionObserve, "p-one", false)

		held, err := store.Grants(t.Context(), root, deviceOf(t, "p-one"))
		require.NoError(t, err)
		require.NotContains(t, held, inGroup(t, "p-one", group.ID))

		groups, err := store.DeviceGroups(t.Context(), root)
		require.NoError(t, err)
		require.Empty(t, groups)

		_, err = store.Grants(t.Context(), root, objectOf(t, TypeDeviceGroup, group.ID))
		requireCode(t, err, CodeAccessDenied())
	})
}

// TestTheGroupListShowsWhatTheCallerMaySee is the read. The org admin sees
// every group, an empty one included, and every printer in it. Anybody else
// sees a group when they see a printer in it, and only the printers they see,
// so the list says nothing about a printer the graph would hide.
func TestTheGroupListShowsWhatTheCallerMaySee(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		floor, err := store.CreateDeviceGroup(t.Context(), root, "floor")
		require.NoError(t, err)
		_, err = store.CreateDeviceGroup(t.Context(), root, "Annex")
		require.NoError(t, err)

		for _, device := range []string{"p-one", "p-two"} {
			_, err = store.WriteGrant(t.Context(), root, inGroup(t, device, floor.ID))
			require.NoError(t, err)
		}

		require.NoError(t, store.RenameDeviceGroup(t.Context(), root, floor.ID, "Floor"))

		groups, err := store.DeviceGroups(t.Context(), root)
		require.NoError(t, err)
		require.Len(t, groups, 2)
		require.Equal(t, "Annex", groups[0].Name, "the list is in name order, ignoring case")
		require.Equal(
			t,
			DeviceGroup{
				ID:         floor.ID,
				Name:       "Floor",
				Devices:    []string{"p-one", "p-two"},
				Administer: true,
				Manage:     true,
			},
			groups[1],
		)

		// An administrator blocked off a printer does not see it in the group.
		_, err = store.WriteGrant(t.Context(), root, onGroup(t, floor.ID, "manager", "user:sam"))
		require.NoError(t, err)
		_, err = store.WriteGrant(t.Context(), root, mustTuple(t, "device:p-two#blocked@user:sam"))
		require.NoError(t, err)

		groups, err = store.DeviceGroups(t.Context(), subjectOf(t, "user:sam"))
		require.NoError(t, err)
		require.Equal(t,
			[]DeviceGroup{{ID: floor.ID, Name: "Floor", Devices: []string{"p-one"}, Administer: true}}, groups)

		// olga is an org viewer blocked off p-two.
		groups, err = store.DeviceGroups(t.Context(), subjectOf(t, "user:olga"))
		require.NoError(t, err)
		require.Equal(t, []DeviceGroup{{ID: floor.ID, Name: "Floor", Devices: []string{"p-one"}}}, groups,
			"an org viewer sees the group by its printers and does not administer it")

		groups, err = store.DeviceGroups(t.Context(), subjectOf(t, "user:mallory"))
		require.NoError(t, err)
		require.Empty(t, groups)
		require.NotNil(t, groups, "an empty list is a list")

		byDevice, err := store.GroupsByDevice(t.Context())
		require.NoError(t, err)
		require.Equal(t, map[string][]DeviceGroup{
			"p-one": {{ID: floor.ID, Name: "Floor"}},
			"p-two": {{ID: floor.ID, Name: "Floor"}},
		}, byDevice)
	})
}

// replaceID blanks one id out of a refusal, so two refusals compare by wording.
func replaceID(refusal, id string) string { return strings.ReplaceAll(refusal, id, "<id>") }

// TestAGroupManagerCannotTakeAnythingFromTheOrgAdmin holds the order of the
// two kinds of standing on a printer. The org admin's arrives through the org,
// which is tenancy. A group manager's arrives through the group, which is a
// delegation like a grant on the printer. So the manager may not block the org
// admin, or anybody holding an org role, off a printer in the group, and the
// org admin can still take the group's roles away.
func TestAGroupManagerCannotTakeAnythingFromTheOrgAdmin(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")
		sam := subjectOf(t, "user:sam")

		group, err := store.CreateDeviceGroup(t.Context(), root, "Showroom")
		require.NoError(t, err)

		for _, write := range []Tuple{
			inGroup(t, "p-one", group.ID),
			onGroup(t, group.ID, "manager", "user:sam"),
			onGroup(t, group.ID, "operator", "user:mallory"),
		} {
			_, err = store.WriteGrant(t.Context(), root, write)
			require.NoError(t, err)
		}

		_, err = store.WriteGrant(t.Context(), sam, mustTuple(t, "device:p-one#blocked@user:root"))
		requireCode(t, err, CodeAccessDenied())

		_, err = store.WriteGrant(t.Context(), sam, mustTuple(t, "device:p-one#blocked@user:olga"))
		requireCode(t, err, CodeAccessDenied())

		requireCan(t, store, "user:root", ActionAdminister, "p-one", true)

		// What the group gives is the group manager's to take, as a grant on
		// a printer is its manager's.
		_, err = store.WriteGrant(t.Context(), sam, mustTuple(t, "device:p-one#blocked@user:mallory"))
		require.NoError(t, err)
		requireCan(t, store, "user:mallory", ActionObserve, "p-one", false)

		require.NoError(t, store.WithdrawGrant(t.Context(), root, onGroup(t, group.ID, "manager", "user:sam")))
		require.NoError(t, store.DeleteDeviceGroup(t.Context(), root, group.ID))
	})
}

// groupsOf is the groups one device is directly in, read off the tuples.
func groupsOf(tb testing.TB, store *Store, device string) []string {
	tb.Helper()

	byDevice, err := store.GroupsByDevice(tb.Context())
	require.NoError(tb, err)

	var out []string
	for _, group := range byDevice[device] {
		out = append(out, group.Name)
	}

	return out
}

// TestANewPrinterJoinsTheDefaultGroup is the catch-all. A printer registered
// for the first time lands in the org's default group, so the roles written
// there reach it straight away. A printer the directory already holds is not
// moved when it dials in again, because somebody may have taken it out.
func TestANewPrinterJoinsTheDefaultGroup(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
		require.NoError(t, err)
		_, err = store.WriteGrant(t.Context(), root, onGroup(t, pool.ID, "viewer", "user:mallory"))
		require.NoError(t, err)

		require.NoError(t, store.SetDefaultDeviceGroup(t.Context(), root, pool.ID, false))
		require.Empty(t, groupsOf(t, store, "p-one"), "choosing a default moved a printer nobody asked to move")

		arrive := func(id string) {
			require.NoError(t, store.RegisterDevice(t.Context(), DeviceRow{ID: id, Name: id},
				mustTuple(t, "device:"+id+"#org@org:local")))
		}

		arrive("p-new")
		require.Equal(t, []string{"Pool"}, groupsOf(t, store, "p-new"))
		requireScopedMatchesWhole(t, store)
		requireCan(t, store, "user:mallory", ActionObserve, "p-new", true)

		// Taken out by hand, it stays out when it dials in again.
		require.NoError(t, store.WithdrawGrant(t.Context(), root, inGroup(t, "p-new", pool.ID)))
		arrive("p-new")
		require.Empty(t, groupsOf(t, store, "p-new"))

		arrive("p-one")
		require.Empty(t, groupsOf(t, store, "p-one"), "a printer already registered joined the default")

		// A printer of another org does not join this org's default.
		require.NoError(t, store.RegisterDevice(t.Context(), DeviceRow{ID: "p-far", Name: "far"},
			mustTuple(t, "device:p-far#org@org:other")))
		require.Empty(t, groupsOf(t, store, "p-far"))
	})
}

// TestChoosingADefaultCanAdoptThePrintersInNoGroup is the migration for a
// server that already has printers. It is opt-in, because adopting a printer
// gives the group's roles on it, and that is somebody's decision to make.
func TestChoosingADefaultCanAdoptThePrintersInNoGroup(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		lab, err := store.CreateDeviceGroup(t.Context(), root, "Lab")
		require.NoError(t, err)
		pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
		require.NoError(t, err)

		_, err = store.WriteGrant(t.Context(), root, inGroup(t, "p-one", lab.ID))
		require.NoError(t, err)

		require.NoError(t, store.SetDefaultDeviceGroup(t.Context(), root, pool.ID, true))

		require.Equal(t, []string{"Lab"}, groupsOf(t, store, "p-one"), "a grouped printer was adopted")

		for _, id := range []string{"p-two", "p-three", "p-four"} {
			require.Equalf(t, []string{"Pool"}, groupsOf(t, store, id), "%s was not adopted", id)
		}

		require.Empty(t, groupsOf(t, store, "p-other"), "a printer of another org was adopted")
		requireScopedMatchesWhole(t, store)
	})
}

// TestTheDefaultGroupIsKeptAndCatchesWhatADeleteLeaves holds both halves of the
// delete rule. The default itself cannot be deleted until another group is the
// default. Deleting any other group sends each printer it leaves in no group
// to the default, and a printer still in another group stays where it is.
func TestTheDefaultGroupIsKeptAndCatchesWhatADeleteLeaves(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
		require.NoError(t, err)
		showroom, err := store.CreateDeviceGroup(t.Context(), root, "Showroom")
		require.NoError(t, err)
		lab, err := store.CreateDeviceGroup(t.Context(), root, "Lab")
		require.NoError(t, err)

		for _, write := range []Tuple{
			inGroup(t, "p-one", showroom.ID),
			inGroup(t, "p-two", showroom.ID),
			inGroup(t, "p-two", lab.ID),
		} {
			_, err = store.WriteGrant(t.Context(), root, write)
			require.NoError(t, err)
		}

		require.NoError(t, store.SetDefaultDeviceGroup(t.Context(), root, pool.ID, false))

		requireCode(t, store.DeleteDeviceGroup(t.Context(), root, pool.ID), CodeDefaultGroupInUse())

		require.NoError(t, store.DeleteDeviceGroup(t.Context(), root, showroom.ID))
		require.Equal(t, []string{"Pool"}, groupsOf(t, store, "p-one"))
		require.Equal(t, []string{"Lab"}, groupsOf(t, store, "p-two"))
		requireScopedMatchesWhole(t, store)

		groups, err := store.DeviceGroups(t.Context(), root)
		require.NoError(t, err)
		require.True(t, groups[slices.IndexFunc(groups, func(g DeviceGroup) bool { return g.ID == pool.ID })].Default)
		require.False(t, groups[slices.IndexFunc(groups, func(g DeviceGroup) bool { return g.ID == lab.ID })].Default)

		// Once another group is the default, the old one may go.
		require.NoError(t, store.SetDefaultDeviceGroup(t.Context(), root, lab.ID, false))
		require.NoError(t, store.DeleteDeviceGroup(t.Context(), root, pool.ID))
		require.Equal(t, []string{"Lab"}, groupsOf(t, store, "p-one"))

		// With no default, a delete leaves its printers in no group.
		requireCode(t, store.ClearDefaultDeviceGroup(t.Context(), root, showroom.ID), CodeAccessDenied())
		requireCode(t, store.DeleteDeviceGroup(t.Context(), root, lab.ID), CodeDefaultGroupInUse())
		require.NoError(t, store.ClearDefaultDeviceGroup(t.Context(), root, lab.ID))
		require.NoError(t, store.DeleteDeviceGroup(t.Context(), root, lab.ID))
		require.Empty(t, groupsOf(t, store, "p-one"))
	})
}

// TestOnlyTheOrgAdminChoosesTheDefault keeps the catch-all an org decision. A
// group's manager administers the group's roles and not which group every new
// printer lands in, and a group that is not there is refused as one the caller
// may not touch.
func TestOnlyTheOrgAdminChoosesTheDefault(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")
		sam := subjectOf(t, "user:sam")

		pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
		require.NoError(t, err)
		_, err = store.WriteGrant(t.Context(), root, onGroup(t, pool.ID, "manager", "user:sam"))
		require.NoError(t, err)

		requireCode(t, store.SetDefaultDeviceGroup(t.Context(), sam, pool.ID, true), CodeAccessDenied())
		requireCode(t, store.SetDefaultDeviceGroup(t.Context(), root, "no-such-group", false), CodeAccessDenied())
		require.NoError(t, store.SetDefaultDeviceGroup(t.Context(), root, pool.ID, false))
		requireCode(t, store.ClearDefaultDeviceGroup(t.Context(), sam, pool.ID), CodeAccessDenied())
		require.Empty(t, groupsOf(t, store, "p-two"), "a refused choice adopted printers anyway")
	})
}

// TestAdoptingConfersNothingTheAdminDoesNotHold is the bound on the migration.
// An org admin blocked off one printer in no group may not hand the default
// group's roles out on it by adopting it, the same bound an org grant meets.
// Choosing the default without adopting still works.
func TestAdoptingConfersNothingTheAdminDoesNotHold(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
		require.NoError(t, err)
		_, err = store.WriteGrant(t.Context(), root, onGroup(t, pool.ID, "viewer", "user:mallory"))
		require.NoError(t, err)
		require.NoError(t, store.Write(t.Context(), mustTuple(t, "device:p-three#blocked@user:root")))

		requireCode(t, store.SetDefaultDeviceGroup(t.Context(), root, pool.ID, true), CodeAccessDenied())
		requireCan(t, store, "user:mallory", ActionObserve, "p-three", false)
		require.Empty(t, groupsOf(t, store, "p-two"), "a refused adoption moved a printer anyway")

		require.NoError(t, store.SetDefaultDeviceGroup(t.Context(), root, pool.ID, false))
	})
}

// TestOnlyPrintersJoinTheDefaultGroup keeps the catch-all to what it is named
// for. A camera standing on its own, or a device of a kind an extension
// declared, carries an org edge and no group, and neither the adoption nor a
// first registration puts it in the printer group.
func TestOnlyPrintersJoinTheDefaultGroup(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		require.NoError(t, store.RegisterDevice(t.Context(),
			DeviceRow{ID: "cam-alone", Name: "Bench camera", Kind: ref.DeviceKindCamera},
			mustTuple(t, "device:cam-alone#org@org:local")))

		pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
		require.NoError(t, err)
		require.NoError(t, store.SetDefaultDeviceGroup(t.Context(), root, pool.ID, true))

		require.Empty(t, groupsOf(t, store, "cam-alone"), "the adoption took a camera")
		require.Equal(t, []string{"Pool"}, groupsOf(t, store, "p-two"))

		require.NoError(t, store.RegisterDevice(t.Context(),
			DeviceRow{ID: "cam-new", Name: "New camera", Kind: ref.DeviceKindCamera},
			mustTuple(t, "device:cam-new#org@org:local")))
		require.Empty(t, groupsOf(t, store, "cam-new"), "a first registration put a camera in the default")
	})
}

// TestTheListSaysWhoManagesAGroup separates the two kinds of administrator, so
// a page offers the org admin's controls (rename, delete, the default) only to
// the org admin and not to a manager of the group.
func TestTheListSaysWhoManagesAGroup(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
		require.NoError(t, err)
		_, err = store.WriteGrant(t.Context(), root, onGroup(t, pool.ID, "manager", "user:sam"))
		require.NoError(t, err)

		groups, err := store.DeviceGroups(t.Context(), root)
		require.NoError(t, err)
		require.True(t, groups[0].Manage)

		groups, err = store.DeviceGroups(t.Context(), subjectOf(t, "user:sam"))
		require.NoError(t, err)
		require.True(t, groups[0].Administer)
		require.False(t, groups[0].Manage)
	})
}

// TestClearingAGroupThatIsNotTheDefaultChangesNothing keeps the clear from
// reaching past the group its path names.
func TestClearingAGroupThatIsNotTheDefaultChangesNothing(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
		require.NoError(t, err)
		lab, err := store.CreateDeviceGroup(t.Context(), root, "Lab")
		require.NoError(t, err)

		require.NoError(t, store.SetDefaultDeviceGroup(t.Context(), root, pool.ID, false))
		require.NoError(t, store.ClearDefaultDeviceGroup(t.Context(), root, lab.ID))
		requireCode(t, store.DeleteDeviceGroup(t.Context(), root, pool.ID), CodeDefaultGroupInUse())
	})
}

// TestTheFallbackIsBoundedLikeTheDelete is the delete's bound read across the
// printers it moves. An org admin blocked off a printer may not delete the
// group that printer is in when the delete would hand the default group's
// roles out on it, and the refused delete changes nothing.
func TestTheFallbackIsBoundedLikeTheDelete(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")

		pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
		require.NoError(t, err)
		lab, err := store.CreateDeviceGroup(t.Context(), root, "Lab")
		require.NoError(t, err)

		for _, write := range []Tuple{
			onGroup(t, pool.ID, "viewer", "user:mallory"),
			inGroup(t, "p-three", lab.ID),
		} {
			_, err = store.WriteGrant(t.Context(), root, write)
			require.NoError(t, err)
		}

		require.NoError(t, store.SetDefaultDeviceGroup(t.Context(), root, pool.ID, false))
		require.NoError(t, store.Write(t.Context(), mustTuple(t, "device:p-three#blocked@user:root")))

		requireCode(t, store.DeleteDeviceGroup(t.Context(), root, lab.ID), CodeAccessDenied())
		require.Equal(t, []string{"Lab"}, groupsOf(t, store, "p-three"))
		requireCan(t, store, "user:mallory", ActionObserve, "p-three", false)
	})
}

// TestANewPersonGetsTheRoleTheDefaultGroupGives holds the role a person gets
// at their first sign-in. It is off until the org admin sets it, only the
// default group gives it, it reaches the printers in that group, and moving
// the default keeps it while clearing the default drops it.
func TestANewPersonGetsTheRoleTheDefaultGroupGives(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")
		ctx := t.Context()

		granted, err := store.GrantNewPerson(ctx, "nora")
		require.NoError(t, err)
		require.Empty(t, granted, "a server with no default group gave a new person a role")

		pool, err := store.CreateDeviceGroup(ctx, root, "Pool")
		require.NoError(t, err)
		lab, err := store.CreateDeviceGroup(ctx, root, "Lab")
		require.NoError(t, err)
		_, err = store.WriteGrant(ctx, root, inGroup(t, "p-one", pool.ID))
		require.NoError(t, err)

		// The role is set on the default only.
		require.NoError(t, store.SetNewPersonRole(ctx, root, pool.ID, RelOperator))
		require.Equal(t, Relation(""), newPersonRoleOf(t, store, "Pool"))

		require.NoError(t, store.SetDefaultDeviceGroup(ctx, root, pool.ID, false))

		granted, err = store.GrantNewPerson(ctx, "nora")
		require.NoError(t, err)
		require.Empty(t, granted, "a default with no role set gave a new person one")

		require.NoError(t, store.SetNewPersonRole(ctx, root, pool.ID, RelOperator))
		require.Equal(t, RelOperator, newPersonRoleOf(t, store, "Pool"))

		granted, err = store.GrantNewPerson(ctx, "nora")
		require.NoError(t, err)
		require.Equal(t, []Tuple{onGroup(t, pool.ID, "operator", "user:nora")}, granted)
		requireCan(t, store, "user:nora", ActionOperate, "p-one", true)
		requireCan(t, store, "user:nora", ActionObserve, "p-two", false)
		requireScopedMatchesWhole(t, store)

		// Moving the default carries the role; clearing it drops it.
		require.NoError(t, store.SetDefaultDeviceGroup(ctx, root, lab.ID, false))
		require.Equal(t, RelOperator, newPersonRoleOf(t, store, "Lab"))
		require.Equal(t, Relation(""), newPersonRoleOf(t, store, "Pool"))

		require.NoError(t, store.ClearDefaultDeviceGroup(ctx, root, lab.ID))
		require.NoError(t, store.SetDefaultDeviceGroup(ctx, root, lab.ID, false))
		require.Equal(t, Relation(""), newPersonRoleOf(t, store, "Lab"))

		granted, err = store.GrantNewPerson(ctx, "otto")
		require.NoError(t, err)
		require.Empty(t, granted)
	})
}

// TestOnlyTheOrgAdminSetsTheNewPersonRole holds the setting to the admin who
// chooses the default, and to the roles a group grant takes.
func TestOnlyTheOrgAdminSetsTheNewPersonRole(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")
		sam := subjectOf(t, "user:sam")

		pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
		require.NoError(t, err)
		require.NoError(t, store.SetDefaultDeviceGroup(t.Context(), root, pool.ID, false))
		_, err = store.WriteGrant(t.Context(), root, onGroup(t, pool.ID, "manager", "user:sam"))
		require.NoError(t, err)

		requireCode(t, store.SetNewPersonRole(t.Context(), sam, pool.ID, RelViewer), CodeAccessDenied())
		requireCode(t, store.SetNewPersonRole(t.Context(), root, pool.ID, RelAdmin), CodeUnknownRelation())
		requireCode(t, store.SetNewPersonRole(t.Context(), root, pool.ID, RelBlocked), CodeUnknownRelation())
		require.Equal(t, Relation(""), newPersonRoleOf(t, store, "Pool"))
	})
}

// newPersonRoleOf is the role the listing reports on one group, read as the
// org admin.
func newPersonRoleOf(tb testing.TB, store *Store, name string) Relation {
	tb.Helper()

	groups, err := store.DeviceGroups(tb.Context(), subjectOf(tb, "user:root"))
	require.NoError(tb, err)

	for _, group := range groups {
		if group.Name == name {
			return group.NewPersonRole
		}
	}

	require.Failf(tb, "no such group", "%s", name)

	return ""
}

// TestANewPersonJoinsTheGroupTheDefaultGroupNames holds the group a person
// joins at their first sign-in. It is off until the org admin sets it, only
// the org admin sets it, and joining gives the new person what the group holds:
// here the storage a printer group can't grant.
func TestANewPersonJoinsTheGroupTheDefaultGroupNames(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedGroupFixture(t, e)
		root := subjectOf(t, "user:root")
		sam := subjectOf(t, "user:sam")
		ctx := t.Context()
		storage := objectOf(t, TypeResourceKind, "storage")

		pool, err := store.CreateDeviceGroup(ctx, root, "Pool")
		require.NoError(t, err)
		require.NoError(t, store.SetDefaultDeviceGroup(ctx, root, pool.ID, false))
		require.NoError(t, store.Write(ctx, mustTuples(t,
			"resource_kind:storage#org@org:local", "resource_kind:storage#operator@group:members#member")...))

		granted, err := store.GrantNewPerson(ctx, "nora")
		require.NoError(t, err)
		require.Empty(t, granted, "a default with no group set had a new person join one")

		_, err = store.WriteGrant(ctx, root, onGroup(t, pool.ID, "manager", "user:sam"))
		require.NoError(t, err)
		requireCode(t, store.SetNewPersonGroup(ctx, sam, pool.ID, "members"), CodeAccessDenied())

		require.NoError(t, store.SetNewPersonRole(ctx, root, pool.ID, RelOperator))
		require.NoError(t, store.SetNewPersonGroup(ctx, root, pool.ID, "members"))
		require.Equal(t, "members", newPersonGroupOf(t, store, "Pool"))

		granted, err = store.GrantNewPerson(ctx, "otto")
		require.NoError(t, err)
		require.ElementsMatch(t, []Tuple{
			onGroup(t, pool.ID, "operator", "user:otto"),
			mustTuple(t, "group:members#member@user:otto"),
		}, granted)

		allowed, err := store.Can(ctx, subjectOf(t, "user:otto"), ActionWriteStorage, storage)
		require.NoError(t, err)
		require.True(t, allowed, "joining the group did not give its storage")
		requireScopedMatchesWhole(t, store)

		// Clearing it joins none.
		require.NoError(t, store.SetNewPersonGroup(ctx, root, pool.ID, ""))
		require.Empty(t, newPersonGroupOf(t, store, "Pool"))

		granted, err = store.GrantNewPerson(ctx, "pia")
		require.NoError(t, err)
		require.Equal(t, []Tuple{onGroup(t, pool.ID, "operator", "user:pia")}, granted)
	})
}

// newPersonGroupOf is the group the listing reports on one printer group, read
// as the org admin.
func newPersonGroupOf(tb testing.TB, store *Store, name string) string {
	tb.Helper()

	groups, err := store.DeviceGroups(tb.Context(), subjectOf(tb, "user:root"))
	require.NoError(tb, err)

	for _, group := range groups {
		if group.Name == name {
			return group.NewPersonGroup
		}
	}

	tb.Fatalf("no group %q", name)

	return ""
}
