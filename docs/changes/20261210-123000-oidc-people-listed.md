### Fixed
- With an OpenID Connect issuer, `GET /api/v1/auth/accounts` lists everyone who has signed in, with the name and address the issuer last sent, and `PUT /api/v1/auth/accounts/{account}/role` sets their role. Before, Settings → People listed nobody and a role could only be written through the grant API. Adding, removing and passwords stay with the issuer, so People hides them there.
