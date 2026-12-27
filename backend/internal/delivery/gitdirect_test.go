package delivery

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gitlib "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func repoRequest() *Request {
	return &Request{C: &C{Context: context.Background()}}
}

func TestDirectGitReadsRefsAndArchive(t *testing.T) {
	dir := t.TempDir()
	repository, err := gitlib.PlainInitWithOptions(dir, &gitlib.PlainInitOptions{
		InitOptions: gitlib.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")},
	})
	if err != nil {
		t.Fatal(err)
	}
	work, err := repository.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nvar AIOpsBuildParams map[string]string\n\nfunc main() { println(AIOpsBuildParams[\"version\"]) }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "lib.go"), []byte("package main\n\nfunc helper() string { return \"ok\" }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.go", "sub/lib.go"} {
		if _, err := work.Add(name); err != nil {
			t.Fatal(err)
		}
	}
	head, err := work.Commit("initial", &gitlib.CommitOptions{Author: &object.Signature{Name: "Test", Email: "test@example.test", When: time.Unix(1, 0)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.CreateTag("v1", head, nil); err != nil {
		t.Fatal(err)
	}
	fileURL := "file:///" + strings.TrimPrefix(filepath.ToSlash(dir), "/")
	record := Record{Group: "11111111-1111-4111-8111-111111111111", Data: M{
		"url": fileURL, "branch": "main", "git_direct": true, "auth": "none",
	}}
	refs := directRefs(repoRequest(), record)
	if refs.Branches["main"] != head.String() || refs.Tags["v1"] != head.String() {
		t.Fatalf("refs=%+v head=%s", refs, head)
	}
	source := directSource(repoRequest(), record, head.String())
	if source.Commit != head.String() || len(source.Archive) == 0 {
		t.Fatalf("missing archive: %+v", source)
	}
	zr, err := gzip.NewReader(bytes.NewReader(source.Archive))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	files := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		files[h.Name] = string(data)
	}
	if !strings.Contains(files["main.go"], "AIOpsBuildParams") || !strings.Contains(files["sub/lib.go"], "helper") {
		t.Fatalf("archive files=%v", files)
	}
	if len(files) != 2 {
		t.Fatalf("expected only repository files, got %v", files)
	}
}

func TestDirectRepoValidation(t *testing.T) {
	good := []struct{ url, auth string }{
		{"https://github.com/example/repo.git", ""},
		{"http://git.internal/team/repo.git", "token"},
		{"git@github.com:example/repo.git", ""},
		{"ssh://git@git.example.test:2222/team/repo.git", ""},
	}
	for _, tc := range good {
		_, mode, ok := directURL(tc.url, tc.auth)
		if !ok || mode == "" {
			t.Errorf("valid URL rejected: %v", tc)
		}
	}
	for _, raw := range []string{
		"file:///tmp/repo.git", "ftp://example.test/repo.git", "https://user:secret@example.test/repo.git",
		"https://example.test/repo.git?token=secret", "https://example.test/", "git@example.test/repo.git",
		"https://example.test/repo.git\n", "javascript:alert(1)",
	} {
		if _, _, ok := directURL(raw, ""); ok {
			t.Errorf("unsafe URL accepted: %q", raw)
		}
	}
	if _, _, ok := directURL("https://example.test/repo.git", "ssh"); ok {
		t.Error("SSH auth accepted for HTTPS URL")
	}
}

func TestSameGitRepositoryURL(t *testing.T) {
	for _, pair := range [][2]string{
		{"https://github.com/Example/Repo.git", "git@github.com:Example/Repo.git"},
		{"https://git.example.test/team/app.git", "ssh://git@git.example.test:2222/team/app.git"},
		{"http://git.internal/team/app", "https://git.internal/team/app.git"},
	} {
		if !sameGitRepositoryURL(pair[0], pair[1]) {
			t.Errorf("same repo not recognized: %v", pair)
		}
	}
	for _, pair := range [][2]string{
		{"https://github.com/example/app.git", "https://github.com/example/other.git"},
		{"https://github.com/example/app.git", "https://gitlab.com/example/app.git"},
		{"", "https://github.com/example/app.git"},
	} {
		if sameGitRepositoryURL(pair[0], pair[1]) {
			t.Errorf("different repos accepted: %v", pair)
		}
	}
}
