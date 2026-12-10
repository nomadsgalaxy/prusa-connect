package authz

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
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
		require.Equal(t,
			DeviceGroup{ID: floor.ID, Name: "Floor", Devices: []string{"p-one", "p-two"}, Administer: true}, groups[1])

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
