package dbstore_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/platform/auth"
	"github.com/prusa3d/prusa-connect/internal/platform/auth/dbstore"
)

// A second sign-in replaces the name and the address and keeps the first one's
// time, on both engines.
func TestASignInIsRecordedUnderTheDerivedID(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		db := e.Open(t)

		store, err := dbstore.NewOIDCSubjects(db, e.Engine)
		require.NoError(t, err)

		first := time.Date(2026, time.October, 1, 8, 0, 0, 0, time.UTC)
		later := first.Add(48 * time.Hour)

		written := auth.OIDCSubject{
			Principal:   "oidc-wyj7c7bxbvgxunmhhus7ehtwaoxuz7r3",
			Issuer:      "http://127.0.0.1:58190/application/o/prusa-connect",
			Subject:     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			DisplayName: "Ada Admin",
			Email:       "ada@example.com",
			FirstSeen:   first,
			LastSeen:    first,
		}
		require.NoError(t, store.Record(t.Context(), written))

		again := written
		again.DisplayName = "Ada Lovelace"
		again.Email = ""
		again.FirstSeen = later
		again.LastSeen = later
		require.NoError(t, store.Record(t.Context(), again))

		reopened, err := dbstore.NewOIDCSubjects(db, e.Engine)
		require.NoError(t, err)

		read, err := reopened.Get(t.Context(), written.Principal)
		require.NoError(t, err)

		want := again
		want.FirstSeen = first
		require.Equal(t, want, read)

		_, err = reopened.Get(t.Context(), "nobody")
		require.ErrorIs(t, err, auth.ErrNoOIDCSubject)
	})
}

func TestARecordWithoutItsKeysIsRefused(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, err := dbstore.NewOIDCSubjects(e.Open(t), e.Engine)
		require.NoError(t, err)

		now := time.Date(2026, time.October, 1, 8, 0, 0, 0, time.UTC)

		require.Error(t, store.Record(t.Context(), auth.OIDCSubject{Issuer: "https://i", Subject: "s",
			FirstSeen: now, LastSeen: now}))
		require.Error(t, store.Record(t.Context(), auth.OIDCSubject{Principal: "p", Subject: "s",
			FirstSeen: now, LastSeen: now}))
	})
}

// Everybody who signed in is listed, first sign-in first, so a page of people
// on an issuer deployment has rows to draw.
func TestEverySignedInPersonIsListed(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, err := dbstore.NewOIDCSubjects(e.Open(t), e.Engine)
		require.NoError(t, err)

		none, err := store.List(t.Context(), "https://i")
		require.NoError(t, err)
		require.NotNil(t, none, "an empty listing is an empty list, not nil")
		require.Empty(t, none)

		first := time.Date(2026, time.October, 1, 8, 0, 0, 0, time.UTC)
		grace := auth.OIDCSubject{
			Principal: "oidc-b", Issuer: "https://i", Subject: "grace",
			DisplayName: "Grace Hopper", Email: "grace@example.com",
			FirstSeen: first.Add(time.Hour), LastSeen: first.Add(time.Hour),
		}
		ada := auth.OIDCSubject{
			Principal: "oidc-a", Issuer: "https://i", Subject: "ada",
			DisplayName: "Ada Lovelace", Email: "ada@example.com",
			FirstSeen: first, LastSeen: first,
		}
		require.NoError(t, store.Record(t.Context(), grace))
		require.NoError(t, store.Record(t.Context(), ada))

		listed, err := store.List(t.Context(), "https://i")
		require.NoError(t, err)
		require.Equal(t, []auth.OIDCSubject{ada, grace}, listed)
	})
}

// A server that moved to another issuer lists only the people whose last
// sign-in was at the one it asks for. The issuer is compared as it was written.
func TestOnlyThePeopleOfOneIssuerAreListed(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, err := dbstore.NewOIDCSubjects(e.Open(t), e.Engine)
		require.NoError(t, err)

		seen := time.Date(2026, time.October, 1, 8, 0, 0, 0, time.UTC)
		before := auth.OIDCSubject{
			Principal: "oidc-a", Issuer: "https://old.example", Subject: "ada",
			FirstSeen: seen, LastSeen: seen,
		}
		now := auth.OIDCSubject{
			Principal: "oidc-b", Issuer: "https://new.example", Subject: "grace",
			FirstSeen: seen.Add(time.Hour), LastSeen: seen.Add(time.Hour),
		}
		require.NoError(t, store.Record(t.Context(), before))
		require.NoError(t, store.Record(t.Context(), now))

		listed, err := store.List(t.Context(), "https://new.example")
		require.NoError(t, err)
		require.Equal(t, []auth.OIDCSubject{now}, listed)

		listed, err = store.List(t.Context(), "https://old.example")
		require.NoError(t, err)
		require.Equal(t, []auth.OIDCSubject{before}, listed)

		listed, err = store.List(t.Context(), "https://new.example/")
		require.NoError(t, err)
		require.Empty(t, listed, "the store does not normalise; its caller does")
	})
}

// A name an administrator sets is what a read answers, a sign-in doesn't undo
// it, and clearing it goes back to what the provider last said.
func TestASetNameOutlastsTheNextSignIn(t *testing.T) {
	t.Parallel()

	forEachEngine(t, func(t *testing.T, e engine) {
		store, err := dbstore.NewOIDCSubjects(e.Open(t), e.Engine)
		require.NoError(t, err)

		seen := time.Date(2026, time.December, 12, 1, 0, 0, 0, time.UTC)
		person := auth.OIDCSubject{
			Principal: "oidc-7mbaxj7egpajptni23vcf6asjmv56h7e", Issuer: "https://farm.example/dex",
			Subject: "shared", DisplayName: "Hive76Music", FirstSeen: seen, LastSeen: seen,
		}
		require.NoError(t, store.Record(t.Context(), person))
		require.NoError(t, store.SetDisplayName(t.Context(), person.Principal, "Shared Workstation"))

		person.LastSeen = seen.Add(time.Hour)
		require.NoError(t, store.Record(t.Context(), person))

		read, err := store.Get(t.Context(), person.Principal)
		require.NoError(t, err)
		require.Equal(t, "Shared Workstation", read.DisplayName)

		listed, err := store.List(t.Context(), person.Issuer)
		require.NoError(t, err)
		require.Len(t, listed, 1)
		require.Equal(t, "Shared Workstation", listed[0].DisplayName)

		require.NoError(t, store.SetDisplayName(t.Context(), person.Principal, ""))
		read, err = store.Get(t.Context(), person.Principal)
		require.NoError(t, err)
		require.Equal(t, "Hive76Music", read.DisplayName)

		require.ErrorIs(t, store.SetDisplayName(t.Context(), "nobody", "x"), auth.ErrNoOIDCSubject)
	})
}
