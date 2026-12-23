// build-bridge runs on the operator's isolated Docker host. Its protocol has
// only two fixed operations. No caller can supply commands, Dockerfiles, host
// paths, image names, cache paths, flags or registry destinations.
package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

const compile = `set -eu
umask 077
cd /work
test "$(go env GOVERSION)" = "go1.26.12"
test ! -e /var/run/docker.sock
test ! -e /run/secrets/tls.key
cat >main.go
go build -p=2 -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o app main.go
cat app`

func build(ctx context.Context, source []byte) ([]byte, string) {
	if !SafeSource(source) {
		return nil, "policy"
	}
	name := "aiops-job-" + NewID()
	// Stdin contains only the validated file bytes. Neither stdout nor stderr is
	// interpreted as a second request. The fixed shell program has no interpolation.
	args := []string{"run", "--name", name, "--rm", "--pull=never", "-i", "--user", "65532:65532", "--network", "none", "--read-only",
		"--tmpfs", "/work:rw,nosuid,nodev,mode=0700,uid=65532,gid=65532,size=240m",
		"--security-opt", "no-new-privileges", "--cap-drop", "ALL", "--pids-limit", "100", "--memory", "512m", "--cpus", "2",
		"-e", "GOPROXY=off", "-e", "GOENV=off", "-e", "GOTOOLCHAIN=local", "-e", "CGO_ENABLED=0", "-e", "GO111MODULE=off",
		"-e", "HOME=/work", "-e", "GOCACHE=/work/cache", "-e", "TMPDIR=/work", "-e", "GOMAXPROCS=2",
		"--entrypoint", "/bin/sh", Image, "-ec", compile}
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = bytes.NewReader(source)
	out, err := cmd.Output()
	if err != nil {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		// Name is an unguessable, locally generated job UUID.
		_ = exec.CommandContext(cleanup, "docker", "rm", "-f", name).Run()
		b, check := exec.CommandContext(cleanup, "docker", "ps", "-a", "--filter", "name=^/"+name+"$", "-q").Output()
		if check != nil || len(b) > 0 {
			return nil, "unknown"
		}
		return nil, "compile"
	}
	if !ELF(out) {
		return nil, "validation"
	}
	return out, ""
}
func image(ctx context.Context, app []byte) ([]byte, string, string) {
	if !ELF(app) {
		return nil, "", "policy"
	}
	var buf bytes.Buffer
	archive := tar.NewWriter(&buf)
	for _, part := range []struct {
		name string
		data []byte
	}{
		{"Dockerfile", []byte("FROM scratch\nCOPY --chmod=0555 app /app\nUSER 65532:65532\nENTRYPOINT [\"/app\"]\n")},
		{"app", app},
	} {
		if archive.WriteHeader(&tar.Header{Name: part.name, Size: int64(len(part.data)), Mode: 0555}) != nil {
			return nil, "", "archive"
		}
		if _, err := archive.Write(part.data); err != nil {
			return nil, "", "archive"
		}
	}
	if archive.Close() != nil {
		return nil, "", "archive"
	}
	work, e := os.MkdirTemp("", "aiops-oci-")
	if e != nil {
		return nil, "", "archive"
	}
	meta := filepath.Join(work, "metadata.json")
	defer os.Remove(work)
	defer os.Remove(meta)
	cmd := exec.CommandContext(ctx, "docker", "buildx", "build", "--platform=linux/amd64", "--network=none", "--no-cache",
		"--provenance=false", "--sbom=false", "--metadata-file", meta, "--output=type=oci,dest=-", "-")
	cmd.Stdin = &buf
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, "", "unknown"
	}
	if err != nil {
		return nil, "", "engine"
	}
	body, e := os.ReadFile(meta)
	var m map[string]any
	if e != nil || json.Unmarshal(body, &m) != nil {
		return nil, "", "digest"
	}
	hash, _ := m["containerimage.digest"].(string)
	sum := strings.TrimPrefix(hash, "sha256:")
	if !OCI(out, sum) {
		return nil, "", "digest"
	}
	return out, sum, ""
}
func handle(req EngineRequest) EngineResult {
	if req.Digest != Digest(req.Input) {
		return EngineResult{Code: "digest"}
	}
	ctx, stop := context.WithTimeout(context.Background(), 150*time.Second)
	defer stop()
	var res EngineResult
	switch req.Action {
	case "ping":
		if len(req.Input) != 0 {
			return EngineResult{Code: "policy"}
		}
	case "compile":
		res.Data, res.Code = build(ctx, req.Input)
	case "image":
		res.Data, res.Manifest, res.Code = image(ctx, req.Input)
	default:
		res.Code = "policy"
	}
	res.Digest = Digest(res.Data)
	return res
}
func main() {
	if len(os.Args) != 2 || !regexp.MustCompile(`^aiops(-[a-z0-9-]{1,20})?$`).MatchString(os.Args[1]) {
		os.Exit(1)
	}
	ctx, stop := Signal()
	defer stop()
	// This child exec runs a fixed byte relay on the runner, not a shell.
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", os.Args[1]+"-build-runner-1", "/service", "relay")
	in, err := cmd.StdinPipe()
	Must(err)
	out, err := cmd.StdoutPipe()
	Must(err)
	Must(cmd.Start())
	defer func() { in.Close(); out.Close(); _ = cmd.Wait() }()
	serve(out, in)
}
func serve(src io.Reader, dest io.Writer) {
	scanner := bufio.NewScanner(src)
	scanner.Buffer(make([]byte, 65536), 6<<20)
	for scanner.Scan() {
		var req EngineRequest
		dec := json.NewDecoder(bytes.NewReader(scanner.Bytes()))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
			return
		}
		if json.NewEncoder(dest).Encode(handle(req)) != nil {
			return
		}
	}
}
