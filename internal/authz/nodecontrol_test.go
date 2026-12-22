package authz

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
)

const (
	alphaOperator = "device:p-alpha#operator@node:hq"
	betaOperator  = "device:p-beta#operator@node:hq"
	storageViewer = "resource_kind:storage#viewer@node:hq"
)

// heldTexts is every tuple of the graph that names node:hq.
func heldTexts(t *testing.T, store *Store) []string {
	t.Helper()

	tuples, err := store.Tuples(t.Context())
	require.NoError(t, err)

	var out []string

	for _, tuple := range tupleTexts(tuples) {
		if tuple == alphaOperator || tuple == betaOperator || tuple == storageViewer {
			out = append(out, tuple)
		}
	}

	slices.Sort(out)

	return out
}

// Control from above writes operator on the printer and viewer on the storage
// together, and off keeps the storage viewer while another printer still lets
// the node in, whether or not the caller administers that printer.
func TestNodeControlKeepsTheStorageGrantWhileAnyPrinterNeedsIt(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedFixture(t, e)
		root, audit := subjectOf(t, "user:root"), subjectOf(t, "service_account:audit")
		node := subjectOf(t, "node:hq")

		require.NoError(t, store.SetNodeControl(t.Context(), root, "p-alpha", node, true))
		require.NoError(t, store.SetNodeControl(t.Context(), root, "p-beta", node, true))
		require.Equal(t, []string{alphaOperator, betaOperator, storageViewer}, heldTexts(t, store))

		// audit administers p-alpha alone, and cannot see the grant on p-beta.
		require.NoError(t, store.SetNodeControl(t.Context(), audit, "p-alpha", node, false))
		require.Equal(t, []string{betaOperator, storageViewer}, heldTexts(t, store),
			"the storage grant went while another printer still lets the node in")

		require.NoError(t, store.SetNodeControl(t.Context(), root, "p-beta", node, false))
		require.Empty(t, heldTexts(t, store), "the storage grant stayed with no printer left")
	})
}

// Only who administers the printer sets control from above, and only a node
// is given it.
func TestNodeControlIsRefusedToWhoDoesNotAdministerThePrinter(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedFixture(t, e)
		node := subjectOf(t, "node:hq")

		require.Error(t, store.SetNodeControl(t.Context(), subjectOf(t, "user:mallory"), "p-alpha", node, true))
		require.Error(t, store.SetNodeControl(t.Context(), subjectOf(t, "service_account:audit"), "p-beta", node, true))
		require.Error(t, store.SetNodeControl(t.Context(), subjectOf(t, "user:root"), "p-alpha",
			subjectOf(t, "user:mallory"), true), "a person was given control from above")
		require.Empty(t, heldTexts(t, store))
	})
}

// The storage grant reaches every storage of the server, so a printer's
// administrator who may not confer it may not turn the switch on. One who may
// not withdraw it still turns the switch off, and the storage grant stays.
func TestNodeControlDecidesTheStorageGrantAsTheGrantsDo(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedFixture(t, e)
		root, audit := subjectOf(t, "user:root"), subjectOf(t, "service_account:audit")
		node := subjectOf(t, "node:hq")

		// audit administers p-alpha and holds nothing on the storage kind.
		requireCode(t, store.SetNodeControl(t.Context(), audit, "p-alpha", node, true), accessDenied.Code())
		require.Empty(t, heldTexts(t, store), "the switch conferred what its caller could not")

		require.NoError(t, store.SetNodeControl(t.Context(), root, "p-alpha", node, true))
		require.NoError(t, store.SetNodeControl(t.Context(), audit, "p-alpha", node, false))
		require.Equal(t, []string{storageViewer}, heldTexts(t, store),
			"the switch withdrew what its caller could not")

		require.NoError(t, store.SetNodeControl(t.Context(), root, "p-alpha", node, false))
		require.Empty(t, heldTexts(t, store), "the storage grant stayed after its administrator turned the switch off")
	})
}

// A storage grant written directly is the same tuple the switch writes. A
// caller who does not outrank its writer cannot withdraw it by turning the
// switch off.
func TestNodeControlKeepsAStorageGrantItsCallerMayNotWithdraw(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedFixture(t, e)
		root, audit := subjectOf(t, "user:root"), subjectOf(t, "service_account:audit")
		node := subjectOf(t, "node:hq")

		_, err := store.WriteGrant(t.Context(), root, mustTuple(t, storageViewer))
		require.NoError(t, err)
		require.NoError(t, store.SetNodeControl(t.Context(), root, "p-alpha", node, true))

		// audit administers p-alpha and holds nothing on the storage kind.
		require.NoError(t, store.SetNodeControl(t.Context(), audit, "p-alpha", node, false))
		require.Equal(t, []string{storageViewer}, heldTexts(t, store),
			"the switch withdrew a grant its caller could not")
	})
}

// The host carries out a choice whose person can have lost their role since,
// so it asks no caller. It writes and withdraws the same grants as the switch.
func TestTheHostSetsNodeControlWithoutACaller(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedFixture(t, e)
		node := subjectOf(t, "node:hq")

		require.NoError(t, store.GrantNodeControl(t.Context(), "p-alpha", node))
		// A person switched this one on, and the host withdraws it all the same.
		require.NoError(t, store.SetNodeControl(t.Context(), subjectOf(t, "user:root"), "p-beta", node, true))
		require.Equal(t, []string{alphaOperator, betaOperator, storageViewer}, heldTexts(t, store))

		controlled, err := store.NodeControlled(t.Context(), node)
		require.NoError(t, err)
		require.Equal(t, []string{"p-alpha", "p-beta"}, controlled)

		require.NoError(t, store.WithdrawNodeControl(t.Context(), "p-beta", node))
		require.Equal(t, []string{alphaOperator, storageViewer}, heldTexts(t, store))

		require.NoError(t, store.WithdrawNodeControl(t.Context(), "p-alpha", node))
		require.Empty(t, heldTexts(t, store), "the storage grant stayed with no printer left")

		before := store.Epoch()
		require.NoError(t, store.WithdrawNodeControl(t.Context(), "p-alpha", node), "a second withdrawal is refused")
		require.Equal(t, before, store.Epoch())
	})
}

// A grant for a device that left the directory would wait there for the next
// device of that id. Only a node is given control from above.
func TestTheHostGrantsNoNodeControlToAStranger(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedFixture(t, e)

		require.Error(t, store.GrantNodeControl(t.Context(), "p-unknown", subjectOf(t, "node:hq")))
		require.Error(t, store.GrantNodeControl(t.Context(), "p-alpha", subjectOf(t, "user:mallory")))
		require.Error(t, store.WithdrawNodeControl(t.Context(), "p-alpha", subjectOf(t, "user:mallory")))
		require.Empty(t, heldTexts(t, store))
	})
}

// The host asks for every printer, and a camera is not one.
func TestDevicesOfKindReadsTheWholeDirectory(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store := seedFixture(t, e)
		before, err := store.DevicesOfKind(t.Context(), DeviceKindPrinter)
		require.NoError(t, err)
		require.Contains(t, before, "p-alpha")
		require.Contains(t, before, "p-beta")

		require.NoError(t, store.RegisterDevice(t.Context(),
			DeviceRow{ID: "c-door", Name: "c-door", Kind: ref.DeviceKindCamera}))

		after, err := store.DevicesOfKind(t.Context(), DeviceKindPrinter)
		require.NoError(t, err)
		require.Equal(t, before, after)

		cameras, err := store.DevicesOfKind(t.Context(), ref.DeviceKindCamera)
		require.NoError(t, err)
		require.Contains(t, cameras, "c-door")
	})
}

// A role on a printer group lets the node print on every printer in it, so off
// on the last printer granted directly keeps the storage viewer while such a
// role gives operator on some printer, and withdraws it otherwise.
func TestNodeControlKeepsTheStorageGrantWhileAGroupGivesOperator(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		grant string
		want  []string
	}{
		{name: "operator on a group", grant: "device_group:floor-two#operator@node:hq", want: []string{storageViewer}},
		{name: "manager on a group", grant: "device_group:floor-two#manager@node:hq", want: []string{storageViewer}},
		{name: "viewer on a group", grant: "device_group:floor-two#viewer@node:hq"},
		{name: "operator on a group with no printer", grant: "device_group:bare#operator@node:hq"},
		{name: "another node holds the group", grant: "device_group:floor-two#operator@node:site-b"},
		{name: "no group grant"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			forEachEngine(t, func(t *testing.T, e engine) {
				store := seedFixture(t, e)
				root, node := subjectOf(t, "user:root"), subjectOf(t, "node:hq")

				require.NoError(t, store.Write(t.Context(), mustTuple(t, "device_group:bare#org@org:acme")))

				if tc.grant != "" {
					_, err := store.WriteGrant(t.Context(), root, mustTuple(t, tc.grant))
					require.NoError(t, err)
				}

				require.NoError(t, store.SetNodeControl(t.Context(), root, "p-alpha", node, true))
				require.NoError(t, store.SetNodeControl(t.Context(), root, "p-alpha", node, false))
				require.Equal(t, tc.want, heldTexts(t, store))
				requireCan(t, store, "node:hq", ActionOperate, "p-gamma", tc.want != nil)
			})
		})
	}
}
