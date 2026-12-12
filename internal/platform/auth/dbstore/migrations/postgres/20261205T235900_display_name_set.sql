-- A name an administrator gives a person who signs in through the provider.
-- A sign-in rewrites display_name from the ID token, so a name set here is kept
-- apart and read in its place. Empty keeps what the provider says.
ALTER TABLE auth_oidc_subject ADD COLUMN display_name_set TEXT NOT NULL DEFAULT '';
