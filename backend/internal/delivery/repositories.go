package delivery

import (
	"crypto/x509"
	"net/url"
	"slices"
	"strings"

	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

type References struct {
	URL      string            `json:"url"`
	Branches map[string]string `json:"branches"`
	Tags     map[string]string `json:"tags"`
	Commits  []string          `json:"commits"`
	Latest   string            `json:"latest"`
}

func (v References) resolve(ref string) string {
	if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return v.Branches[name]
	}
	if name, ok := strings.CutPrefix(ref, "refs/tags/"); ok {
		return v.Tags[name]
	}
	if SHA.MatchString(ref) && slices.Contains(v.Commits, ref) {
		return ref
	}
	return ""
}
func same(r *Request, group string, items ...p.Item) {
	Permit(slices.Contains(r.Identity.Groups, group) && slices.Contains(r.Joint(items...).Groups, group))
}
func member(r *Request, g string) bool {
	return slices.Contains(r.Identity.Groups, g)
}

// allowed is judged from an authorization made for this one call.
func allowed(r *Request, g string, items ...p.Item) bool {
	return member(r, g) && r.Index(items).Held(g, items...)
}

// listing authorizes what every row needs in one request and reports whether
// the group of each row holds all of it. Rows in groups the caller does not
// belong to are never asked for, exactly as allowed would not ask for them.
func listing[T any](r *Request, rows []T, group func(T) string, items func(T) []p.Item) []bool {
	keys := []p.Item{}
	for _, row := range rows {
		if member(r, group(row)) {
			keys = append(keys, items(row)...)
		}
	}
	x := r.Index(keys)
	out := make([]bool, len(rows))
	for i, row := range rows {
		out[i] = member(r, group(row)) && x.Held(group(row), items(row)...)
	}
	return out
}
func guard(r *Request) {
	r.Action = "policy.block"
	r.Kind = "policy"
	Fail(400, "blocked", "已拦截、未执行。仓库内容、路径或步骤超出核准的构建范围")
}
func input(r *Request, v any) {
	defer func() {
		if e := recover(); e != nil {
			if ProblemFor(e).Status == 400 {
				guard(r)
			}
			panic(e)
		}
	}()
	r.Bind(v)
}
func createProject(r *Request) any {
	var v struct {
		Name  string
		Group string `json:"group_id"`
	}
	input(r, &v)
	v.Name = Text(v.Name, 100)
	return r.Create("project", v.Name, v.Group, r.Key(v.Group, v.Name), "active", M{})
}
func createApp(r *Request) any {
	var v struct {
		Name    string
		Project string `json:"project_id"`
	}
	input(r, &v)
	project := r.Get("project", v.Project, "read")
	same(r, project.Group, r.Item("project", "edit", v.Project))
	name := Text(v.Name, 96)
	return r.Create("application", name, project.Group, r.Key(project.ID, name), "active", M{"project_id": project.ID})
}
func git(r *Request, repo Record, access p.Access, operation string, body, out any) {
	var result p.Response
	query := p.Exchange{Access: access, Connection: Str(repo.Data, "connection_id"), Consumer: repo.Group, Operation: operation}
	if body != nil {
		query.Payload = JSON(body)
	}
	if access.Delegation != "" {
		r.System("connections/exchange", query, &result)
	} else {
		r.Platform("connections/exchange", query, &result)
	}
	Check(result.Provider == "git" && result.Status == 200 && result.Fingerprint != "", "请先配置经过核验的 Git 只读连接")
	if operation == "git_source" {
		Check(result.Fingerprint == repo.Data["fingerprint"], "镜像证书变化，需重新接入")
	}
	if repo.ID != "" {
		Check(repo.Data["fingerprint"] == result.Fingerprint, "仓库身份已变更")
	}
	repo.Data["fingerprint"] = result.Fingerprint
	Decode(result.Body, out)
}
func readRefs(r *Request, repo Record, access p.Access) References {
	if directRepo(repo) {
		return directRefs(r, repo)
	}
	var refs References
	git(r, repo, access, "git_refs", nil, &refs)
	Check(refs.URL == repo.Data["url"] && len(refs.Commits) > 0 && len(refs.Commits) <= 100, "仓库地址或历史范围不匹配")
	for _, group := range []map[string]string{refs.Branches, refs.Tags} {
		for key, hash := range group {
			Check(ValidRef(key) && SHA.MatchString(hash), "远端返回无效引用")
		}
	}
	for _, hash := range refs.Commits {
		Check(SHA.MatchString(hash), "远端返回无效版本")
	}
	return refs
}
func createRepo(r *Request) any {
	var v struct {
		URL, Alias, Branch string
		Project            string `json:"project_id"`
		Connection         string `json:"connection_id"`
		Auth               string `json:"auth"`
		Credential         string `json:"credential_id"`
		Username           string `json:"username"`
		SSHHostKey         string `json:"ssh_host_key"`
		CAPEM              string `json:"ca_pem"`
	}
	input(r, &v)
	v.Alias = Text(v.Alias, 80)
	project := r.Get("project", v.Project, "read")
	r.CanCreate("repository", project.Group)
	if v.Connection == "" {
		return createDirectRepo(r, v.URL, v.Alias, v.Branch, v.Auth, v.Credential, v.Username, v.SSHHostKey, v.CAPEM, project)
	}
	u, e := url.Parse(v.URL)
	Require(e == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && strings.HasSuffix(u.Path, ".git") && ValidRef(v.Branch), "需要不含密码与参数的 HTTPS Git 地址和有效分支")
	repo := Record{Group: project.Group, Data: M{"url": v.URL, "branch": v.Branch, "connection_id": v.Connection, "project_id": project.ID, "name": strings.TrimSuffix(u.Path[strings.LastIndex(u.Path, "/")+1:], ".git")}}
	refs := readRefs(r, repo, p.Access{Group: project.Group, Items: []p.Item{r.Item("project", "edit", v.Project)}})
	Check(refs.Branches[v.Branch] != "", "仓库没有所选分支")
	repo.Data["last_commit"] = refs.Branches[v.Branch]
	rec := r.Create("repository", v.Alias, project.Group, r.Key(v.Project, v.URL), "active", repo.Data)
	r.Platform("connections/lock", M{"id": rec.ID, "consumer": rec.Group, "connection_id": v.Connection, "attached": true}, nil)
	return rec
}

// createDirectRepo registers a real Git URL without an operator-managed
// adapter. The reference is attached while the creator is authenticated and
// removed again if the first read cannot prove the repository is reachable.
func createDirectRepo(r *Request, rawURL, alias, branch, auth, credential, username, hostKey, caPEM string, project Record) any {
	cleanURL, mode, ok := directURL(rawURL, auth)
	Require(ok && ValidRef(branch), "需要有效的 HTTP(S)/SSH Git 地址、有效分支和匹配的认证方式")
	if strings.HasPrefix(cleanURL, "git@") || strings.HasPrefix(cleanURL, "ssh://") {
		if username == "" {
			if strings.HasPrefix(cleanURL, "ssh://") {
				if u, err := url.Parse(cleanURL); err == nil && u.User != nil {
					username = u.User.Username()
				}
			} else if i := strings.Index(cleanURL, "@"); i > 0 {
				username = cleanURL[:i]
			}
		}
		hostKey = strings.TrimSpace(hostKey)
		if i := strings.IndexAny(hostKey, " \t"); i > 0 {
			hostKey = hostKey[:i]
		}
		Require(username != "" && sshFingerprint.MatchString(hostKey), "SSH 需要用户名与 SHA256 主机指纹")
	} else if hostKey != "" {
		Fail(400, "invalid", "HTTP(S) 仓库不接受 SSH 主机指纹")
	}
	if caPEM != "" {
		Require(len(caPEM) <= 64<<10 && !strings.Contains(caPEM, "PRIVATE KEY") && x509.NewCertPool().AppendCertsFromPEM([]byte(caPEM)), "CA 证书无效")
	}
	if mode == "none" {
		Require(credential == "" && username == "" && hostKey == "", "公开仓库不需要凭据或用户名")
	} else {
		Require(IsID(credential), "该认证方式需要选择平台托管凭据")
		if mode == "basic" {
			Require(username != "", "Basic 认证需要用户名")
		}
	}
	consumer := ""
	if credential != "" {
		consumer = "delivery-repo-" + NewID()
	}
	attached, success := false, false
	defer func() {
		if !success && attached {
			func() {
				defer func() { _ = recover() }()
				r.Platform("credentials/reference", M{"reference": "vault:" + credential, "group_id": project.Group, "consumer": consumer, "attached": false}, nil)
			}()
		}
	}()
	if credential != "" {
		r.Platform("credentials/reference", M{"reference": "vault:" + credential, "group_id": project.Group, "consumer": consumer, "attached": true}, nil)
		attached = true
	}
	u, e := url.Parse(cleanURL)
	name := ""
	if e == nil && u.Path != "" {
		name = pathBase(u.Path, ".git")
	}
	if name == "" {
		name = strings.TrimSuffix(cleanURL[strings.LastIndex(cleanURL, ":")+1:], ".git")
	}
	if name == "" {
		name = "repository"
	}
	repo := Record{Group: project.Group, Data: M{
		"url": cleanURL, "branch": branch, "project_id": project.ID, "name": name,
		"git_direct": true, "auth": mode, "credential_id": credential, "credential_consumer": consumer,
		"username": username, "ssh_host_key": hostKey, "ca_pem": caPEM,
	}}
	refs := readRefs(r, repo, p.Access{Group: project.Group, Items: []p.Item{r.Item("project", "edit", project.ID)}})
	Check(refs.Branches[branch] != "", "仓库没有所选分支")
	repo.Data["last_commit"] = refs.Branches[branch]
	rec := r.Create("repository", alias, project.Group, r.Key(project.ID, cleanURL), "active", repo.Data)
	success = true
	return rec
}

func pathBase(p, suffix string) string {
	p = strings.TrimSuffix(p, "/")
	name := p
	if i := strings.LastIndex(p, "/"); i >= 0 {
		name = p[i+1:]
	}
	return strings.TrimSuffix(name, suffix)
}
func repos(r *Request) any {
	seq := r.ListRecords("repository")
	ok := listing(r, seq, func(v Record) string { return v.Group }, func(v Record) []p.Item {
		return []p.Item{r.Item("project", "read", Str(v.Data, "project_id"))}
	})
	out := []Record{}
	for i, v := range seq {
		if ok[i] {
			out = append(out, v)
		}
	}
	return r.Paginate(out)
}
func repository(r *Request) any {
	v := r.Get("repository", r.Resource, "read")
	items := []p.Item{r.Item("repository", "read", v.ID), r.Item("project", "read", Str(v.Data, "project_id"))}
	same(r, v.Group, items...)
	refs := readRefs(r, v, p.Access{Group: v.Group, Items: items})
	return M{"repository": v, "refs": refs}
}
func options(r *Request) any {
	g := r.Query("group")
	var rows []M
	r.Platform("connections/options", M{"consumer": g, "group_id": g, "category": "other"}, &rows)
	out := []M{}
	for _, v := range rows {
		if v["provider"] == "git" && v["healthy"] == true {
			out = append(out, v)
		}
	}
	return out
}
func nodes(r *Request) any {
	v := r.Get("project", r.Resource, "read")
	var out []M
	r.Platform("nodes/options", M{"pool": "build", "group_id": v.Group, "target": r.Item("project", "build", v.ID)}, &out)
	return out
}
func owners(r *Request) any {
	v := r.Get("project", r.Resource, "read")
	return r.Recipients(r.Item("project", "read", v.ID), v.Group, "")
}
