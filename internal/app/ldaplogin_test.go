package app

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
)

// These tests sign in against the directory in docker/ldap-fixture, through
// the running server and its login route, so the login guard is the one that
// ships. They skip when the directory is not there:
//
//	docker compose -f docker-compose.local.yml up -d --wait ldap-fixture
const (
	// ldapPersonPassword is what alice and bob bind with in the fixture.
	ldapPersonPassword = "person-password"
	// ldapLoginRefused is the one refusal every failed login gives.
	ldapLoginRefused = "core.auth/LOGIN_REFUSED"
)

// ldapFixture is the fixture's plain LDAP address, or a skip.
func ldapFixture(t *testing.T) string {
	t.Helper()

	addr := "127.0.0.1:50389"
	if set := os.Getenv("LDAP_FIXTURE_ADDR"); set != "" {
		addr = set
	}

	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Skipf("no LDAP fixture at %s (%v); start docker/ldap-fixture", addr, err)
	}

	_ = conn.Close()

	return addr
}

// ldapLoginConfig is a core whose login is the fixture directory, with alice
// as the administrator.
func ldapLoginConfig(t *testing.T, dir, addr string) string {
	t.Helper()

	secret := filepath.Join(dir, "ldap-bind")
	write(t, secret, "fixture-bind\n")

	return lines(
		"core:",
		"  log:",
		"    level: error",
		"  principal: alice",
		"  authz:",
		"    database: '"+slashed(filepath.Join(dir, "authz.db"))+"'",
		"  overlay: '"+slashed(filepath.Join(dir, "resources.json"))+"'",
		"  auth:",
		"    provider_name: Fixture",
		"    ldap:",
		"      login: true",
		"      url: ldap://"+addr,
		"      bind_dn: cn=lookup,cn=people,dc=fixture,dc=test",
		"      bind_password_file: '"+slashed(secret)+"'",
		"      base_dn: dc=fixture,dc=test",
		"      user_filter: (|(cn={username})(mail={email}))",
	)
}

func ldapLogin(t *testing.T, running *process, username, password string) headed {
	t.Helper()

	body, err := json.Marshal(map[string]string{"username": username, "password": password})
	require.NoError(t, err)

	return send(t, running, http.MethodPost, "/api/v1/auth/login", string(body), nil)
}

func cookieOf(t *testing.T, opened headed) map[string]string {
	t.Helper()

	require.Equal(t, http.StatusOK, opened.status, opened.body)

	raw := opened.header.Get("Set-Cookie")
	require.NotEmpty(t, raw, "the login set no cookie")

	return map[string]string{"Cookie": strings.SplitN(raw, ";", 2)[0]}
}

// TestADirectoryLoginSignsInAndRefusesInOneVoice holds the login end to end:
// the server says it takes a directory password, a good password opens a
// session for the person the directory names, signing in by address reaches
// the same person, and a wrong password, an unknown name and an empty
// password are all refused without saying which.
func TestADirectoryLoginSignsInAndRefusesInOneVoice(t *testing.T) {
	t.Parallel()

	addr := ldapFixture(t)
	dir := t.TempDir()
	running := startPending(t, dir, ldapLoginConfig(t, dir, addr))

	info := send(t, running, http.MethodGet, "/api/v1/auth/info", "", nil)
	require.Equal(t, http.StatusOK, info.status, info.body)

	var served httpapi.AuthInfo

	require.NoError(t, json.Unmarshal([]byte(info.body), &served))
	require.Equal(t, httpapi.AuthInfo{Provider: "ldap", ProviderName: "Fixture", Credentials: true}, served)

	alice := cookieOf(t, ldapLogin(t, running, "alice", ldapPersonPassword))

	who := send(t, running, http.MethodGet, "/api/v1/principal", "", alice)
	require.Equal(t, http.StatusOK, who.status, who.body)
	require.Contains(t, who.body, `"principal":"user:alice"`, "the session is not alice's")

	// The address finds the same entry, so it is the same person.
	again := cookieOf(t, ldapLogin(t, running, "alice@fixture.test", ldapPersonPassword))
	who = send(t, running, http.MethodGet, "/api/v1/principal", "", again)
	require.Contains(t, who.body, `"principal":"user:alice"`)

	wrong := ldapLogin(t, running, "alice", "not-the-password")
	unknown := ldapLogin(t, running, "nobody", ldapPersonPassword)

	for name, refused := range map[string]headed{"wrong password": wrong, "unknown user": unknown} {
		require.Equal(t, http.StatusUnauthorized, refused.status, "%s: %s", name, refused.body)
		require.Contains(t, refused.body, ldapLoginRefused, name)
		require.Empty(t, refused.header.Get("Set-Cookie"), "%s set a cookie", name)
	}

	require.Equal(t, withoutTrace(t, wrong.body), withoutTrace(t, unknown.body),
		"an unknown name reads differently from a wrong password")

	// The route refuses an empty password before the directory sees it, and
	// the directory code refuses it again (ldapgroups tests).
	empty := ldapLogin(t, running, "alice", "")
	require.NotEqual(t, http.StatusOK, empty.status, empty.body)
	require.Empty(t, empty.header.Get("Set-Cookie"))
}

// withoutTrace is a refusal body without the trace id every request has.
func withoutTrace(t *testing.T, body string) map[string]any {
	t.Helper()

	var decoded map[string]any

	require.NoError(t, json.Unmarshal([]byte(body), &decoded))
	delete(decoded, "trace_id")

	return decoded
}

// TestADirectoryLoginCreatesThePersonAndAppliesTheGroupRules holds what a
// first sign-in does: the person is listed after it, and the sign-in group
// rules read the directory's groups.
func TestADirectoryLoginCreatesThePersonAndAppliesTheGroupRules(t *testing.T) {
	t.Parallel()

	addr := ldapFixture(t)
	dir := t.TempDir()
	running := startPending(t, dir, ldapLoginConfig(t, dir, addr))

	alice := cookieOf(t, ldapLogin(t, running, "alice", ldapPersonPassword))
	bob := cookieOf(t, ldapLogin(t, running, "bob", ldapPersonPassword))

	listed := send(t, running, http.MethodGet, "/api/v1/auth/accounts", "", alice)
	require.Equal(t, http.StatusOK, listed.status, listed.body)
	require.Contains(t, listed.body, `"username":"bob@fixture.test"`, "bob's first sign-in made no account")

	denied := send(t, running, http.MethodGet, "/api/v1/auth/accounts", "", bob)
	require.Equal(t, http.StatusForbidden, denied.status, "bob is an admin before any rule: %s", denied.body)

	rules := send(t, running, http.MethodGet, "/api/v1/sign-in-rules", "", alice)
	require.Equal(t, http.StatusOK, rules.status, rules.body)
	require.Contains(t, rules.body, `"groups_from_ldap":true`, "the rules page would say sign-ins read no groups")

	made := send(t, running, http.MethodPost, "/api/v1/sign-in-rules",
		`{"idp_group":"people","role":"admin","auto":true}`, alice)
	require.Equal(t, http.StatusCreated, made.status, made.body)

	bob = cookieOf(t, ldapLogin(t, running, "bob", ldapPersonPassword))

	allowed := send(t, running, http.MethodGet, "/api/v1/auth/accounts", "", bob)
	require.Equal(t, http.StatusOK, allowed.status, "the people group did not make bob an admin: %s", allowed.body)
}

// TestGuessingAtADirectoryLoginIsHeldAndThenRefused holds the login guard over
// the directory: once an account has used its free attempts, the next one is
// held, and a burst from one address is refused with Retry-After before it
// reaches the directory. The real password still gets in once its turn comes.
func TestGuessingAtADirectoryLoginIsHeldAndThenRefused(t *testing.T) {
	t.Parallel()

	addr := ldapFixture(t)
	dir := t.TempDir()
	running := startPending(t, dir, ldapLoginConfig(t, dir, addr))

	for range 3 {
		require.Equal(t, http.StatusUnauthorized, ldapLogin(t, running, "bob", "guess").status)
	}

	started := time.Now()
	require.Equal(t, http.StatusUnauthorized, ldapLogin(t, running, "bob", "guess").status)
	require.GreaterOrEqual(t, time.Since(started), 200*time.Millisecond,
		"the fourth guess at one account was not held")

	const burst = 24

	var (
		mu       sync.Mutex
		statuses = map[int]int{}
		retry    string
		group    sync.WaitGroup
	)

	for range burst {
		group.Go(func() {
			got := ldapLogin(t, running, "bob", "guess")

			mu.Lock()
			defer mu.Unlock()

			statuses[got.status]++
			if got.status == http.StatusTooManyRequests {
				retry = got.header.Get("Retry-After")
			}
		})
	}

	group.Wait()

	require.Zero(t, statuses[http.StatusOK], "a guess got in")
	require.Positive(t, statuses[http.StatusTooManyRequests],
		"a burst from one address was never refused: %v", statuses)
	require.NotEmpty(t, retry, "the refusal named no Retry-After")

	// The guard holds and never locks the owner out: once the address queue
	// drains, the right password is let in.
	deadline := time.Now().Add(30 * time.Second)

	for {
		got := ldapLogin(t, running, "bob", ldapPersonPassword)
		if got.status == http.StatusOK {
			break
		}

		require.Equal(t, http.StatusTooManyRequests, got.status, got.body)
		require.True(t, time.Now().Before(deadline), "the owner was still refused after the queue drained")
		time.Sleep(time.Second)
	}
}
