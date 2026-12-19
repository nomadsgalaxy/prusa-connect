package ldapgroups

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"
	"github.com/stretchr/testify/require"
)

// These tests run against the directory in docker/ldap-fixture. glauth names
// a person by cn and lists a group's members in memberUid.
//
//	docker compose -f docker-compose.local.yml up -d --wait ldap-fixture
//
// LDAP_FIXTURE_ADDR and LDAPS_FIXTURE_ADDR move it from 127.0.0.1:50389 and
// 127.0.0.1:50636. A test skips when the directory is not there.
const (
	baseDN       = "dc=fixture,dc=test"
	bindDN       = "cn=lookup,cn=people,dc=fixture,dc=test"
	bindPassword = "fixture-bind"
)

func address(t *testing.T, env, fallback string) string {
	t.Helper()

	addr := fallback
	if set := os.Getenv(env); set != "" {
		addr = set
	}

	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Skipf("no LDAP fixture at %s (%v); start docker/ldap-fixture", addr, err)
	}

	_ = conn.Close()

	return addr
}

func plainURL(t *testing.T) string {
	t.Helper()

	return "ldap://" + address(t, "LDAP_FIXTURE_ADDR", "127.0.0.1:50389")
}

func tlsAddr(t *testing.T) string {
	t.Helper()

	return address(t, "LDAPS_FIXTURE_ADDR", "127.0.0.1:50636")
}

// fixtureRoots trusts the certificate the fixture made when its image was
// built. The fixture keeps no key in the tree, so the test reads the
// certificate off the wire once and then checks every connection against it.
func fixtureRoots(t *testing.T) *tls.Config {
	t.Helper()

	conn, err := tls.Dial("tcp", tlsAddr(t), &tls.Config{InsecureSkipVerify: true})
	require.NoError(t, err)

	defer conn.Close()

	roots := x509.NewCertPool()
	roots.AddCert(conn.ConnectionState().PeerCertificates[0])

	return &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS12}
}

func memberOf(url string) Config {
	return Config{
		URL:          url,
		BindDN:       bindDN,
		BindPassword: bindPassword,
		BaseDN:       baseDN,
		UserFilter:   "(cn={username})",
		Timeout:      5 * time.Second,
	}
}

func TestMemberOfNamesEachGroupByItsCommonName(t *testing.T) {
	t.Parallel()

	source := New(memberOf(plainURL(t)))

	groups, err := source.Groups(t.Context(), Person{Username: "alice"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"farm-operators", "lab"}, groups)
}

func TestTheUserFilterCanFindAPersonByEmail(t *testing.T) {
	t.Parallel()

	config := memberOf(plainURL(t))
	config.UserFilter = "(mail={email})"

	groups, err := New(config).Groups(t.Context(), Person{Email: "bob@fixture.test"})
	require.NoError(t, err)
	require.Equal(t, []string{"people"}, groups)
}

func TestAGroupSearchFindsTheGroupsByTheirMembers(t *testing.T) {
	t.Parallel()

	config := memberOf(plainURL(t))
	config.GroupBaseDN = baseDN
	config.GroupFilter = "(memberUid={username})"
	config.GroupNameAttribute = "cn"

	groups, err := New(config).Groups(t.Context(), Person{Username: "alice"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"farm-operators", "lab"}, groups)
}

// TestAPersonTheDirectoryDoesNotKnowIsInNoGroup holds the empty result: the
// sign-in goes on, and the sync takes back every role a rule gave.
func TestAPersonTheDirectoryDoesNotKnowIsInNoGroup(t *testing.T) {
	t.Parallel()

	groups, err := New(memberOf(plainURL(t))).Groups(t.Context(), Person{Username: "nobody"})
	require.NoError(t, err)
	require.NotNil(t, groups, "no entry must read as no groups, not as no answer")
	require.Empty(t, groups)
}

// TestAUsernameCannotWidenTheFilter: a name of *)(cn=* would match every
// person if it went into the filter as written. glauth reads an escaped * as a
// wildcard all the same, so this is checked on the filter, not the fixture.
func TestAUsernameCannotWidenTheFilter(t *testing.T) {
	t.Parallel()

	require.Equal(t, `(&(cn=\2a\29\28cn=\2a)(member=cn=a\5c,b))`,
		fill("(&(cn={username})(member={dn}))", Person{Username: "*)(cn=*"}, `cn=a\,b`))
}

func TestASignInWithNothingToLookUpIsRefused(t *testing.T) {
	t.Parallel()

	_, err := New(memberOf("ldap://127.0.0.1:1")).Groups(t.Context(), Person{Email: "alice@fixture.test"})
	require.ErrorIs(t, err, ErrNoName)
}

func TestABadBindPasswordIsAnError(t *testing.T) {
	t.Parallel()

	config := memberOf(plainURL(t))
	config.BindPassword = "wrong"

	_, err := New(config).Groups(t.Context(), Person{Username: "alice"})
	require.ErrorIs(t, err, ErrLookup)
	require.True(t, ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials),
		"expected invalid credentials, got %v", err)
}

func TestAnUnreachableDirectoryIsAnError(t *testing.T) {
	t.Parallel()

	// A port nothing listens on refuses the connection at once.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	closed := listener.Addr().String()
	require.NoError(t, listener.Close())

	_, err = New(memberOf("ldap://"+closed)).Groups(t.Context(), Person{Username: "alice"})
	require.ErrorIs(t, err, ErrLookup)
}

// TestADirectoryThatNeverAnswersTimesOut: a server that takes the connection
// and says nothing must not hold the sign-in past the timeout.
func TestADirectoryThatNeverAnswersTimesOut(t *testing.T) {
	t.Parallel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}

			t.Cleanup(func() { _ = conn.Close() })
		}
	}()

	config := memberOf("ldap://" + listener.Addr().String())
	config.Timeout = 300 * time.Millisecond

	started := time.Now()
	_, err = New(config).Groups(context.Background(), Person{Username: "alice"})
	require.ErrorIs(t, err, ErrLookup)
	require.Less(t, time.Since(started), 3*time.Second, "the lookup outlived its timeout")
}

func TestLDAPSChecksTheCertificate(t *testing.T) {
	t.Parallel()

	config := memberOf("ldaps://" + tlsAddr(t))
	config.TLS = fixtureRoots(t)

	groups, err := New(config).Groups(t.Context(), Person{Username: "alice"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"farm-operators", "lab"}, groups)

	// The system roots do not know the fixture's certificate.
	config.TLS = nil

	_, err = New(config).Groups(t.Context(), Person{Username: "alice"})
	require.ErrorIs(t, err, ErrLookup)
}

func TestStartTLSUpgradesAPlainConnection(t *testing.T) {
	t.Parallel()

	config := memberOf(plainURL(t))
	config.StartTLS = true
	config.TLS = fixtureRoots(t)

	groups, err := New(config).Groups(t.Context(), Person{Username: "alice"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"farm-operators", "lab"}, groups)

	config.TLS = nil

	_, err = New(config).Groups(t.Context(), Person{Username: "alice"})
	require.ErrorIs(t, err, ErrLookup, "StartTLS went on against a certificate nobody trusts")
}

func TestGroupNamesSkipWhatIsNotADN(t *testing.T) {
	t.Parallel()

	require.Equal(t, []string{"farm-operators", "a,b"},
		groupNames([]string{"cn=farm-operators,ou=groups,dc=x", "not a dn", `cn=a\,b,dc=x`}))
}

// personPassword is what alice and bob bind with in the fixture.
const personPassword = "person-password"

func TestAGoodPasswordSignsInWithTheEntryAndItsGroups(t *testing.T) {
	t.Parallel()

	entry, err := New(memberOf(plainURL(t))).Authenticate(t.Context(), "alice", personPassword)
	require.NoError(t, err)
	require.Equal(t, "cn=alice,cn=farm-operators,ou=users,dc=fixture,dc=test", entry.DN)
	require.Equal(t, "alice@fixture.test", entry.Email)
	require.Equal(t, "alice", entry.Name)
	require.ElementsMatch(t, []string{"farm-operators", "lab"}, entry.Groups)
}

func TestAGroupSearchAlsoRunsForALogin(t *testing.T) {
	t.Parallel()

	config := memberOf(plainURL(t))
	config.GroupBaseDN = baseDN
	config.GroupFilter = "(memberUid={username})"
	config.GroupNameAttribute = "cn"

	entry, err := New(config).Authenticate(t.Context(), "alice", personPassword)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"farm-operators", "lab"}, entry.Groups)
}

// TestEveryRefusedLoginReadsTheSame holds the three refusals a caller must not
// tell apart: a wrong password, an unknown name and an empty password.
func TestEveryRefusedLoginReadsTheSame(t *testing.T) {
	t.Parallel()

	source := New(memberOf(plainURL(t)))

	for name, pair := range map[string][2]string{
		"wrong password": {"alice", "not-the-password"},
		"unknown user":   {"nobody", personPassword},
		"empty password": {"alice", ""},
		"empty username": {"", personPassword},
	} {
		_, err := source.Authenticate(t.Context(), pair[0], pair[1])
		require.ErrorIs(t, err, ErrInvalidCredentials, name)
		require.Equal(t, ErrInvalidCredentials.Error(), err.Error(), "%s gave a refusal of its own", name)
	}
}

// TestAnEmptyPasswordNeverReachesTheDirectory: a bind with a DN and no password
// is an anonymous bind many directories accept, so it is refused before a
// connection is opened. The URL here has nothing listening.
func TestAnEmptyPasswordNeverReachesTheDirectory(t *testing.T) {
	t.Parallel()

	_, err := New(memberOf("ldap://127.0.0.1:1")).Authenticate(t.Context(), "alice", "")
	require.ErrorIs(t, err, ErrInvalidCredentials)
	require.NotErrorIs(t, err, ErrLookup)
}

// TestADirectoryThatCannotBeReachedIsNotABadPassword keeps an outage out of the
// failure record: it is a lookup error, which the caller logs as one.
func TestADirectoryThatCannotBeReachedIsNotABadPassword(t *testing.T) {
	t.Parallel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	closed := listener.Addr().String()
	require.NoError(t, listener.Close())

	_, err = New(memberOf("ldap://"+closed)).Authenticate(t.Context(), "alice", personPassword)
	require.ErrorIs(t, err, ErrLookup)
	require.NotErrorIs(t, err, ErrInvalidCredentials)
}

func TestALoginOverLDAPSAndStartTLS(t *testing.T) {
	t.Parallel()

	ldaps := memberOf("ldaps://" + tlsAddr(t))
	ldaps.TLS = fixtureRoots(t)

	starttls := memberOf(plainURL(t))
	starttls.StartTLS = true
	starttls.TLS = fixtureRoots(t)

	for name, config := range map[string]Config{"ldaps": ldaps, "starttls": starttls} {
		entry, err := New(config).Authenticate(t.Context(), "alice", personPassword)
		require.NoError(t, err, name)
		require.ElementsMatch(t, []string{"farm-operators", "lab"}, entry.Groups, name)

		_, err = New(config).Authenticate(t.Context(), "alice", "not-the-password")
		require.ErrorIs(t, err, ErrInvalidCredentials, name)

		config.TLS = nil
		_, err = New(config).Authenticate(t.Context(), "alice", personPassword)
		require.ErrorIs(t, err, ErrLookup, "%s went on against a certificate nobody trusts", name)
	}
}

// TestALoginAnswersTheIDAttribute holds the id a renamed entry keeps: the
// value of the configured attribute, read with the entry.
func TestALoginAnswersTheIDAttribute(t *testing.T) {
	t.Parallel()

	config := memberOf(plainURL(t))
	config.IDAttribute = "uidNumber"

	entry, err := New(config).Authenticate(t.Context(), "alice", personPassword)
	require.NoError(t, err)
	require.Equal(t, "5002", entry.ID)

	config.IDAttribute = "noSuchAttribute"
	_, err = New(config).Authenticate(t.Context(), "alice", personPassword)
	require.ErrorIs(t, err, ErrLookup, "an entry without the id attribute must refuse the login")
}

func TestAnObjectGUIDIsWrittenTheWayActiveDirectoryWritesIt(t *testing.T) {
	t.Parallel()

	raw := []byte{
		0x33, 0x22, 0x11, 0x00, 0x55, 0x44, 0x77, 0x66,
		0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff,
	}
	require.Equal(t, "00112233-4455-6677-8899-aabbccddeeff", formatGUID(raw))
}
