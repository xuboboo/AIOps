// git-mirror is an optional, read-only HTTPS adapter for an operator-managed
// bare Git repository. The repository is mounted read-only, never checked out.
// No remote transport, submodule, hook, filter or build script is invoked.
package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const dir = "/mirror"

var sha = regexp.MustCompile(`^[0-9a-f]{40}$`)
var refName = regexp.MustCompile(`^[0-9a-zA-Z_./-]{1,128}$`)
var gitURL = regexp.MustCompile(`^https://[A-Za-z0-9_.:/-]{1,220}\.git$`)

func git(ctx context.Context, args ...string) []byte {
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append([]string{"-c", "safe.directory=" + dir, "--git-dir=" + dir, "--no-pager", "--no-replace-objects"}, args...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=", "LC_ALL=C"}
	stdout, e := cmd.StdoutPipe()
	if e != nil || cmd.Start() != nil {
		return nil
	}
	data, e := io.ReadAll(io.LimitReader(stdout, (1<<20)+1))
	if len(data) > 1<<20 {
		_ = cmd.Process.Kill()
	}
	if cmd.Wait() != nil || e != nil || len(data) > 1<<20 {
		return nil
	}
	return data
}

type refs struct {
	URL      string            `json:"url"`
	Branches map[string]string `json:"branches"`
	Tags     map[string]string `json:"tags"`
	Commits  []string          `json:"commits"`
	Latest   string            `json:"latest"`
}

func index(ctx context.Context) refs {
	v := refs{URL: strings.TrimSpace(string(git(ctx, "config", "--local", "--get", "remote.origin.url"))), Branches: map[string]string{}, Tags: map[string]string{}}
	for _, line := range strings.Split(string(git(ctx, "for-each-ref", "--count=200", "--format=%(refname) %(objectname) %(*objectname)", "refs/heads", "refs/tags")), "\n") {
		cols := strings.Fields(line)
		if len(cols) < 2 || !sha.MatchString(cols[1]) {
			continue
		}
		id := cols[1]
		if len(cols) == 3 && sha.MatchString(cols[2]) {
			id = cols[2]
		}
		if name, ok := strings.CutPrefix(cols[0], "refs/heads/"); ok && refName.MatchString(name) {
			v.Branches[name] = id
		}
		if name, ok := strings.CutPrefix(cols[0], "refs/tags/"); ok && refName.MatchString(name) {
			v.Tags[name] = id
		}
	}
	for _, id := range strings.Fields(string(git(ctx, "rev-list", "--max-count=100", "--branches", "--tags"))) {
		if sha.MatchString(id) {
			v.Commits = append(v.Commits, id)
		}
	}
	if len(v.Commits) > 0 {
		v.Latest = strings.TrimSpace(string(git(ctx, "show", "--no-show-signature", "-s", "--format=%cI", v.Commits[0])))
	}
	return v
}
func source(ctx context.Context, commit string) []byte {
	allowed := false
	for _, v := range index(ctx).Commits {
		allowed = allowed || commit == v
	}
	if !allowed {
		return nil
	}
	data := git(ctx, "ls-tree", "-rz", "--full-tree", commit)
	found := false
	for _, line := range bytes.Split(data, []byte{0}) {
		if len(line) == 0 {
			continue
		}
		meta, name, ok := strings.Cut(string(line), "\t")
		if !ok || !strings.HasPrefix(meta, "100644 blob ") || name != "main.go" && name != "README.md" {
			return nil
		}
		if name == "main.go" {
			found = true
		}
	}
	if !found {
		return nil
	}
	return git(ctx, "cat-file", "blob", commit+":main.go")
}
func main() {
	key, e := os.ReadFile("/run/secrets/key")
	if e != nil || len(key) < 24 {
		os.Exit(1)
	}
	srv := http.Server{Addr: ":9443", ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 6 * time.Second, WriteTimeout: 9 * time.Second, MaxHeaderBytes: 8192, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13}}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), append([]byte("Bearer "), key...)) != 1 {
			w.WriteHeader(401)
			return
		}
		ctx, stop := context.WithTimeout(r.Context(), 5*time.Second)
		defer stop()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /health", "GET /refs":
			v := index(ctx)
			if !gitURL.MatchString(v.URL) || len(v.Commits) == 0 {
				w.WriteHeader(503)
				return
			}
			_ = json.NewEncoder(w).Encode(v)
		case "POST /source":
			var req struct{ Commit string }
			if json.NewDecoder(io.LimitReader(r.Body, 512)).Decode(&req) != nil || !sha.MatchString(req.Commit) {
				w.WriteHeader(400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"commit": req.Commit, "main": source(ctx, req.Commit)})
		default:
			w.WriteHeader(404)
		}
	})
	if srv.ListenAndServeTLS("/run/secrets/tls.crt", "/run/secrets/tls.key") != nil {
		os.Exit(1)
	}
}
