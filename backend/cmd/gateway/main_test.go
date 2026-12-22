package main

import (
	"net/http/httptest"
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
