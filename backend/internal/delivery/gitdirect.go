package delivery

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/subtle"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"

	"github.com/go-git/go-billy/v5/memfs"
	gitlib "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	httpauth "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage/memory"
	gossh "golang.org/x/crypto/ssh"
)

const (
	gitArchiveLimit = 5 << 20
	gitTreeLimit    = 24 << 20
	gitFilesLimit   = 3000
)

var sshFingerprint = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{20,}={0,2}$`)

// directRepo reports whether the repository uses the built-in read-only Git
// client instead of the optional operator-managed adapter and connection.
func directRepo(v Record) bool {
	b, _ := v.Data["git_direct"].(bool)
	return b
}

func directURL(raw, auth string) (string, string, bool) {
	if len(raw) > 512 || strings.ContainsAny(raw, "\r\n\t\x00") {
		return "", "", false
	}
	raw = strings.TrimSpace(raw)
	if len(raw) == 0 {
		return "", "", false
	}
	if strings.HasPrefix(raw, "git@") {
		if !strings.Contains(raw, ":") || strings.ContainsAny(raw, " ?#") || !strings.HasSuffix(raw, ".git") {
			return "", "", false
		}
		if auth == "" {
			auth = "ssh"
		}
		return raw, auth, auth == "ssh"
	}
	u, err := url.Parse(raw)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || u.Host == "" || u.Path == "" || u.Path == "/" {
		return "", "", false
	}
	switch u.Scheme {
	case "http", "https":
		if u.User != nil {
			return "", "", false
		}
		if auth == "" {
			auth = "none"
		}
		return raw, auth, auth == "none" || auth == "token" || auth == "basic"
	case "ssh":
		if u.User == nil || u.User.Username() == "" {
			return "", "", false
		}
		if auth == "" {
			auth = "ssh"
		}
		return raw, auth, auth == "ssh"
	default:
		return "", "", false
	}
}

// gitIdentity compares the HTTP clone URL from a Git provider event with a
// registered HTTPS or SSH URL. Host and repository path identify the remote;
// transport, username and port do not.
func gitIdentity(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	var host, repoPath string
	if strings.HasPrefix(raw, "git@") && !strings.Contains(raw, "://") {
		at, colon := strings.Index(raw, "@"), strings.Index(raw, ":")
		if at < 0 || colon <= at+1 {
			return "", false
		}
		host, repoPath = raw[at+1:colon], raw[colon+1:]
	} else {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return "", false
		}
		host, repoPath = u.Hostname(), u.Path
	}
	repoPath = strings.Trim(strings.TrimSuffix(strings.Trim(repoPath, "/"), ".git"), "/")
	if host == "" || repoPath == "" {
		return "", false
	}
	return strings.ToLower(host) + "/" + repoPath, true
}

func sameGitRepositoryURL(a, b string) bool {
	x, ok1 := gitIdentity(a)
	y, ok2 := gitIdentity(b)
	return ok1 && ok2 && x == y
}

// repositoryAuth resolves a credential only after the caller has attached an
// explicit reference. Secrets are kept in memory for the duration of one Git
// request and never enter a repository record or an error message.
func repositoryAuth(r *Request, repo Record) (transport.AuthMethod, []byte, error) {
	mode, ca := Str(repo.Data, "auth"), Str(repo.Data, "ca_pem")
	if ca != "" && (len(ca) > 64<<10 || strings.Contains(ca, "PRIVATE KEY") || !x509.NewCertPool().AppendCertsFromPEM([]byte(ca))) {
		return nil, nil, errors.New("invalid CA bundle")
	}
	if mode == "none" {
		return nil, []byte(ca), nil
	}
	credential, consumer := Str(repo.Data, "credential_id"), Str(repo.Data, "credential_consumer")
	if !IsID(credential) || consumer == "" {
		return nil, nil, errors.New("missing credential")
	}
	var secret struct{ Kind, Secret string }
	r.System("credentials/reveal", M{"credential_id": credential, "group_id": repo.Group, "consumer": consumer}, &secret)
	if secret.Secret == "" {
		return nil, nil, errors.New("empty credential")
	}
	switch mode {
	case "token", "basic":
		user := Str(repo.Data, "username")
		if user == "" && mode == "token" {
			user = "x-access-token"
		}
		if user == "" {
			return nil, nil, errors.New("missing username")
		}
		return &httpauth.BasicAuth{Username: user, Password: secret.Secret}, []byte(ca), nil
	case "ssh":
		fp := strings.TrimSpace(Str(repo.Data, "ssh_host_key"))
		if i := strings.IndexAny(fp, " \t"); i > 0 {
			fp = fp[:i]
		}
		if !sshFingerprint.MatchString(fp) {
			return nil, nil, errors.New("missing SSH host key fingerprint")
		}
		key, err := gitssh.NewPublicKeys(Str(repo.Data, "username"), []byte(secret.Secret), "")
		if err != nil {
			return nil, nil, err
		}
		want := []byte(fp)
		key.HostKeyCallback = func(_ string, _ net.Addr, got gossh.PublicKey) error {
			if subtle.ConstantTimeCompare([]byte(gossh.FingerprintSHA256(got)), want) != 1 {
				return errors.New("SSH host key fingerprint mismatch")
			}
			return nil
		}
		return key, []byte(ca), nil
	default:
		return nil, nil, errors.New("unsupported authentication mode")
	}
}

func gitFailure(err error) {
	reason := "Git 仓库读取失败，请检查地址、凭据、主机指纹和网络"
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		reason = "Git 仓库读取超时"
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed):
		reason = "Git 认证失败，请检查凭据"
	case errors.Is(err, transport.ErrRepositoryNotFound):
		reason = "Git 仓库不存在或无权读取"
	case err != nil && strings.Contains(err.Error(), "host key"):
		reason = "SSH 主机指纹校验失败"
	case err != nil && (strings.Contains(err.Error(), "archive") || strings.Contains(err.Error(), "large") || strings.Contains(err.Error(), "limit")):
		reason = "Git 源码包超过受限构建范围"
	}
	Fail(400, "git_source", reason)
}

func gitContext(r *Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context, 60*time.Second)
}

func directRefs(r *Request, repo Record) References {
	ctx, cancel := gitContext(r)
	defer cancel()
	auth, ca, err := repositoryAuth(r, repo)
	if err != nil {
		gitFailure(err)
	}
	remote := gitlib.NewRemote(memory.NewStorage(), &gitconfig.RemoteConfig{Name: "origin", URLs: []string{Str(repo.Data, "url")}})
	list, err := remote.ListContext(ctx, &gitlib.ListOptions{Auth: auth, CABundle: ca, Timeout: 30, PeelingOption: gitlib.AppendPeeled})
	if err != nil {
		gitFailure(err)
	}
	refs := References{URL: Str(repo.Data, "url"), Branches: map[string]string{}, Tags: map[string]string{}}
	for _, ref := range list {
		name, hash := ref.Name().String(), ref.Hash().String()
		if !SHA.MatchString(hash) {
			continue
		}
		if b, ok := strings.CutPrefix(name, "refs/heads/"); ok && ValidRef(b) {
			refs.Branches[b] = hash
		}
	}
	// AppendPeeled adds "<tag>^{}" entries for annotated tags. Prefer those
	// commit IDs, then retain lightweight tags that have no peeled entry.
	for _, ref := range list {
		name, hash := ref.Name().String(), ref.Hash().String()
		if base, ok := strings.CutPrefix(name, "refs/tags/"); ok {
			if tag, peeled := strings.CutSuffix(base, "^{}"); peeled && ValidRef(tag) && SHA.MatchString(hash) {
				refs.Tags[tag] = hash
			}
		}
	}
	for _, ref := range list {
		name, hash := ref.Name().String(), ref.Hash().String()
		if base, ok := strings.CutPrefix(name, "refs/tags/"); ok && !strings.HasSuffix(base, "^{}") {
			if _, exists := refs.Tags[base]; !exists && ValidRef(base) && SHA.MatchString(hash) {
				refs.Tags[base] = hash
			}
		}
	}
	seen := map[string]bool{}
	add := func(h string) {
		if len(refs.Commits) < 100 && !seen[h] {
			seen[h] = true
			refs.Commits = append(refs.Commits, h)
		}
	}
	for _, h := range refs.Branches {
		add(h)
	}
	for _, h := range refs.Tags {
		add(h)
	}
	if len(refs.Branches) == 0 || len(refs.Commits) == 0 {
		gitFailure(errors.New("repository has no readable branches"))
	}
	return refs
}

// directSource materializes one commit from a real Git remote. The tree is
// archived in memory and only declared as a build input; the runner extracts
// it into its own disposable directory and compiles a Go package.
func directSource(r *Request, repo Record, commit string) Source {
	ctx, cancel := gitContext(r)
	defer cancel()
	auth, ca, err := repositoryAuth(r, repo)
	if err != nil {
		gitFailure(err)
	}
	store := memory.NewStorage()
	filesystem := memfs.New()
	stored, err := gitlib.CloneContext(ctx, store, filesystem, &gitlib.CloneOptions{
		URL: Str(repo.Data, "url"), Auth: auth, NoCheckout: true, Tags: gitlib.AllTags,
		CABundle: ca, Progress: nil,
	})
	if err != nil {
		gitFailure(err)
	}
	c, err := stored.CommitObject(plumbing.NewHash(commit))
	if err != nil {
		gitFailure(errors.New("commit not available in cloned history"))
	}
	tree, err := c.Tree()
	if err != nil {
		gitFailure(err)
	}
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		gitFailure(err)
	}
	archive := tar.NewWriter(gz)
	count, total := 0, int64(0)
	iter := tree.Files()
	err = iter.ForEach(func(f *object.File) error {
		name := strings.TrimPrefix(f.Name, "./")
		if name == "" || name == ".git" || strings.HasPrefix(name, ".git/") || strings.Contains(name, "\\") ||
			path.IsAbs(name) || path.Clean(name) != name || strings.HasPrefix(name, "../") || strings.Contains(name, "/../") {
			return errors.New("invalid source path")
		}
		if f.Mode == filemode.Symlink || f.Mode == filemode.Submodule {
			return errors.New("source symlink or submodule is not supported")
		}
		if f.Mode != filemode.Regular && f.Mode != filemode.Executable && f.Mode != filemode.Deprecated {
			return errors.New("unsupported source file mode")
		}
		count++
		size := f.Size
		total += size
		if count > gitFilesLimit || size > 4<<20 || total > gitTreeLimit {
			return errors.New("source archive exceeds limit")
		}
		reader, err := f.Reader()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(reader, 4<<20+1))
		_ = reader.Close()
		if err != nil {
			return err
		}
		if len(data) > 4<<20 {
			return errors.New("source file exceeds limit")
		}
		mode := int64(0644)
		if f.Mode == filemode.Executable {
			mode = 0755
		}
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(data)), Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0)}); err != nil {
			return err
		}
		_, err = archive.Write(data)
		return err
	})
	if err != nil {
		gitFailure(err)
	}
	if count == 0 {
		gitFailure(errors.New("repository tree is empty"))
	}
	if err := archive.Close(); err != nil {
		gitFailure(err)
	}
	if err := gz.Close(); err != nil {
		gitFailure(err)
	}
	if buf.Len() == 0 || buf.Len() > gitArchiveLimit {
		gitFailure(errors.New("source archive exceeds limit"))
	}
	return Source{Commit: commit, Archive: buf.Bytes()}
}
