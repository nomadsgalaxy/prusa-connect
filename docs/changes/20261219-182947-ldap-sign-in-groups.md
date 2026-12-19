### Added
- Sign-in groups can come from an LDAP directory: set `core.auth.ldap` and every sign-in at your identity provider also reads the person's groups from the directory, by `memberOf` or a group search, over LDAPS or StartTLS, and applies the same sign-in group rules to them. See [Groups from LDAP](../src/content/docs/reference/api/sign-in-rules.md#groups-from-ldap).
