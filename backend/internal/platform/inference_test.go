package platform

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInferenceProtocol(t *testing.T) {
	for _, raw := range []string{"http://example.com", "http://host.docker.internal:8443", "https://alice@service.example", "https://example.com?key=1"} {
		if _, ok := modelURL(raw); ok {
			t.Fatal(raw)
		}
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v map[string]any
		if json.NewDecoder(r.Body).Decode(&v) != nil || v["max_tokens"] != float64(80) || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("invalid request")
		}
		if v["model"] == "offline" {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte(`{"choices":[{"message":{"content":"连接成功"}}]}`))
	}))
	defer srv.Close()
	p := profile{Endpoint: "https://model.example", Key: "test-key", Model: "demo", Tokens: 80}
	client := srv.Client()
	client.Transport = rewriteTarget{client.Transport, srv.Listener.Addr().String()}
	if answer, reason := infer(context.Background(), client, p, "测试"); answer != "连接成功" || reason != "" {
		t.Fatal(reason)
	}
	p.Model = "offline"
	if answer, reason := infer(context.Background(), client, p, "测试"); answer != "" || reason != "provider" {
		t.Fatal(reason)
	}
}

type rewriteTarget struct {
	base http.RoundTripper
	host string
}

func (t rewriteTarget) RoundTrip(r *http.Request) (*http.Response, error) {
	r.URL.Host = t.host
	return t.base.RoundTrip(r)
}

func TestBusinessInferenceDestinations(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://aiops-inference:8000/v1":          true,
		"http://host.docker.internal:11434":       true,
		"https://host.docker.internal:8000/v1/":   true,
		"https://model.example/v1":                false,
		"https://host.docker.internal.example/v1": false,
		"https://aiops-inference":                 false,
		"http://aiops-inference:8000/v1?x=1":      false,
	} {
		if localInference(raw) != want {
			t.Error(raw)
		}
	}
}
