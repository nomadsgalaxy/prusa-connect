package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVerificationURIFollowsTheSignInOrigin(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "http://10.0.0.5:8080/api/v1/app-pairings", nil)
	request.Host = "10.0.0.5:8080"

	tests := []struct {
		name   string
		origin string
		r      *http.Request
		want   string
	}{
		{
			"the sign-in origin wins over the request",
			"https://connect.example",
			request,
			"https://connect.example/pair",
		},
		{"no issuer keeps the request origin", "", request, "http://10.0.0.5:8080/pair"},
		{"a port is kept", "https://connect.example:8443", request, "https://connect.example:8443/pair"},
		{"no request and no origin is the bare page", "", nil, appPairingPage},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, verificationURI(Config{SignInOrigin: tc.origin}, tc.r))
		})
	}
}

// An app that reached the server on the host of an extra callback is paired
// there, since the sign-in can finish on that host as well.
func TestVerificationURIStaysOnAnExtraCallbackHost(t *testing.T) {
	cfg := Config{SignInOrigin: "https://farm.example", CallbackOrigins: []string{"http://farm.local"}}

	lan := httptest.NewRequest(http.MethodPost, "http://farm.local/api/v1/app-pairings", nil)
	require.Equal(t, "http://farm.local/pair", verificationURI(cfg, lan))

	other := httptest.NewRequest(http.MethodPost, "http://10.0.0.5/api/v1/app-pairings", nil)
	require.Equal(t, "https://farm.example/pair", verificationURI(cfg, other))
}
