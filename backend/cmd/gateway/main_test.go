package main

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExactRoutes(t *testing.T) {
	routes := []Route{{ID: "demo", Port: 8080, Callbacks: []string{"/hooks/demo/start"}}}
	for _, path := range []string{"/api/demox/v1/id", "/api/demo/v2/id", "/hooks/demo/start/more", "/internal/platform/v1/authorize", "/api/demo/v1/../../admin", "/api/demo/v1/%2e%2e/hidden", "/api/demo/v1//id"} {
		r := httptest.NewRequest("GET", path, nil)
		if validPath(r) && selectRoute(r.URL.Path, routes) != "" {
			t.Error(path)
		}
	}
	for _, path := range []string{"/api/demo/v1/id", "/hooks/demo/start"} {
		if selectRoute(path, routes) != "demo:8080" {
			t.Error(path)
		}
	}
}

func TestGatewayScheme(t *testing.T) {
	t.Setenv("AIOPS_GATEWAY_SCHEME", "")
	if got := gatewayScheme(); got != "http" {
		t.Fatalf("default scheme = %q, want http", got)
	}
	t.Setenv("AIOPS_GATEWAY_SCHEME", "https")
	if got := gatewayScheme(); got != "https" {
		t.Fatalf("explicit https scheme = %q", got)
	}
	t.Setenv("AIOPS_GATEWAY_SCHEME", "HTTPS")
	if got := gatewayScheme(); got != "https" {
		t.Fatalf("case-insensitive https scheme = %q", got)
	}
}

func TestSecurityHeadersFollowInboundScheme(t *testing.T) {
	p := &proxy{assets: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})}
	for _, tc := range []struct {
		name string
		tls  bool
		want string
	}{
		{"http", false, "connect-src 'self' ws://aiops.example:10000"},
		{"https", true, "connect-src 'self' wss://aiops.example:10000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scheme := "http"
			if tc.tls {
				scheme = "https"
			}
			r := httptest.NewRequest("GET", scheme+"://aiops.example:10000/", nil)
			if tc.tls {
				r.TLS = &tls.ConnectionState{}
			}
			w := httptest.NewRecorder()
			p.ServeHTTP(w, r)
			if got := w.Header().Get("Content-Security-Policy"); !strings.Contains(got, tc.want) {
				t.Fatalf("CSP = %q, want %q", got, tc.want)
			}
		})
	}
}
