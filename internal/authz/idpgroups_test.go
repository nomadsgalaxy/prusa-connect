package authz

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMatchSignInRulesIgnoresCaseAndFallsBackToTheCatchAll holds the matching:
// a provider group matches a rule without case, and the catch-all rules count
// only for a person no other rule matches.
func TestMatchSignInRulesIgnoresCaseAndFallsBackToTheCatchAll(t *testing.T) {
	t.Parallel()

	admins := SignInRule{ID: "a", IDPGroup: "Farm-Admins", Role: RelAdmin}
	showroom := SignInRule{ID: "s", IDPGroup: "showroom", DeviceGroup: "g1", Role: RelOperator}
	everyone := SignInRule{ID: "e", DeviceGroup: "g2", Role: RelViewer}
	rules := []SignInRule{admins, showroom, everyone}

	require.Equal(t, []SignInRule{admins, showroom}, MatchSignInRules(rules, []string{"farm-admins", "SHOWROOM"}))
	require.Equal(t, []SignInRule{showroom}, MatchSignInRules(rules, []string{"showroom", "other"}))
	require.Equal(t, []SignInRule{everyone}, MatchSignInRules(rules, []string{"other"}))
	require.Equal(t, []SignInRule{everyone}, MatchSignInRules(rules, nil))
	require.Empty(t, MatchSignInRules([]SignInRule{admins}, nil))
}

// signInFixture is the group fixture with a Pool group holding p-one and a Lab
// group holding p-two.
func signInFixture(t *testing.T, e engine) (*Store, DeviceGroup, DeviceGroup) {
	t.Helper()

	store := seedGroupFixture(t, e)
	root := subjectOf(t, "user:root")

	pool, err := store.CreateDeviceGroup(t.Context(), root, "Pool")
	require.NoError(t, err)
	lab, err := store.CreateDeviceGroup(t.Context(), root, "Lab")
	require.NoError(t, err)

	for _, write := range []Tuple{inGroup(t, "p-one", pool.ID), inGroup(t, "p-two", lab.ID)} {
		_, err = store.WriteGrant(t.Context(), root, write)
		require.NoError(t, err)
	}

	return store, pool, lab
}

func createRule(t *testing.T, store *Store, rule SignInRule) SignInRule {
	t.Helper()

	made, err := store.CreateSignInRule(t.Context(), subjectOf(t, "user:root"), rule)
	require.NoError(t, err)

	return made
}

func syncGroups(t *testing.T, store *Store, principal string, groups ...string) SignInSync {
	t.Helper()

	out, err := store.SyncSignInGroups(t.Context(), principal, groups)
	require.NoError(t, err)

	return out
}

// TestAnAutomaticRuleFollowsTheProviderGroups holds the sync: a matching group
// adds the role, losing it takes the role back, and a second sign-in with the
// same groups changes nothing.
func TestAnAutomaticRuleFollowsTheProviderGroups(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, pool, _ := signInFixture(t, e)
		createRule(t, store, SignInRule{IDPGroup: "farm", DeviceGroup: pool.ID, Role: RelOperator, Auto: true})

		out := syncGroups(t, store, "nora", "farm")
		require.Equal(t, []Tuple{onGroup(t, pool.ID, "operator", "user:nora")}, out.Added)
		requireCan(t, store, "user:nora", ActionOperate, "p-one", true)
		requireCan(t, store, "user:nora", ActionObserve, "p-two", false)
		requireScopedMatchesWhole(t, store)

		require.Equal(t, SignInSync{}, syncGroups(t, store, "nora", "farm"))

		out = syncGroups(t, store, "nora", "other")
		require.Equal(t, []Tuple{onGroup(t, pool.ID, "operator", "user:nora")}, out.Removed)
		requireCan(t, store, "user:nora", ActionObserve, "p-one", false)
		requireScopedMatchesWhole(t, store)
	})
}

// TestASyncNeverTakesARoleAnAdminGave holds the line between the two sources:
// a role given by hand before the rule stays when the group goes, and so does
// one an admin writes over a role the rule gave.
func TestASyncNeverTakesARoleAnAdminGave(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, pool, lab := signInFixture(t, e)
		root := subjectOf(t, "user:root")
		createRule(t, store, SignInRule{IDPGroup: "farm", DeviceGroup: pool.ID, Role: RelOperator, Auto: true})
		createRule(t, store, SignInRule{IDPGroup: "lab", DeviceGroup: lab.ID, Role: RelViewer, Auto: true})

		// Given by hand first: the rule finds it held and leaves it the admin's.
		_, err := store.WriteGrant(t.Context(), root, onGroup(t, pool.ID, "operator", "user:nora"))
		require.NoError(t, err)

		out := syncGroups(t, store, "nora", "farm", "lab")
		require.Equal(t, []Tuple{onGroup(t, lab.ID, "viewer", "user:nora")}, out.Added)

		// Written by hand after the rule gave it: the admin takes it over.
		_, err = store.WriteGrant(t.Context(), root, onGroup(t, lab.ID, "viewer", "user:nora"))
		require.NoError(t, err)

		out = syncGroups(t, store, "nora")
		require.Empty(t, out.Removed)
		requireCan(t, store, "user:nora", ActionOperate, "p-one", true)
		requireCan(t, store, "user:nora", ActionObserve, "p-two", true)
	})
}

// TestARuleUnderReviewWaitsForTheAdmin holds the review: a match grants
// nothing until approved, an approval stays while the person keeps the group,
// a rejection stays rejected, and losing the group forgets both.
func TestARuleUnderReviewWaitsForTheAdmin(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, pool, _ := signInFixture(t, e)
		root := subjectOf(t, "user:root")
		rule := createRule(t, store, SignInRule{IDPGroup: "farm", DeviceGroup: pool.ID, Role: RelOperator})

		out := syncGroups(t, store, "nora", "farm")
		require.Equal(t, []string{rule.ID}, out.Pending)
		require.Empty(t, out.Added)
		requireCan(t, store, "user:nora", ActionObserve, "p-one", false)

		_, reviews, err := store.SignInRules(t.Context(), root)
		require.NoError(t, err)
		require.Equal(t, []SignInReview{{Principal: "nora", RuleID: rule.ID, State: ReviewPending}}, reviews)

		require.NoError(t, store.ReviewSignInMatch(t.Context(), root, "nora", rule.ID, true))
		requireCan(t, store, "user:nora", ActionOperate, "p-one", true)
		require.Equal(t, SignInSync{}, syncGroups(t, store, "nora", "farm"))

		// Rejecting an approved match takes the role back, and it stays rejected.
		require.NoError(t, store.ReviewSignInMatch(t.Context(), root, "nora", rule.ID, false))
		requireCan(t, store, "user:nora", ActionObserve, "p-one", false)
		require.Equal(t, SignInSync{}, syncGroups(t, store, "nora", "farm"))

		// Leaving the group forgets the review, so coming back asks again.
		syncGroups(t, store, "nora")
		require.Equal(t, []string{rule.ID}, syncGroups(t, store, "nora", "farm").Pending)
		requireScopedMatchesWhole(t, store)
	})
}

// TestTurningAutoOffKeepsThePeopleItGaveTheRole holds the switch: people an
// automatic rule already applied to count as approved.
func TestTurningAutoOffKeepsThePeopleItGaveTheRole(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, pool, _ := signInFixture(t, e)
		root := subjectOf(t, "user:root")
		rule := createRule(t, store, SignInRule{IDPGroup: "farm", DeviceGroup: pool.ID, Role: RelViewer, Auto: true})

		syncGroups(t, store, "nora", "farm")
		require.NoError(t, store.SetSignInRuleAuto(t.Context(), root, rule.ID, false))

		require.Equal(t, SignInSync{}, syncGroups(t, store, "nora", "farm"))
		requireCan(t, store, "user:nora", ActionObserve, "p-one", true)
		require.Equal(t, []string{rule.ID}, syncGroups(t, store, "otto", "farm").Pending)
	})
}

// TestTheCatchAllGivesWayToARule holds the default: a person no rule matches
// gets the catch-all role, and loses it once a rule matches them.
func TestTheCatchAllGivesWayToARule(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, pool, lab := signInFixture(t, e)
		createRule(t, store, SignInRule{DeviceGroup: pool.ID, Role: RelViewer, Auto: true})
		createRule(t, store, SignInRule{IDPGroup: "lab", DeviceGroup: lab.ID, Role: RelOperator, Auto: true})

		syncGroups(t, store, "nora")
		requireCan(t, store, "user:nora", ActionObserve, "p-one", true)

		out := syncGroups(t, store, "nora", "lab")
		require.Equal(t, []Tuple{onGroup(t, pool.ID, "viewer", "user:nora")}, out.Removed)
		requireCan(t, store, "user:nora", ActionObserve, "p-one", false)
		requireCan(t, store, "user:nora", ActionOperate, "p-two", true)
	})
}

// TestAnAdminRuleGivesTheOrgAdminRole holds the one rule that is not on a
// printer group.
func TestAnAdminRuleGivesTheOrgAdminRole(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, pool, _ := signInFixture(t, e)
		rule := createRule(t, store, SignInRule{IDPGroup: "admins", DeviceGroup: pool.ID, Role: RelAdmin, Auto: true})
		require.Empty(t, rule.DeviceGroup, "an admin rule kept a printer group")

		syncGroups(t, store, "nora", "admins")
		requireCan(t, store, "user:nora", ActionAdminister, "p-three", true)

		syncGroups(t, store, "nora")
		requireCan(t, store, "user:nora", ActionObserve, "p-three", false)
	})
}

// TestDeletingARuleOrItsGroupTakesBackWhatItGave holds the cleanup, and keeps a
// printer's owner out of it.
func TestDeletingARuleOrItsGroupTakesBackWhatItGave(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, pool, lab := signInFixture(t, e)
		root := subjectOf(t, "user:root")
		require.NoError(t, store.Write(t.Context(), mustTuple(t, "device:p-one#owner@user:nora")))

		farm := createRule(t, store, SignInRule{IDPGroup: "farm", DeviceGroup: pool.ID, Role: RelOperator, Auto: true})
		createRule(t, store, SignInRule{IDPGroup: "lab", DeviceGroup: lab.ID, Role: RelOperator, Auto: true})
		syncGroups(t, store, "nora", "farm", "lab")

		require.NoError(t, store.DeleteSignInRule(t.Context(), root, farm.ID))
		requireCan(t, store, "user:nora", ActionOperate, "p-one", true) // as the owner

		require.NoError(t, store.DeleteDeviceGroup(t.Context(), root, lab.ID))
		requireCan(t, store, "user:nora", ActionObserve, "p-two", false)

		rules, _, err := store.SignInRules(t.Context(), root)
		require.NoError(t, err)
		require.Empty(t, rules)
		require.Equal(t, SignInSync{}, syncGroups(t, store, "nora", "farm", "lab"))
		requireScopedMatchesWhole(t, store)
	})
}

// TestOnlyTheOrgAdminWritesSignInRules holds the rules to the org admin, and to
// a role and a printer group that exist.
func TestOnlyTheOrgAdminWritesSignInRules(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, pool, _ := signInFixture(t, e)
		olga := subjectOf(t, "user:olga")

		_, err := store.CreateSignInRule(t.Context(), olga,
			SignInRule{IDPGroup: "farm", DeviceGroup: pool.ID, Role: RelViewer})
		requireCode(t, err, CodeAccessDenied())

		_, _, err = store.SignInRules(t.Context(), olga)
		requireCode(t, err, CodeAccessDenied())

		_, err = store.CreateSignInRule(t.Context(), subjectOf(t, "user:root"),
			SignInRule{IDPGroup: "farm", DeviceGroup: pool.ID, Role: RelOwner})
		require.Error(t, err)

		_, err = store.CreateSignInRule(t.Context(), subjectOf(t, "user:root"),
			SignInRule{IDPGroup: "farm", DeviceGroup: "no-such-group", Role: RelViewer})
		requireCode(t, err, CodeAccessDenied())
	})
}
