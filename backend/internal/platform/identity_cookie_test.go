package platform

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRefreshCookieFollowsInboundTransport(t *testing.T) {
	tlsRequest := httptest.NewRequest("GET", "https://aiops.example/api/v1/auth/options", nil)
	tlsRequest.TLS = &tls.ConnectionState{}
	if !refreshCookieSecure(tlsRequest) || refreshCookieName(tlsRequest) != "__Secure-renew" {
		t.Fatal("TLS requests must use a Secure refresh cookie")
	}

	plain := httptest.NewRequest("GET", "http://aiops.example/api/v1/auth/options", nil)
	plain.Header.Set("X-Forwarded-Proto", "http")
	if refreshCookieSecure(plain) || refreshCookieName(plain) != "aiops-renew" {
		t.Fatal("V1.1 default HTTP requests must use a non-Secure cookie name the browser accepts")
	}

	plain.AddCookie(&http.Cookie{Name: "aiops-renew", Value: "http-value"})
	if got, ok := readRefresh(plain); !ok || got != "http-value" {
		t.Fatal("HTTP refresh cookie was not read")
	}
}

func TestFirstLoginOnlyAllowsPasswordChangeAndSessionExit(t *testing.T) {
	for _, action := range []string{"user.profile", "user.password", "auth.logout"} {
		if !passwordChangeAllowed(action) {
			t.Fatalf("%s should be allowed while a password change is pending", action)
		}
	}
	for _, action := range []string{"user.preferences", "user.list", "node.list", "investigation.start"} {
		if passwordChangeAllowed(action) {
			t.Fatalf("%s must stay blocked while a password change is pending", action)
		}
	}
}
