package delivery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func TestArtifactPathValidation(t *testing.T) {
	for _, raw := range []string{"", "/", "..", "../etc", "a/../b", "a b"} {
		if _, ok := safeArtifactPath(raw, false); ok && raw != "" {
			t.Errorf("unsafe artifact path accepted: %q", raw)
		}
	}
	if got, ok := safeArtifactPath("/repository/raw-hosted/aiops", false); !ok || got != "repository/raw-hosted/aiops" {
		t.Fatalf("valid path changed: %q %v", got, ok)
	}
	for _, raw := range []string{"ftp://example.test/x", "https://u:p@example.test/x", "https://example.test/x?token=x", "https:///x"} {
		if _, ok := safeArtifactEndpoint(raw); ok {
			t.Errorf("unsafe endpoint accepted: %q", raw)
		}
	}
}

func TestDeploymentDirectory(t *testing.T) {
	for _, tc := range []struct{ in, out string }{{"", "/artifacts"}, {"/artifacts", "/artifacts"}, {"/opt/apps/service/", "/opt/apps/service"}} {
		if got := deploymentDirectory(tc.in); got != tc.out {
			t.Errorf("deploymentDirectory(%q)=%q want %q", tc.in, got, tc.out)
		}
	}
	for _, raw := range []string{"relative/path", "/opt/../etc", "/opt/./etc", "/"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("unsafe deployment directory accepted: %q", raw)
				}
			}()
			deploymentDirectory(raw)
		}()
	}
}

func TestPushNexusRaw(t *testing.T) {
	var gotPath, gotChecksum string
	var gotBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "deployer" || password != "test-secret" {
			t.Errorf("bad basic auth")
			w.WriteHeader(401)
			return
		}
		if r.Method != "PUT" || r.URL.Path != "/repository/raw-hosted/aiops/app-abc123" {
			t.Errorf("unexpected Nexus request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
			return
		}
		gotPath, gotChecksum = r.URL.Path, r.Header.Get("X-Checksum-SHA256")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(201)
	}))
	defer server.Close()
	content := []byte("nexus artifact payload")
	sum := sha256.Sum256(content)
	cfg := artifactRepo{Endpoint: server.URL, Target: "repository/raw-hosted", Prefix: "aiops", Username: "deployer"}
	result, err := pushNexusRaw(repoRequest(), cfg, M{"name": "app-abc123"}, content, "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath == "" || !strings.HasSuffix(gotPath, "/app-abc123") || gotChecksum != hex.EncodeToString(sum[:]) || string(gotBody) != string(content) {
		t.Fatalf("Nexus upload mismatch path=%q checksum=%q body=%q", gotPath, gotChecksum, gotBody)
	}
	if result["provider"] != "nexus-raw" || result["status"] != 201 {
		t.Fatalf("unexpected result %v", result)
	}
}

type fakeRegistry struct {
	mu        sync.Mutex
	t         *testing.T
	blobs     map[string][]byte
	manifests map[string][]byte
	uploadSeq int
	srv       *httptest.Server
}

func (f *fakeRegistry) handler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/token" {
		user, password, ok := r.BasicAuth()
		if !ok || user != "robot" || password != "registry-secret" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Query().Get("scope") != "repository:aiops/service:pull,push" {
			f.t.Errorf("unexpected token scope: %q", r.URL.Query().Get("scope"))
		}
		_, _ = w.Write([]byte(`{"token":"registry-token"}`))
		return
	}
	if r.Header.Get("Authorization") != "Bearer registry-token" {
		if _, _, ok := r.BasicAuth(); ok {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="harbor-registry",scope="repository:aiops/service:pull,push"`, f.srv.URL))
		}
		w.WriteHeader(401)
		return
	}
	prefix := "/v2/aiops/service"
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.HasPrefix(rest, "/blobs/sha256:") && r.Method == "HEAD":
		if _, ok := f.blobs[strings.TrimPrefix(rest, "/blobs/")]; ok {
			w.WriteHeader(200)
		} else {
			w.WriteHeader(404)
		}
	case rest == "/blobs/uploads/" && r.Method == "POST":
		f.uploadSeq++
		w.Header().Set("Location", fmt.Sprintf("/upload/%d", f.uploadSeq))
		w.WriteHeader(202)
	case strings.HasPrefix(r.URL.Path, "/upload/") && r.Method == "PUT":
		data, _ := io.ReadAll(r.Body)
		f.blobs[r.URL.Query().Get("digest")] = data
		w.WriteHeader(201)
	case strings.HasPrefix(rest, "/manifests/") && r.Method == "PUT":
		data, _ := io.ReadAll(r.Body)
		var manifest map[string]any
		if json.Unmarshal(data, &manifest) != nil || manifest["mediaType"] != "application/vnd.oci.image.manifest.v1+json" {
			f.t.Errorf("bad OCI manifest: %s", data)
		}
		f.manifests[strings.TrimPrefix(rest, "/manifests/")] = data
		w.WriteHeader(201)
	case strings.HasPrefix(rest, "/manifests/") && r.Method == "HEAD":
		if _, ok := f.manifests[strings.TrimPrefix(rest, "/manifests/")]; ok {
			w.WriteHeader(200)
		} else {
			w.WriteHeader(404)
		}
	default:
		w.WriteHeader(404)
	}
}

func TestPushHarborOCI(t *testing.T) {
	fake := &fakeRegistry{t: t, blobs: map[string][]byte{}, manifests: map[string][]byte{}}
	fake.srv = httptest.NewServer(http.HandlerFunc(fake.handler))
	defer fake.srv.Close()
	content := []byte("harbor oci artifact payload")
	digest := artifactDigest(content)
	cfg := artifactRepo{Endpoint: fake.srv.URL, Target: "aiops/service", Prefix: "v", Username: "robot"}
	result, err := pushHarborOCI(repoRequest(), cfg, M{"name": "app-abc123.bin"}, content, "", "registry-secret")
	if err != nil {
		t.Fatal(err)
	}
	if result["provider"] != "harbor-oci" || result["tag"] != "v-app-abc123.bin" || result["digest"] != digest {
		t.Fatalf("unexpected result %v", result)
	}
	configDigest := artifactDigest([]byte("{}"))
	if string(fake.blobs["sha256:"+digest]) != string(content) || string(fake.blobs["sha256:"+configDigest]) != "{}" {
		t.Fatalf("blobs not uploaded: %v", fake.blobs)
	}
	if len(fake.manifests["v-app-abc123.bin"]) == 0 {
		t.Fatal("OCI manifest not uploaded")
	}
}
