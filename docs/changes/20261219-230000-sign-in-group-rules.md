### Added
- A sign-in group rule gives people in a group at your identity provider a role on a printer group, or admin of the org. Every sign-in adds and removes those roles, and never changes a role an admin gave. Set `core.auth.groups_claim`, and `core.auth.scopes` if your issuer needs a scope such as `groups`, then manage the rules at `/api/v1/sign-in-rules`.
