package delivery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// artifactRepo is stored inside its project record. Its lifecycle is owned by
// the project editor, so no new record-scoped permission has to be granted
// before the first push.
type artifactRepo struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Provider           string `json:"provider"`
	Endpoint           string `json:"endpoint"`
	Target             string `json:"target"`
	Prefix             string `json:"prefix,omitempty"`
	Username           string `json:"username"`
	CredentialID       string `json:"credential_id"`
	CredentialConsumer string `json:"credential_consumer"`
	CAPEM              string `json:"ca_pem,omitempty"`
}

var (
	remoteSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,79}$`)
	harborTagRE   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

func artifactReposOf(project Record) []artifactRepo {
	if project.Data["artifact_repos"] == nil {
		return []artifactRepo{}
	}
	return As[[]artifactRepo](project.Data["artifact_repos"])
}

func artifactRepos(r *Request) any {
	project := r.Get("project", r.Resource, "read")
	return M{"project_id": project.ID, "revision": project.Revision, "items": artifactReposOf(project)}
}

func safeArtifactEndpoint(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 512 || strings.ContainsAny(s, "\x00\r\n") {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !OneOf(u.Scheme, "http", "https") {
		return "", false
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), true
}

func safeArtifactPath(s string, empty bool) (string, bool) {
	s = strings.Trim(strings.TrimSpace(s), "/")
	if s == "" {
		return "", empty
	}
	if len(s) > 240 {
		return "", false
	}
	for _, part := range strings.Split(s, "/") {
		if !remoteSegment.MatchString(part) {
			return "", false
		}
	}
	return s, true
}

func addArtifactRepo(r *Request) any {
	var in struct {
		Name         string `json:"name"`
		Provider     string `json:"provider"`
		Endpoint     string `json:"endpoint"`
		Target       string `json:"target"`
		Prefix       string `json:"prefix"`
		Username     string `json:"username"`
		CredentialID string `json:"credential_id"`
		CAPEM        string `json:"ca_pem"`
		Revision     int    `json:"revision"`
	}
	input(r, &in)
	project := r.Get("project", r.Resource, "edit")
	name := Text(in.Name, 80)
	Require(OneOf(in.Provider, "nexus-raw", "harbor-oci"), "请选择 Nexus raw 或 Harbor OCI 制品仓库")
	endpoint, endpointOK := safeArtifactEndpoint(in.Endpoint)
	target, targetOK := safeArtifactPath(in.Target, false)
	Require(endpointOK && targetOK, "仓库地址或仓库路径不合法")
	prefix, prefixOK := safeArtifactPath(in.Prefix, true)
	if in.Provider == "harbor-oci" && prefix != "" {
		prefixOK = harborTagRE.MatchString(prefix)
	}
	Require(prefixOK && len(in.Username) > 0 && len(in.Username) <= 100 && !strings.ContainsAny(in.Username, "\r\n") && IsID(in.CredentialID), "请检查用户名、Tag 前缀、路径前缀和凭据")
	if in.CAPEM != "" {
		Require(len(in.CAPEM) <= 64<<10 && !strings.Contains(in.CAPEM, "PRIVATE KEY") && x509.NewCertPool().AppendCertsFromPEM([]byte(in.CAPEM)), "CA 证书无效")
	}
	repos := artifactReposOf(project)
	for _, v := range repos {
		Require(v.Name != name, "制品仓库名称已存在")
	}
	consumer := "delivery-artifact-" + NewID()
	attached, success := false, false
	defer func() {
		if !success && attached {
			func() {
				defer func() { _ = recover() }()
				r.Platform("credentials/reference", M{"reference": "vault:" + in.CredentialID, "group_id": project.Group, "consumer": consumer, "attached": false}, nil)
			}()
		}
	}()
	r.Platform("credentials/reference", M{"reference": "vault:" + in.CredentialID, "group_id": project.Group, "consumer": consumer, "attached": true}, nil)
	attached = true
	cfg := artifactRepo{ID: NewID(), Name: name, Provider: in.Provider, Endpoint: endpoint, Target: target, Prefix: prefix,
		Username: in.Username, CredentialID: in.CredentialID, CredentialConsumer: consumer, CAPEM: in.CAPEM}
	repos = append(repos, cfg)
	project.Data["artifact_repos"] = repos
	saved := r.Save(project, in.Revision)
	success = true
	r.Status = 201
	return M{"id": cfg.ID, "revision": saved.Revision}
}

func artifactAuth(r *Request, project Record, cfg artifactRepo) string {
	var secret struct{ Secret string }
	r.System("credentials/reveal", M{"credential_id": cfg.CredentialID, "group_id": project.Group, "consumer": cfg.CredentialConsumer}, &secret)
	Require(secret.Secret != "", "制品仓库凭据不可用")
	return secret.Secret
}

func artifactHTTPClient(cfg artifactRepo) (*http.Client, error) {
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		roots = x509.NewCertPool()
	}
	if cfg.CAPEM != "" && !roots.AppendCertsFromPEM([]byte(cfg.CAPEM)) {
		return nil, errors.New("CA 证书无效")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	return &http.Client{Transport: transport, Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}, nil
}

func artifactURL(endpoint string, parts ...string) string {
	escaped := make([]string, 0, 8)
	for _, part := range parts {
		for _, segment := range strings.Split(strings.Trim(part, "/"), "/") {
			if segment != "" {
				escaped = append(escaped, url.PathEscape(segment))
			}
		}
	}
	return strings.TrimRight(endpoint, "/") + "/" + strings.Join(escaped, "/")
}

func artifactDigest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func pushNexusRaw(r *Request, cfg artifactRepo, file M, content []byte, secret string) (M, error) {
	client, err := artifactHTTPClient(cfg)
	if err != nil {
		return nil, err
	}
	parts := []string{cfg.Target}
	if cfg.Prefix != "" {
		parts = append(parts, cfg.Prefix)
	}
	parts = append(parts, Str(file, "name"))
	remote := artifactURL(cfg.Endpoint, parts...)
	ctx, cancel := context.WithTimeout(r.Context, 80*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "PUT", remote, bytes.NewReader(content))
	if err != nil {
		return nil, errors.New("无法生成外部制品仓库请求")
	}
	req.SetBasicAuth(cfg.Username, secret)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Checksum-SHA256", artifactDigest(content))
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接 Nexus raw 仓库")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Nexus raw 返回 HTTP %d", resp.StatusCode)
	}
	return M{"provider": "nexus-raw", "url": remote, "digest": artifactDigest(content), "status": resp.StatusCode}, nil
}

type registryAuth struct {
	client       *http.Client
	username     string
	password     string
	token        string
	tokenRealmOK func(string) bool
}

func (a *registryAuth) set(req *http.Request) {
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	} else {
		req.SetBasicAuth(a.username, a.password)
	}
}

func parseChallenge(header string) map[string]string {
	out := map[string]string{}
	header = strings.TrimSpace(header)
	if !strings.HasPrefix(strings.ToLower(header), "bearer ") {
		return out
	}
	header = strings.TrimSpace(header[len("bearer "):])
	for len(header) > 0 {
		header = strings.TrimLeft(header, " ,")
		eq := strings.IndexByte(header, '=')
		if eq <= 0 {
			break
		}
		key := strings.ToLower(strings.TrimSpace(header[:eq]))
		header = header[eq+1:]
		if strings.HasPrefix(header, `"`) {
			header = header[1:]
			end := strings.IndexByte(header, '"')
			if end < 0 {
				end = len(header)
			}
			out[key] = header[:end]
			header = header[end:]
		} else {
			end := strings.IndexByte(header, ',')
			if end < 0 {
				end = len(header)
			}
			out[key] = strings.TrimSpace(header[:end])
			header = header[end:]
		}
		if strings.HasPrefix(header, `"`) {
			header = header[1:]
		}
		if i := strings.IndexByte(header, ','); i >= 0 {
			header = header[i+1:]
		} else if len(header) > 0 && header[0] != ',' {
			// A quoted value ended at the last byte; there is no next item.
			break
		}
	}
	return out
}

func (a *registryAuth) exchange(ctx context.Context, challenge string) error {
	params := parseChallenge(challenge)
	realm := params["realm"]
	if realm == "" {
		return errors.New("仓库未返回认证地址")
	}
	target, err := url.Parse(realm)
	if err != nil || target.Scheme != "https" && target.Scheme != "http" || target.Host == "" || target.User != nil {
		return errors.New("仓库认证地址无效")
	}
	if a.tokenRealmOK != nil && !a.tokenRealmOK(target.Host) {
		return errors.New("仓库认证地址与仓库主机不一致")
	}
	q := target.Query()
	if v := params["service"]; v != "" {
		q.Set("service", v)
	}
	if v := params["scope"]; v != "" {
		q.Set("scope", v)
	}
	target.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, "GET", target.String(), nil)
	if err != nil {
		return errors.New("无法生成仓库认证请求")
	}
	req.SetBasicAuth(a.username, a.password)
	resp, err := a.client.Do(req)
	if err != nil {
		return errors.New("无法连接仓库认证服务")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("仓库认证服务返回 HTTP %d", resp.StatusCode)
	}
	var out struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return errors.New("仓库认证响应不可解析")
	}
	if out.Token != "" {
		a.token = out.Token
	} else {
		a.token = out.AccessToken
	}
	if a.token == "" {
		return errors.New("仓库未返回访问令牌")
	}
	return nil
}

func (a *registryAuth) do(ctx context.Context, method, target string, body []byte, contentType string) (*http.Response, error) {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, target, reader)
		if err != nil {
			return nil, errors.New("无法生成 Registry 请求")
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		a.set(req)
		resp, err := a.client.Do(req)
		if err != nil {
			return nil, errors.New("无法连接 Harbor Registry")
		}
		if resp.StatusCode == 401 {
			challenge := resp.Header.Get("Www-Authenticate")
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if err := a.exchange(ctx, challenge); err != nil {
				last = err
				continue
			}
			continue
		}
		return resp, nil
	}
	if last != nil {
		return nil, last
	}
	return nil, errors.New("Harbor Registry 认证失败")
}

func registryBlob(r *Request, auth *registryAuth, endpoint, repo, digest string, content []byte) error {
	ctx, cancel := context.WithTimeout(r.Context, 80*time.Second)
	defer cancel()
	blobURL := artifactURL(endpoint, "v2", repo, "blobs", "sha256:"+digest)
	resp, err := auth.do(ctx, "HEAD", blobURL, nil, "")
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64))
	_ = resp.Body.Close()
	if resp.StatusCode == 200 {
		return nil
	}
	if resp.StatusCode != 404 {
		return fmt.Errorf("Harbor 查询 blob 返回 HTTP %d", resp.StatusCode)
	}
	resp, err = auth.do(ctx, "POST", artifactURL(endpoint, "v2", repo, "blobs", "uploads")+"/", nil, "")
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	location := resp.Header.Get("Location")
	baseURL := resp.Request.URL
	_ = resp.Body.Close()
	if resp.StatusCode != 202 || location == "" {
		return fmt.Errorf("Harbor 创建上传返回 HTTP %d", resp.StatusCode)
	}
	target, err := baseURL.Parse(location)
	if err != nil {
		return errors.New("Harbor 上传地址无效")
	}
	query := target.Query()
	query.Set("digest", "sha256:"+digest)
	target.RawQuery = query.Encode()
	resp, err = auth.do(ctx, "PUT", target.String(), content, "application/octet-stream")
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode != 201 && resp.StatusCode != 202 {
		return fmt.Errorf("Harbor 上传 blob 返回 HTTP %d", resp.StatusCode)
	}
	resp, err = auth.do(ctx, "HEAD", blobURL, nil, "")
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("Harbor 回读 blob 返回 HTTP %d", resp.StatusCode)
	}
	return nil
}

func pushHarborOCI(r *Request, cfg artifactRepo, file M, content []byte, tag, secret string) (M, error) {
	client, err := artifactHTTPClient(cfg)
	if err != nil {
		return nil, err
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		tag = Str(file, "name")
		if cfg.Prefix != "" {
			tag = cfg.Prefix + "-" + tag
		}
	}
	if !harborTagRE.MatchString(tag) {
		return nil, errors.New("OCI Tag 不合法，请配置 Tag 前缀或指定 tag")
	}
	auth := &registryAuth{client: client, username: cfg.Username, password: secret}
	endpoint, err := url.Parse(cfg.Endpoint)
	if err != nil {
		return nil, errors.New("Harbor 地址无效")
	}
	auth.tokenRealmOK = func(host string) bool { return strings.EqualFold(host, endpoint.Host) }
	digest := artifactDigest(content)
	if err := registryBlob(r, auth, cfg.Endpoint, cfg.Target, digest, content); err != nil {
		return nil, err
	}
	configBlob := []byte("{}")
	configDigest := artifactDigest(configBlob)
	if err := registryBlob(r, auth, cfg.Endpoint, cfg.Target, configDigest, configBlob); err != nil {
		return nil, err
	}
	manifest, err := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"artifactType":  "application/vnd.aiops.artifact.v1",
		"config": map[string]any{
			"mediaType": "application/vnd.oci.empty.v1+json",
			"digest":    "sha256:" + configDigest,
			"size":      len(configBlob),
		},
		"layers": []any{map[string]any{
			"mediaType": "application/vnd.aiops.artifact.v1",
			"digest":    "sha256:" + digest,
			"size":      len(content),
			"annotations": map[string]string{
				"org.opencontainers.image.title": Str(file, "name"),
			},
		}},
	})
	if err != nil {
		return nil, errors.New("无法生成 OCI 清单")
	}
	ctx, cancel := context.WithTimeout(r.Context, 80*time.Second)
	defer cancel()
	manifestURL := artifactURL(cfg.Endpoint, "v2", cfg.Target, "manifests", tag)
	resp, err := auth.do(ctx, "PUT", manifestURL, manifest, "application/vnd.oci.image.manifest.v1+json")
	if err != nil {
		return nil, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode != 201 && resp.StatusCode != 200 {
		return nil, fmt.Errorf("Harbor 写入 OCI 清单返回 HTTP %d", resp.StatusCode)
	}
	resp, err = auth.do(ctx, "HEAD", manifestURL, nil, "")
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Harbor 回读 OCI 清单返回 HTTP %d", resp.StatusCode)
	}
	return M{"provider": "harbor-oci", "url": manifestURL, "digest": digest, "manifest": Digest(manifest), "tag": tag, "status": resp.StatusCode}, nil
}

func pushArtifact(r *Request) any {
	var in struct {
		Repo string `json:"repo_id"`
		Tag  string `json:"tag"`
	}
	input(r, &in)
	file := artifact(r, r.Resource, false)
	project := r.Get("project", Str(file, "project_id"), "upload")
	var cfg *artifactRepo
	for _, item := range artifactReposOf(project) {
		if item.ID == in.Repo {
			copy := item
			cfg = &copy
			break
		}
	}
	if cfg == nil {
		Fail(404, "artifact_repo", "制品仓库配置不存在或不可见")
	}
	content := verifyArtifact(r, file)
	secret := artifactAuth(r, project, *cfg)
	var result M
	var err error
	switch cfg.Provider {
	case "nexus-raw":
		result, err = pushNexusRaw(r, *cfg, file, content, secret)
	case "harbor-oci":
		result, err = pushHarborOCI(r, *cfg, file, content, in.Tag, secret)
	default:
		err = errors.New("不支持的制品仓库类型")
	}
	if err != nil {
		Fail(502, "artifact_repo", "外部制品仓库推送失败："+err.Error())
	}
	result["artifact_id"] = r.Resource
	result["repo_id"] = cfg.ID
	result["repo_name"] = cfg.Name
	result["sha256"] = artifactDigest(content)
	return result
}
