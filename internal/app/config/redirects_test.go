package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The extra callbacks are held to absolute http or https urls, and the
// plain-http ones name the hosts whose session cookie drops Secure.
func TestExtraSignInCallbacksAreCheckedAndNameTheirPlainHTTPHosts(t *testing.T) {
	t.Parallel()

	auth := Default().Auth
	auth.Issuer, auth.ClientID = "https://farm.example/dex", "farm"
	auth.RedirectURI = "https://farm.example/api/v1/auth/callback"
	auth.RedirectURIs = []string{"http://farm.local/api/v1/auth/callback", "https://farm.lan/api/v1/auth/callback"}

	require.NoError(t, auth.validate())
	require.Equal(t, []string{"farm.local"}, auth.PlainHTTPHosts())
	require.True(t, auth.Secure(), "the main callback is https")

	auth.RedirectURIs = []string{"farm.local/callback"}
	require.ErrorIs(t, auth.validate(), ErrInvalid)

	auth.RedirectURIs = []string{"ftp://farm.local/callback"}
	require.ErrorIs(t, auth.validate(), ErrInvalid)
}
