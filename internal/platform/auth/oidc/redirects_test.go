package oidc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

// A login started on a host a configured callback names comes back there, any
// other host gets the main callback, and the exchange sends the same callback
// the authorization request named, as the issuer requires.
func TestALoginComesBackToTheCallbackOfTheHostItStartedOn(t *testing.T) {
	t.Parallel()

	var exchanged string

	var server *httptest.Server

	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case discoveryPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer": server.URL, "authorization_endpoint": server.URL + "/authorize",
				"token_endpoint": server.URL + "/token", "jwks_uri": server.URL + "/jwks",
				"code_challenge_methods_supported": []string{ChallengeMethodS256},
			})
		case "/token":
			_ = r.ParseForm()
			exchanged = r.PostForm.Get("redirect_uri")

			w.WriteHeader(http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	const (
		public = "https://farm.example/api/v1/auth/callback"
		lan    = "http://farm.local/api/v1/auth/callback"
	)

	client, err := New(t.Context(), Config{
		Issuer: server.URL, ClientID: "farm", RedirectURI: public, RedirectURIs: []string{lan},
	})
	require.NoError(t, err)

	require.Equal(t, lan, client.RedirectFor("farm.local"))
	require.Equal(t, lan, client.RedirectFor("FARM.local"))
	require.Equal(t, public, client.RedirectFor("farm.example"))
	require.Equal(t, public, client.RedirectFor("evil.example"), "an unknown host gets the main callback")
	require.Equal(t, public, client.RedirectFor(""))

	pkce, err := NewPKCE()
	require.NoError(t, err)

	asked, err := url.Parse(client.AuthorizationURLFor("s", "n", pkce, lan))
	require.NoError(t, err)
	require.Equal(t, lan, asked.Query().Get("redirect_uri"))

	_, err = client.ExchangeFor(t.Context(), "code", pkce, lan)
	require.Error(t, err)
	require.Equal(t, lan, exchanged, "the exchange named another callback than the authorization request")

	_, err = client.Exchange(t.Context(), "code", pkce)
	require.Error(t, err)
	require.Equal(t, public, exchanged)
}
