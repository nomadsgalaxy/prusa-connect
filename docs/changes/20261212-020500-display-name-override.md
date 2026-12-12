### Added
- An administrator can give a person a name that their sign-ins don't replace: `PUT /api/v1/auth/accounts/{account}/display-name`. It is for a person who signs in through the identity provider, such as a shared account at a workstation, and an empty name goes back to the provider's.
