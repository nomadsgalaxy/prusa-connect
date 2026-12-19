// Package ldapgroups reads a person's groups from an LDAP directory after the
// identity provider has signed them in. It never checks a password: the
// provider still answers who the person is, and the directory answers which
// groups they are in.
package ldapgroups

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// ErrLookup wraps every failure to read groups: the directory is unreachable,
// the bind is refused, a search fails or the filter finds more than one entry.
var ErrLookup = errors.New("read the groups from the LDAP directory")

// ErrNoName reports a sign-in that lacks the username or the address the user
// filter needs, so there is nothing to look the person up by.
var ErrNoName = errors.New("the sign-in carries no value for the LDAP user filter")

// Config is how to reach the directory and where a person and their groups are.
type Config struct {
	// URL is ldap://host:389 or ldaps://host:636.
	URL string
	// StartTLS upgrades an ldap:// connection to TLS before the bind.
	StartTLS bool
	// TLS is the client TLS for ldaps:// and StartTLS. Nil uses the system roots.
	TLS *tls.Config
	// BindDN and BindPassword are the service account that searches.
	BindDN       string
	BindPassword string
	// BaseDN is where people are searched.
	BaseDN string
	// UserFilter finds one person. {username} and {email} are replaced by the
	// escaped values from the sign-in.
	UserFilter string
	// GroupBaseDN and GroupFilter, when GroupFilter is set, find the groups by
	// a search, such as (member={dn}). {dn}, {username} and {email} are
	// replaced. Empty reads the memberOf attribute of the person's entry.
	GroupBaseDN string
	GroupFilter string
	// GroupNameAttribute is the attribute a found group is named by.
	GroupNameAttribute string
	// Timeout bounds the whole lookup: connect, bind and both searches.
	Timeout time.Duration
}

// Person is what the sign-in says about the person. Its values fill the filters.
type Person struct {
	Username string
	Email    string
}

// Source looks people's groups up in one directory.
type Source struct {
	config Config
}

// New returns a source for config.
func New(config Config) *Source { return &Source{config: config} }

// Groups is the person's groups in the directory. A person the user filter
// finds no entry for, or an entry in no group, answers none. Any other
// failure is an error, so the caller refuses the sign-in.
func (s *Source) Groups(ctx context.Context, person Person) ([]string, error) {
	filter := s.config.UserFilter
	if strings.Contains(filter, "{username}") && person.Username == "" ||
		strings.Contains(filter, "{email}") && person.Email == "" {
		return nil, ErrNoName
	}

	deadline := time.Now().Add(s.config.Timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}

	conn, err := s.dial(deadline)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLookup, err)
	}
	defer conn.Close()

	groups, err := s.lookup(conn, person)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLookup, err)
	}

	return groups, nil
}

func (s *Source) dial(deadline time.Time) (*ldap.Conn, error) {
	dialer := &net.Dialer{Deadline: deadline}

	conn, err := ldap.DialURL(s.config.URL, ldap.DialWithDialer(dialer), ldap.DialWithTLSConfig(s.tlsConfig()))
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", s.config.URL, err)
	}

	// go-ldap takes no context, so each request gets what is left of the budget.
	conn.SetTimeout(time.Until(deadline))

	if s.config.StartTLS {
		if err = conn.StartTLS(s.tlsConfig()); err != nil {
			_ = conn.Close()

			return nil, fmt.Errorf("start TLS: %w", err)
		}
	}

	if err = conn.Bind(s.config.BindDN, s.config.BindPassword); err != nil {
		_ = conn.Close()

		return nil, fmt.Errorf("bind as %s: %w", s.config.BindDN, err)
	}

	return conn, nil
}

func (s *Source) tlsConfig() *tls.Config {
	if s.config.TLS != nil {
		return s.config.TLS.Clone()
	}

	host := ""
	if parsed, err := url.Parse(s.config.URL); err == nil {
		host = parsed.Hostname()
	}

	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
}

// ambiguous is the size limit of the person search: two entries are enough to
// know the filter does not name one person.
const ambiguous = 2

func (s *Source) lookup(conn *ldap.Conn, person Person) ([]string, error) {
	memberOf := s.config.GroupFilter == ""

	attributes := []string{"dn"}
	if memberOf {
		attributes = []string{"memberOf"}
	}

	found, err := conn.Search(ldap.NewSearchRequest(
		s.config.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, ambiguous, 0, false,
		fill(s.config.UserFilter, person, ""), attributes, nil))
	if err != nil {
		return nil, fmt.Errorf("search for the person: %w", err)
	}

	switch len(found.Entries) {
	case 0:
		return []string{}, nil
	case 1:
	default:
		return nil, fmt.Errorf("the user filter finds %d entries, expected one", len(found.Entries))
	}

	entry := found.Entries[0]
	if memberOf {
		return groupNames(entry.GetAttributeValues("memberOf")), nil
	}

	groups, err := conn.Search(ldap.NewSearchRequest(
		s.config.GroupBaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		fill(s.config.GroupFilter, person, entry.DN), []string{s.config.GroupNameAttribute}, nil))
	if err != nil {
		return nil, fmt.Errorf("search for the groups: %w", err)
	}

	names := make([]string, 0, len(groups.Entries))
	for _, group := range groups.Entries {
		if name := strings.TrimSpace(group.GetAttributeValue(s.config.GroupNameAttribute)); name != "" {
			names = append(names, name)
		}
	}

	return names, nil
}

// groupNames names each group by the value of the first part of its DN, so
// cn=farm-operators,ou=groups,dc=example,dc=com is farm-operators, the same
// name an issuer such as Dex sends for that group.
func groupNames(dns []string) []string {
	names := make([]string, 0, len(dns))

	for _, dn := range dns {
		parsed, err := ldap.ParseDN(dn)
		if err != nil || len(parsed.RDNs) == 0 || len(parsed.RDNs[0].Attributes) == 0 {
			continue
		}

		if name := strings.TrimSpace(parsed.RDNs[0].Attributes[0].Value); name != "" {
			names = append(names, name)
		}
	}

	return names
}

// fill puts the escaped sign-in values into a filter, so a username can never
// change the filter's meaning.
func fill(filter string, person Person, dn string) string {
	return strings.NewReplacer(
		"{username}", ldap.EscapeFilter(person.Username),
		"{email}", ldap.EscapeFilter(person.Email),
		"{dn}", ldap.EscapeFilter(dn),
	).Replace(filter)
}
