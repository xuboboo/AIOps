package knowledge

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"sort"
	"strings"
	"time"
)

type libraryInput struct {
	Name, Description, Owner, State string
	Group                           string `json:"group_id"`
	Revision                        int
}

func saveLibrary(r *Request) any {
	var in libraryInput
	r.Bind(&in)
	in.Name = Text(in.Name, 100)
	if in.State == "" {
		in.State = "active"
	}
	Require(OneOf(in.State, "active", "disabled") && len(in.Description) <= 1024, "库状态或描述无效")
	if r.Resource == "" {
		return r.Create("library", in.Name, in.Group, r.Key(in.Group, in.Name), in.State, M{"description": in.Description, "owner": in.Owner})
	}
	v := r.Get("library", r.Resource, "manage")
	Check(v.Group == in.Group, "不可直接更换归属")
	v.Name = in.Name
	v.State = in.State
	v.Data["description"] = in.Description
	v.Data["owner"] = in.Owner
	r.Exec("UPDATE records SET natural_key=$1 WHERE id=$2", r.Key(in.Group, in.Name), v.ID)
	return r.Save(v, in.Revision)
}

type scope struct {
	library Record
	groups  []string
	folders map[string]M
}

func access(r *Request, id, action string) scope {
	v := r.Get("library", id, "read")
	Visible(v.State == "active")
	items := []string{"read"}
	if action != "read" {
		items = append(items, action)
	}
	ds := r.CheckRecord(v, items[0])
	if len(items) > 1 {
		ds = r.Joint(r.Item("library", "read", id), r.Item("library", action, id))
	}
	sc := scope{v, ds.Groups, map[string]M{}}
	for _, f := range r.Rows("SELECT id,name,parent,restricted_to,position,version FROM folders WHERE library_id=$1 AND deleted_at IS NULL", id) {
		sc.folders[Str(f, "id")] = f
	}
	return sc
}
func restrict(groups, allowed []string) []string {
	if len(allowed) == 0 {
		return groups
	}
	out := []string{}
	for _, g := range groups {
		if slices.Contains(allowed, g) {
			out = append(out, g)
		}
	}
	return out
}
func (sc scope) path(id string, own []string) (string, bool) {
	labels := []string{}
	groups := restrict(sc.groups, own)
	for id != "" {
		node, ok := sc.folders[id]
		if !ok || len(labels) >= 12 {
			return "", false
		}
		labels = append(labels, Str(node, "name"))
		groups = restrict(groups, Strings(node, "restricted_to"))
		id = Str(node, "parent")
	}
	slices.Reverse(labels)
	return strings.Join(labels, " / "), len(groups) > 0
}
func (sc scope) docs(r *Request, trash bool) []M {
	rows := r.Rows(`SELECT d.*,v.author,v.available_at,(v.object->>'bytes')::int AS bytes
 FROM documents d JOIN versions v ON d.id=v.document AND d.version=v.version
 WHERE d.library_id=$1 AND (d.deleted_at IS NOT NULL)=$2 ORDER BY position,d.name`, sc.library.ID, trash)
	out := []M{}
	for _, doc := range rows {
		if path, ok := sc.path(Str(doc, "folder"), Strings(doc, "restricted_to")); ok {
			doc["path"] = path
			out = append(out, doc)
		}
	}
	return out
}
func (sc scope) doc(r *Request, id string, trash, lock bool) M {
	q := "SELECT * FROM documents WHERE id=$1 AND library_id=$2 AND (deleted_at IS NOT NULL)=$3"
	if lock {
		q += " FOR UPDATE"
	}
	doc := r.One(q, id, sc.library.ID, trash)
	path, ok := sc.path(Str(doc, "folder"), Strings(doc, "restricted_to"))
	Visible(ok)
	doc["path"] = path
	return doc
}
func list(r *Request) any {
	seq := r.ListRecords("library")
	out := []Record{}
	for _, v := range seq {
		if v.State != "active" {
			if len(r.Filter([]Record{v}, "manage")) == 0 {
				continue
			}
		} else {
			sc := access(r, v.ID, "read")
			docs := sc.docs(r, false)
			v.Data["documents"] = len(docs)
			var size int64
			for _, d := range docs {
				size += int64(d["bytes"].(int32))
			}
			v.Data["current_bytes"] = size
		}
		p := r.Rows("SELECT favorite,recent FROM personal WHERE subject=$1 AND library_id=$2", r.Subject, v.ID)
		if len(p) > 0 {
			v.Data["favorite"] = p[0]["favorite"]
			v.Data["recent"] = p[0]["recent"]
		}
		if r.Query("favorites") == "1" && v.Data["favorite"] != true {
			continue
		}
		if r.Query("recent") == "1" && v.Data["recent"] == nil {
			continue
		}
		if r.Query("managed") == "1" && len(r.Filter([]Record{v}, "manage")) == 0 {
			continue
		}
		if r.Query("shared") == "1" && slices.Contains(r.Identity.Groups, v.Group) {
			continue
		}
		if r.Query("business_id") != "" {
			Require(IsID(r.Query("business_id")), "业务标识无效")
			var biz Record
			r.Read("asset", "/businesses/"+r.Query("business_id"), &biz)
			if !r.Exists("SELECT 1 FROM library_links WHERE library_id=$1 AND business_id=$2", v.ID, biz.ID) {
				continue
			}
		}
		out = append(out, v)
	}
	return r.Paginate(out)
}
func library(r *Request) any {
	sc := access(r, r.Resource, "read")
	trash := r.Query("trash") == "1"
	if trash {
		sc = access(r, r.Resource, "manage")
	}
	folders := []M{}
	for id, f := range sc.folders {
		if p, ok := sc.path(id, nil); ok {
			f["path"] = p
			folders = append(folders, f)
		}
	}
	sort.Slice(folders, func(i, j int) bool {
		if folders[i]["position"] == folders[j]["position"] {
			return Str(folders[i], "path") < Str(folders[j], "path")
		}
		return folders[i]["position"].(int32) < folders[j]["position"].(int32)
	})
	docs := sc.docs(r, trash)
	return M{"library": sc.library, "folders": folders, "documents": docs}
}
func personal(r *Request) any {
	var in struct{ Favorite *bool }
	r.Bind(&in)
	access(r, r.Resource, "read")
	r.Exec(`INSERT INTO personal(subject,library_id,favorite,recent) VALUES($1,$2,coalesce($3::boolean,false),now())
 ON CONFLICT(subject,library_id) DO UPDATE SET favorite=coalesce($3,personal.favorite),recent=now()`, r.Subject, r.Resource, in.Favorite)
	return nil
}
func checkedRestrictions(r *Request, groups []string) []string {
	out := []string{}
	for _, g := range groups {
		Permit(IsID(g) && slices.Contains(r.Identity.Groups, g))
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out
}
func folder(r *Request) any {
	var in struct {
		Name, Parent      string
		Position, Version int
		Groups            []string `json:"restricted_to"`
	}
	r.Bind(&in)
	sc := access(r, r.Resource, "manage")
	_, ok := sc.path(in.Parent, nil)
	Visible(ok)
	in.Name = Text(in.Name, 96)
	Require(!strings.ContainsAny(in.Name, "/\\"), "目录名不能包含斜线")
	groups := checkedRestrictions(r, in.Groups)
	id := r.Param("folder")
	if id == "" {
		id = NewID()
		r.Exec("INSERT INTO folders(id,library_id,parent,name,position,restricted_to) VALUES($1,$2,$3,$4,$5,$6)", id, r.Resource, in.Parent, in.Name, in.Position, groups)
	} else {
		_, ok = sc.path(id, nil)
		Visible(ok)
		Check(sc.folders[id]["parent"] == in.Parent, "跨目录移动可能扩大授权，请保留原父目录")
		Check(r.Exec(`UPDATE folders SET name=$1,position=$2,restricted_to=$3,version=version+1 WHERE id=$4 AND library_id=$5 AND version=$6`, in.Name, in.Position, groups, id, r.Resource, in.Version) > 0, "目录版本已变化")
	}
	return M{"id": id}
}
func link(r *Request) any {
	var in struct {
		Business string `json:"business_id"`
		Attached bool
	}
	r.Bind(&in)
	sc := access(r, r.Resource, "manage")
	Require(IsID(in.Business), "业务标识无效")
	if in.Attached {
		var b Record
		r.Read("asset", "/businesses/"+in.Business, &b)
		Require(b.State == "active", "业务未启用")
		r.Exec("INSERT INTO library_links(library_id,business_id,environment) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", sc.library.ID, b.ID, b.Data["environment"])
	} else {
		r.Exec("DELETE FROM library_links WHERE library_id=$1 AND business_id=$2", sc.library.ID, in.Business)
	}
	return nil
}
func Configure(s *Server) {
	s.RequireStorage()
	s.API("GET", "libraries", "library.list", list)
	s.API("GET", "libraries/{id}", "library.read", library)
	s.API("POST", "libraries", "library.create", saveLibrary)
	s.API("PUT", "libraries/{id}", "library.update", saveLibrary)
	s.API("PUT", "libraries/{id}/personal", "library.personal", personal)
	s.API("PUT", "libraries/{id}/business", "library.link", link)
	s.API("POST", "libraries/{id}/folders", "folder.create", folder)
	s.API("PUT", "libraries/{id}/folders/{folder}", "folder.update", folder)
	s.API("GET", "search", "library.search", search)
	s.API("GET", "libraries/{id}/documents/{doc}/location", "document.locate", locate)
	documentRoutes(s)
	modelRoutes(s)
}
func asOf(r *Request) time.Time {
	if r.Query("as_of") == "" {
		return Now()
	}
	t, err := time.Parse(time.RFC3339Nano, r.Query("as_of"))
	Require(err == nil && !t.After(Now()), "时间截点无效")
	return t
}
