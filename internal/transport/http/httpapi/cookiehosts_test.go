package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// A session cookie set for a request to a host whose sign-in callback is plain
// http drops Secure, so a LAN name beside an https public one keeps its
// session; every other host keeps Secure, and a plain-http deployment never
// sets it.
func TestTheSessionCookieIsSecureExceptOnAPlainHTTPCallbackHost(t *testing.T) {
	t.Parallel()

	on := func(host string) context.Context {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/callback", nil)
		request.Host = host

		return context.WithValue(t.Context(), requestKey{}, request)
	}

	cfg := Config{PlainHTTPHosts: []string{"farm.local"}}

	require.False(t, cookieSecure(on("farm.local"), cfg))
	require.False(t, cookieSecure(on("FARM.LOCAL"), cfg))
	require.True(t, cookieSecure(on("farm.example"), cfg))
	require.True(t, cookieSecure(t.Context(), cfg), "no request keeps Secure")

	cfg.InsecureCookies = true
	require.False(t, cookieSecure(on("farm.example"), cfg))
}
