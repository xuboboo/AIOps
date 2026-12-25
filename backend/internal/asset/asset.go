package asset

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var hostRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var baseKinds = []string{"server", "database", "middleware", "application"}
var environments = []string{"开发", "测试", "集成", "预发布", "生产", "灾备", "客户现场", "公共基础"}

type Asset struct {
	Group       string   `json:"group_id"`
	Name        string   `json:"name"`
	Environment string   `json:"environment"`
	Address     string   `json:"address"`
	Network     string   `json:"network"`
	Port        int      `json:"port"`
	Subtype     string   `json:"subtype"`
	Region      string   `json:"region"`
	OS          string   `json:"os"`
	Tags        []string `json:"tags"`
	Server      string   `json:"server_id"`
	Owner       string   `json:"owner"`
	Note        string   `json:"note"`
	State       string   `json:"state"`
	Revision    int      `json:"revision"`
	Test        bool     `json:"test"`
}

func host(value string) string {
	h := strings.TrimRight(strings.ToLower(Text(value, 253)), ".")
	if ip, err := netip.ParseAddr(h); err == nil {
		Require(ip.Zone() == "" && !ip.IsUnspecified() && !ip.IsMulticast(), "地址不可用")
		return ip.Unmap().String()
	}
	for _, part := range strings.Split(h, ".") {
		Require(hostRE.MatchString(part), "主机名或 IP 格式无效")
	}
	return h
}
func unique(seq []string, maxItems int) []string {
	Require(len(seq) <= maxItems, "项目数量超限")
	out := []string{}
	for _, s := range seq {
		v := Text(s, 80)
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
func checkEnvironment(r *Request, env string) {
	if !slices.Contains(environments, env) {
		v := r.Get("environment", env, "read")
		Check(v.State == "active", "环境不可用")
	}
}
func (a *Asset) validate(r *Request, kind string) string {
	a.Name = Text(a.Name, 120)
	a.Address = host(a.Address)
	if a.Port == 0 && kind == "server" {
		a.Port = 22
	}
	Require(a.Port >= 1 && a.Port <= 65535, "端口范围 1–65535")
	a.Network = Text(a.Network, 64)
	a.Subtype = Text(a.Subtype, 60)
	a.Tags = unique(a.Tags, 30)
	if a.State == "" {
		a.State = "active"
	}
	Require(OneOf(a.State, "active", "maintenance", "retired"), "不支持的生命周期状态")
	Require(len(a.Note) < 2048 && len(a.Region) <= 128 && len(a.Owner) <= 128, "属性超长")
	checkEnvironment(r, a.Environment)
	if a.Server != "" {
		Require(kind != "server", "主机不能重复关联主机")
		target := r.Get("server", a.Server, "read")
		Check(target.State == "active" && Str(target.Data, "environment") == a.Environment, "关联主机环境或状态不匹配")
	}
	// Host identity is independent of environment, OS, name and management port.
	if kind == "server" {
		return r.Key(a.Network, a.Address)
	}
	return r.Key(a.Network, a.Address, strconv.Itoa(a.Port), a.Subtype, a.Name)
}
func (a Asset) data() M {
	v := Map(a)
	for _, k := range []string{"group_id", "name", "revision", "state"} {
		delete(v, k)
	}
	return v
}

// readable reports whether the caller may read each of the named records, in
// the group that owns it. One query and one authorization cover the whole list.
func readable(r *Request, kinds, ids []string) map[string]bool {
	seq := r.Candidates(kinds, "id=ANY($2::text[])", ids)
	keys := make([]p.Item, len(seq))
	for i, v := range seq {
		keys[i] = r.Item(v.Kind, "read", v.ID)
	}
	x := r.Index(keys)
	out := make(map[string]bool, len(seq))
	for _, v := range seq {
		out[v.ID] = Owned(x[r.Item(v.Kind, "read", v.ID)], v.Group)
	}
	return out
}

// reveal hides the host of every asset whose host the caller may not read.
func reveal(r *Request, seq []Record) []Record {
	ids := []string{}
	for _, v := range seq {
		if id := Str(v.Data, "server_id"); id != "" {
			ids = append(ids, id)
		}
	}
	ok := readable(r, []string{"server"}, ids)
	for i, v := range seq {
		if id := Str(v.Data, "server_id"); id != "" && !ok[id] {
			delete(seq[i].Data, "server_id")
		}
	}
	return seq
}
func visibleAsset(r *Request, v Record) Record { return reveal(r, []Record{v})[0] }

// named lists the records a caller selected by identifier instead of by
// paging. Without a selection every record is eligible.
func named(r *Request) []string {
	var ids []string
	if raw := r.Query("ids"); raw != "" {
		for _, id := range strings.Split(raw, ",") {
			Require(IsID(id), "资源标识无效")
			ids = append(ids, id)
		}
		Require(len(ids) <= 100, "一次最多按标识读取 100 条记录")
	}
	return ids
}
func matching(r *Request, kinds []string) []Record {
	q := strings.ToLower(r.Query("q"))
	seq := r.Candidates(kinds, `strpos(lower(name||' '||coalesce(data->>'address','')||' '||coalesce(data->>'tags','')), $2)>0
  AND ($3='' OR data->>'environment'=$3) AND ($4='' OR state=$4) AND ($5='' OR group_id=$5)
  AND ($6='' OR kind=$6) AND ($7::text[] IS NULL OR id=ANY($7::text[]))`, q, r.Query("environment"), r.Query("state"), r.Query("group"), r.Query("kind"), named(r))
	return reveal(r, r.Filter(seq, "read"))
}
func affected(r *Request, id string) bool {
	return r.Exists(`SELECT 1 FROM usages WHERE resource_id=$1 UNION ALL SELECT 1 FROM records
  WHERE deleted_at IS NULL AND id<>$1 AND (data->>'server_id'=$1 OR data->>'resource_id'=$1 OR data->>'environment'=$1
  OR data->'members' ? $1 OR EXISTS(SELECT 1 FROM jsonb_array_elements(data->'dependencies') d WHERE d->>'id'=$1))`, id)
}
func Configure(s *Server) {
	for _, kind := range baseKinds {
		path := kind + "s"
		s.API("GET", path, kind+".list", func(r *Request) any { return r.Paginate(matching(r, []string{kind})) })
		s.API("GET", path+"/{id}", kind+".read", func(r *Request) any { return visibleAsset(r, r.Get(kind, r.Resource, "read")) })
		s.API("POST", path, kind+".create", func(r *Request) any {
			var v Asset
			r.Bind(&v)
			key := v.validate(r, kind)
			return r.Create(kind, v.Name, v.Group, key, v.State, v.data())
		})
		s.API("PUT", path+"/{id}", kind+".update", func(r *Request) any {
			var v Asset
			r.Bind(&v)
			old := r.Get(kind, r.Resource, "update")
			Check(old.Group == v.Group, "请通过移交流程变更归属")
			key := v.validate(r, kind)
			if old.State != v.State && v.State == "retired" {
				Check(!affected(r, old.ID), "仍存在业务、账号、集合或作业引用")
			}
			r.Exec("UPDATE records SET natural_key=$1 WHERE id=$2", key, old.ID)
			old.Name = v.Name
			old.State = v.State
			old.Data = v.data()
			return r.Save(old, v.Revision)
		})
	}
	s.API("GET", "resources", "resource.list", func(r *Request) any { return r.Paginate(matching(r, baseKinds)) })
	s.API("GET", "resources/{id}", "resource.read", func(r *Request) any {
		v := r.Get("", r.Resource, "read")
		Visible(slices.Contains(baseKinds, v.Kind))
		historical, ok := r.At(v, parseCutoff(r))
		Visible(ok && historical.Group == v.Group)
		return visibleAsset(r, historical)
	})
	s.API("GET", "resources/{id}/history", "resource.history", func(r *Request) any {
		v := r.Get("", r.Resource, "read")
		Visible(slices.Contains(baseKinds, v.Kind))
		return r.Paginate(reveal(r, r.History(v)))
	})
	s.API("DELETE", "resources/{id}", "resource.delete", func(r *Request) any {
		v := r.Get("", r.Resource, "delete")
		Visible(v.Kind != "account")
		Check(!affected(r, v.ID), "仍有引用，请解除关联后再删除")
		r.Retire(v)
		return nil
	})
	s.API("POST", "resources/{id}/transfer", "resource.transfer", func(r *Request) any {
		var in struct {
			Target string `json:"target_group_id"`
		}
		r.Bind(&in)
		v := r.Get("", r.Resource, "transfer")
		Visible(slices.Contains(baseKinds, v.Kind))
		Check(!r.Exists("SELECT 1 FROM records WHERE kind='account' AND data->>'resource_id'=$1 AND deleted_at IS NULL", v.ID), "请先解除关联账号")
		r.Transfer(v, in.Target)
		return nil
	})
	s.API("GET", "environments", "environment.list", func(r *Request) any { return M{"builtins": environments, "items": r.ListRecords("environment")} })
	s.API("POST", "environments", "environment.create", func(r *Request) any {
		var in struct {
			Name  string
			Group string `json:"group_id"`
		}
		r.Bind(&in)
		in.Name = Text(in.Name, 60)
		Check(!slices.Contains(environments, in.Name), "内置环境已存在")
		return r.Create("environment", in.Name, in.Group, r.Key(in.Name), "active", M{})
	})
	importRoutes(s)
	businessRoutes(s)
	collectionRoutes(s)
	accountRoutes(s)
	attestationRoutes(s)
	s.Service("POST", "collections/verify", "collection.recheck", verifyMembers)
	s.Service("POST", "execution/verify", "resource.recheck", verifyEndpoint)
}

func parseCutoff(r *Request) time.Time {
	if r.Query("as_of") == "" {
		return time.Time{}
	}
	cutoff, err := time.Parse(time.RFC3339Nano, r.Query("as_of"))
	Require(err == nil && !cutoff.After(Now().Add(time.Minute)), "截止时间无效")
	return cutoff
}
func entry(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	Require(err == nil && u.Host != "" && OneOf(u.Scheme, "http", "https") && u.User == nil && u.RawQuery == "" && u.Fragment == "", "业务入口需要无密钥、无参数的 HTTP(S) 地址")
	u.Host = strings.ToLower(u.Host)
	return u.String()
}
