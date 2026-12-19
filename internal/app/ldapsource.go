package app

import (
	"cmp"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/prusa3d/prusa-connect/internal/app/config"
	"github.com/prusa3d/prusa-connect/internal/platform/auth/ldapgroups"
)

// ldapSource is the directory sign-ins read groups from, nil when none is set.
// The password file and the authorities are read once, at start.
func ldapSource(dir config.LDAP) (*ldapgroups.Source, error) {
	if !dir.Enabled() {
		return nil, nil //nolint:nilnil // no directory is not an error
	}

	password := dir.BindPassword
	if dir.BindPasswordFile != "" {
		raw, err := os.ReadFile(dir.BindPasswordFile)
		if err != nil {
			return nil, fmt.Errorf("read core.auth.ldap.bind_password_file: %w", err)
		}

		password = strings.TrimRight(string(raw), "\r\n")
	}

	var tlsConfig *tls.Config

	if dir.CAFile != "" {
		pem, err := os.ReadFile(dir.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read core.auth.ldap.ca_file: %w", err)
		}

		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("core.auth.ldap.ca_file %s holds no PEM certificate", dir.CAFile)
		}

		parsed, err := url.Parse(dir.URL)
		if err != nil {
			return nil, fmt.Errorf("parse core.auth.ldap.url: %w", err)
		}

		tlsConfig = &tls.Config{RootCAs: roots, ServerName: parsed.Hostname(), MinVersion: tls.VersionTLS12}
	}

	return ldapgroups.New(ldapgroups.Config{
		URL:                dir.URL,
		StartTLS:           dir.StartTLS,
		TLS:                tlsConfig,
		BindDN:             dir.BindDN,
		BindPassword:       password,
		BaseDN:             dir.BaseDN,
		UserFilter:         dir.UserFilter,
		GroupBaseDN:        cmp.Or(dir.GroupBaseDN, dir.BaseDN),
		GroupFilter:        dir.GroupFilter,
		GroupNameAttribute: dir.GroupNameAttribute,
		IDAttribute:        dir.IDAttribute,
		Timeout:            dir.Timeout,
	}), nil
}

// groupsFromLDAP says whether sign-ins also read groups from a directory:
// behind an issuer, or when the directory is the login.
func groupsFromLDAP(auth config.Auth) bool {
	return auth.LDAP.Enabled() && (auth.Enabled() || auth.LDAPLogin())
}
