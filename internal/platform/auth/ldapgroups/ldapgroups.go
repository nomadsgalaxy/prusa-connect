// Package ldapgroups reads a person's groups from an LDAP directory. Groups
// does it for a person an identity provider signed in, and Authenticate checks
// a username and password against the directory first, for a server whose
// login is the directory itself.
package ldapgroups

import (
	"cmp"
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

// ErrInvalidCredentials refuses a login: an unknown username, a wrong
// password or an empty one, with nothing to tell them apart.
var ErrInvalidCredentials = errors.New("the directory refused the username and password")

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
	// IDAttribute, when set, is an attribute that never changes for a
	// person, such as entryUUID or objectGUID. A login answers its value as
	// Entry.ID, so a renamed entry stays the same person.
	IDAttribute string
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

	conn, err := s.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLookup, err)
	}
	defer conn.Close()

	entry, err := s.find(conn, person)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLookup, err)
	}

	if entry == nil {
		return []string{}, nil
	}

	groups, err := s.groupsOf(conn, entry, person)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLookup, err)
	}

	return groups, nil
}

// Entry is a person the directory signed in.
type Entry struct {
	// DN is their entry.
	DN string
	// ID is the value of Config.IDAttribute, and empty when none is set.
	ID string
	// Name and Email are read from displayName, else cn, and from mail.
	Name   string
	Email  string
	Groups []string
}

// Authenticate checks a username and password against the directory: a bind
// as the service account, a search for the one person the user filter names,
// a bind as that person with the password, and then their groups. An unknown
// username, a wrong password and an empty one are all ErrInvalidCredentials,
// so a caller cannot tell them apart. Every other failure is ErrLookup.
//
// The empty password is refused before anything is sent, because many
// directories take a bind with a DN and no password as an anonymous bind that
// succeeds (RFC 4513 section 5.1.2).
func (s *Source) Authenticate(ctx context.Context, username, password string) (Entry, error) {
	if username == "" || password == "" {
		return Entry{}, ErrInvalidCredentials
	}

	conn, err := s.dial(ctx)
	if err != nil {
		return Entry{}, fmt.Errorf("%w: %w", ErrLookup, err)
	}
	defer conn.Close()

	// The name a person types is their username or their address, as the
	// user filter decides.
	person := Person{Username: username, Email: username}

	entry, err := s.find(conn, person)
	if err != nil {
		return Entry{}, fmt.Errorf("%w: %w", ErrLookup, err)
	}

	if entry == nil {
		return Entry{}, ErrInvalidCredentials
	}

	if err = conn.Bind(entry.DN, password); err != nil {
		if ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidCredentials) {
			return Entry{}, ErrInvalidCredentials
		}

		return Entry{}, fmt.Errorf("%w: bind as the person: %w", ErrLookup, err)
	}

	// The groups are read as the service account, as Groups reads them, so a
	// directory that hides memberOf from its own users still answers.
	if err = s.bindService(conn); err != nil {
		return Entry{}, fmt.Errorf("%w: %w", ErrLookup, err)
	}

	groups, err := s.groupsOf(conn, entry, person)
	if err != nil {
		return Entry{}, fmt.Errorf("%w: %w", ErrLookup, err)
	}

	id, err := s.idOf(entry)
	if err != nil {
		return Entry{}, fmt.Errorf("%w: %w", ErrLookup, err)
	}

	return Entry{
		DN:     entry.DN,
		ID:     id,
		Name:   cmp.Or(entry.GetAttributeValue("displayName"), entry.GetAttributeValue("cn")),
		Email:  entry.GetAttributeValue("mail"),
		Groups: groups,
	}, nil
}

// dial connects within the timeout, or the caller's deadline when it is
// sooner, and binds as the service account.
func (s *Source) dial(ctx context.Context) (*ldap.Conn, error) {
	deadline := time.Now().Add(s.config.Timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}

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

	if err = s.bindService(conn); err != nil {
		_ = conn.Close()

		return nil, err
	}

	return conn, nil
}

// bindService binds as the service account. With no bind DN the connection
// stays anonymous.
func (s *Source) bindService(conn *ldap.Conn) error {
	if s.config.BindDN == "" {
		return nil
	}

	if err := conn.Bind(s.config.BindDN, s.config.BindPassword); err != nil {
		return fmt.Errorf("bind as %s: %w", s.config.BindDN, err)
	}

	return nil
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

// find is the one entry the user filter names, or nil when it names none.
func (s *Source) find(conn *ldap.Conn, person Person) (*ldap.Entry, error) {
	attributes := []string{"cn", "displayName", "mail"}
	if s.config.GroupFilter == "" {
		attributes = append(attributes, "memberOf")
	}

	if s.config.IDAttribute != "" {
		attributes = append(attributes, s.config.IDAttribute)
	}

	found, err := conn.Search(ldap.NewSearchRequest(
		s.config.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, ambiguous, 0, false,
		fill(s.config.UserFilter, person, ""), attributes, nil))
	if err != nil {
		return nil, fmt.Errorf("search for the person: %w", err)
	}

	switch len(found.Entries) {
	case 0:
		return nil, nil //nolint:nilnil // no entry is an answer, not an error
	case 1:
		return found.Entries[0], nil
	default:
		return nil, fmt.Errorf("the user filter finds %d entries, expected one", len(found.Entries))
	}
}

// idOf is the entry's value of the id attribute. An entry without one is an
// error rather than a fall back to the DN, because that would make the same
// person two people. objectGUID is binary, so it is written the way Active
// Directory writes a GUID.
func (s *Source) idOf(entry *ldap.Entry) (string, error) {
	if s.config.IDAttribute == "" {
		return "", nil
	}

	raw := entry.GetRawAttributeValue(s.config.IDAttribute)
	if len(raw) == 0 {
		return "", fmt.Errorf("%s has no %s", entry.DN, s.config.IDAttribute)
	}

	if strings.EqualFold(s.config.IDAttribute, "objectGUID") && len(raw) == guidBytes {
		return formatGUID(raw), nil
	}

	return string(raw), nil
}

// guidBytes is the length of an Active Directory objectGUID.
const guidBytes = 16

// formatGUID writes a 16-byte GUID as Active Directory shows it: the first
// three fields are little-endian.
func formatGUID(b []byte) string {
	return fmt.Sprintf("%02x%02x%02x%02x-%02x%02x-%02x%02x-%x-%x",
		b[3], b[2], b[1], b[0], b[5], b[4], b[7], b[6], b[8:10], b[10:16])
}

// groupsOf is the groups of an entry find returned: its memberOf, or what the
// group filter finds.
func (s *Source) groupsOf(conn *ldap.Conn, entry *ldap.Entry, person Person) ([]string, error) {
	if s.config.GroupFilter == "" {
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
