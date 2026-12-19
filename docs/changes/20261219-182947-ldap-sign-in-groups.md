### Added
- Sign-in groups can come from an LDAP directory: set `core.auth.ldap`, and every sign-in at your identity provider also reads the person's groups there. They come from `memberOf` or a group search, over LDAPS or StartTLS, and the same sign-in group rules apply to them. See [Groups from LDAP](../src/content/docs/reference/api/sign-in-rules.md#groups-from-ldap).
