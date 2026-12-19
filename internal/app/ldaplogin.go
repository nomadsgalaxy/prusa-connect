package app

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"

	"github.com/prusa3d/prusa-connect/internal/app/config"
	"github.com/prusa3d/prusa-connect/internal/platform/auth"
	"github.com/prusa3d/prusa-connect/internal/platform/auth/dbstore"
	"github.com/prusa3d/prusa-connect/internal/platform/auth/ldapgroups"
	"github.com/prusa3d/prusa-connect/internal/platform/auth/oidc"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
)

// ldapProvider is what /api/v1/auth/info names on a deployment whose login is
// an LDAP directory. The login screen shows the username and password form for
// it, as it does for local accounts.
const ldapProvider = "ldap"

// buildLDAPIdentity is the deployment whose login is an LDAP directory: a
// username and password checked by a bind, and a session this server issues.
//
// The people are kept the way an issuer's are, in the store of people who
// signed in at a provider, keyed by the directory's address. So People lists
// them, a first sign-in creates them, and the sign-in group rules apply at
// every sign-in. Adding a person and setting a
// password belong to the directory and are refused here.
func buildLDAPIdentity(
	ctx context.Context, core config.Core, host hostStore, plane instanceReader, logger *slog.Logger,
) (identity, error) {
	directory, err := ldapSource(core.Auth.LDAP)
	if err != nil {
		return identity{}, err
	}

	store, err := openCredentials(ctx, host, logger)
	if err != nil {
		return identity{}, err
	}

	verifier := auth.NewVerifier(store, nil)

	pairings, err := openPairings(ctx, host, plane, logger)
	if err != nil {
		return identity{}, err
	}

	subjects, err := dbstore.NewOIDCSubjects(host.db, host.engine)
	if err != nil {
		return identity{}, fmt.Errorf("open the store of people signed in at the provider: %w", err)
	}

	// Nobody signs in with a local password any more, so what a local account
	// still holds ends, as it does when an issuer takes over the login.
	if err = endLocalCredentials(ctx, host, store, pairings, logger); err != nil {
		return identity{}, fmt.Errorf("end the credentials of the local accounts: %w", err)
	}

	apps, err := openAppPairings(host, store, verifier, logger)
	if err != nil {
		return identity{}, err
	}

	if core.Principal == config.DefaultPrincipal {
		logger.WarnContext(ctx, "core.principal is still the default, so nobody who signs in with a directory "+
			"password administers this server; set it to the administrator's id, the first part of their DN "+
			"such as alice for uid=alice,ou=people,dc=example,dc=com, or their core.auth.ldap.id_attribute "+
			"value, and restart",
			"principal", core.Principal, "url", core.Auth.LDAP.URL)
	}

	issuer := ldapIssuer(core.Auth.LDAP.URL)
	logger.InfoContext(ctx, "LDAP login ready", "url", core.Auth.LDAP.URL, "start_tls", core.Auth.LDAP.StartTLS,
		"administrator", principalID(core))

	accounts := ldapAccounts{
		info: httpapi.AuthInfo{
			Provider: ldapProvider, ProviderName: cmp.Or(core.Auth.ProviderName, "LDAP"), Credentials: true,
		},
		subjects:  subjects,
		issuer:    issuer,
		directory: directory,
		store:     store,
		now:       time.Now,
	}

	if host.graph != nil {
		accounts.sync = syncSignInGroups(host.graph, logger)
	}

	inner := bearerPrincipals(verifier, pairings, plane, logger)

	return identity{
		principals:    credentialPrincipals{inner: inner},
		sessions:      localSessions{verifier: verifier},
		accounts:      accounts,
		profiles:      oidcProfiles{store: subjects},
		credentials:   apiCredentials{store: store, verifier: verifier, now: time.Now, resolve: inner.Resolve},
		pairings:      subjectPairings{store: pairings, generations: store.Generation, now: time.Now},
		appPairings:   apps,
		expired:       store,
		secureCookies: core.SecureCookies(),
	}, nil
}

// ldapAccounts is the account surface of a deployment whose login is an LDAP
// directory: oidcAccounts for the people, and a password login.
type ldapAccounts struct {
	oidcAccounts

	directory *ldapgroups.Source
	store     auth.Store
	// sync applies the sign-in group rules, nil on a host with no
	// authorization graph.
	sync func(ctx context.Context, principal string, groups []string) error
	now  func() time.Time
}

var _ httpapi.Accounts = ldapAccounts{}

// Login checks the username and password against the directory and issues a
// session. Every refusal is the one login refusal: an unknown name, a wrong or
// empty password and a directory that cannot be reached read the same to the
// caller. The cause reaches the log line the transport writes, and the
// password reaches nothing.
func (a ldapAccounts) Login(ctx context.Context, username, password string) (httpapi.Session, error) {
	entry, err := a.directory.Authenticate(ctx, strings.TrimSpace(username), password)
	if err != nil {
		return httpapi.Session{}, auth.Refuse(err)
	}

	subject := cmp.Or(strings.ToLower(entry.ID), ldapSubject(entry.DN))
	if err = oidc.CheckSubject(subject); err != nil {
		return httpapi.Session{}, auth.Refuse(fmt.Errorf("the directory entry %s: %w", entry.DN, err))
	}

	principal := oidc.PrincipalID(a.issuer, subject)
	now := a.now()

	err = a.subjects.Record(ctx, auth.OIDCSubject{
		Principal:   principal,
		Issuer:      a.issuer,
		Subject:     subject,
		DisplayName: entry.Name,
		Email:       entry.Email,
		FirstSeen:   now,
		LastSeen:    now,
	})
	if err != nil {
		return httpapi.Session{}, auth.Refuse(err)
	}

	if a.sync != nil {
		if err = a.sync(ctx, principal, entry.Groups); err != nil {
			return httpapi.Session{}, auth.Refuse(err)
		}
	}

	token, cred, err := auth.Issue(ctx, a.store, principal, auth.KindSession, now)
	if err != nil {
		return httpapi.Session{}, auth.Refuse(err)
	}

	return httpapi.Session{Token: string(token), ExpiresAt: cred.ExpiresAt}, nil
}

// ldapIssuer is the directory as the people store records it: the configured
// URL without a trailing slash.
func ldapIssuer(url string) string { return strings.TrimRight(url, "/") }

// ldapSubject is a person's subject in the directory: the value of the first
// part of their DN, in lowercase, so uid=Alice,ou=people,dc=example,dc=com is
// alice. It is the same whichever name the person typed, their username or
// their address, and core.principal names the administrator by it.
//
// A person whose DN changes becomes a new person, so a directory that renames
// people sets core.auth.ldap.id_attribute, and Login reads that instead.
func ldapSubject(dn string) string {
	parsed, err := ldap.ParseDN(dn)
	if err != nil || len(parsed.RDNs) == 0 || len(parsed.RDNs[0].Attributes) == 0 {
		return strings.ToLower(dn)
	}

	return strings.ToLower(parsed.RDNs[0].Attributes[0].Value)
}

// ldapPrincipalID is the user id core.principal names on a deployment whose
// login is a directory.
func ldapPrincipalID(url, principal string) string {
	return oidc.PrincipalID(ldapIssuer(url), strings.ToLower(principal))
}
