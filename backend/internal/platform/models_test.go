package platform

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// Only the deployment's own inference server counts as local, whatever port
// or address anything else is registered under.
func TestLocalModel(t *testing.T) {
	local := map[string]bool{"aiops-inference:8000": true, "host.docker.internal:8000": true, "host.docker.internal:11434": true}
	for _, at := range []string{"aiops-inference:8000", "aiops-inference:8443", "aiops-inference:443", "host.docker.internal:8000", "host.docker.internal:11434", "host.docker.internal:443", "model-a1b2:8443", "ollama.home:11434"} {
		host, port, _ := net.SplitHostPort(at)
		n, _ := strconv.Atoi(port)
		if got := localModel(host, n); got != local[at] {
			t.Fatal(at, got)
		}
	}
}

// An exact reading is asked for as JSON at zero temperature, and its token
// use is reported next to the answer.
func TestCompleteExact(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var v map[string]any
		if json.Unmarshal(raw, &v) != nil || v["temperature"] != float64(0) || v["response_format"].(map[string]any)["type"] != "json_object" || v["stream"] != false {
			t.Error("unexpected request", string(raw))
		}
		w.Write([]byte(`{"choices":[{"message":{"content":"{\"code\":\"insufficient\",\"evidence\":[]}"}}],"usage":{"prompt_tokens":41,"completion_tokens":9}}`))
	}))
	defer srv.Close()
	client := srv.Client()
	client.Transport = rewriteTarget{client.Transport, srv.Listener.Addr().String()}
	out := complete(context.Background(), client, profile{Endpoint: "https://model.example", Model: "demo", Tokens: 80, Exact: true}, "事实")
	if out.Reason != "" || out.Answer != `{"code":"insufficient","evidence":[]}` || out.In != 41 || out.Out != 9 {
		t.Fatal(out)
	}
}
