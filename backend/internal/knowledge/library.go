package knowledge

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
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

// newScope is what a caller holding the library in the given groups may reach
// inside it: the folders they can pass through, and so the documents below.
func newScope(r *Request, v Record, groups []string) scope {
	sc := scope{library: v, groups: groups, folders: map[string]M{}}
	for _, f := range r.Rows("SELECT id,name,parent,restricted_to,position,version FROM folders WHERE library_id=$1 AND deleted_at IS NULL", v.ID) {
		sc.folders[Str(f, "id")] = f
	}
	return sc
}

// readScopes is the read scope of every listed library at once, by identifier.
// The caller holds each library in the groups of its decision, and one query
// reads the folders of all of them.
func readScopes(r *Request, seq []Record, x Indexed) map[string]*scope {
	ids, byLibrary := make([]string, len(seq)), make(map[string]*scope, len(seq))
	for i, v := range seq {
		ids[i] = v.ID
		byLibrary[v.ID] = &scope{library: v, groups: x[r.Item("library", "read", v.ID)].Groups, folders: map[string]M{}}
	}
	for _, f := range r.Rows("SELECT library_id,id,name,parent,restricted_to,position,version FROM folders WHERE library_id=ANY($1::text[]) AND deleted_at IS NULL", ids) {
		if sc := byLibrary[Str(f, "library_id")]; sc != nil {
			sc.folders[Str(f, "id")] = f
		}
	}
	return byLibrary
}
func access(r *Request, id, action string) scope {
	v := r.Get("library", id, "read")
	Visible(v.State == "active")
	ds := r.CheckRecord(v, "read")
	if action != "read" {
		ds = r.Joint(r.Item("library", "read", id), r.Item("library", action, id))
	}
	return newScope(r, v, ds.Groups)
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
	return sc.reachable(r.Rows(`SELECT d.*,v.author,v.available_at,(v.object->>'bytes')::int AS bytes
 FROM documents d JOIN versions v ON d.id=v.document AND d.version=v.version
 WHERE d.library_id=$1 AND (d.deleted_at IS NOT NULL)=$2 ORDER BY position,d.name`, sc.library.ID, trash))
}

// reachable keeps the documents the caller may pass into, in the order given.
func (sc scope) reachable(docs []M) []M {
	out := []M{}
	for _, doc := range docs {
		if path, ok := sc.path(Str(doc, "folder"), Strings(doc, "restricted_to")); ok {
			doc["path"] = path
			out = append(out, doc)
		}
	}
	return out
}

// documentsOf is what docs gives for every scoped library, read in one query
// and kept in the same order within each library.
func documentsOf(r *Request, byLibrary map[string]*scope) map[string][]M {
	ids := make([]string, 0, len(byLibrary))
	for id := range byLibrary {
		ids = append(ids, id)
	}
	out := map[string][]M{}
	if len(ids) == 0 {
		return out
	}
	rows := r.Rows(`SELECT d.*,v.author,v.available_at,(v.object->>'bytes')::int AS bytes
 FROM documents d JOIN versions v ON d.id=v.document AND d.version=v.version
 WHERE d.library_id=ANY($1::text[]) AND d.deleted_at IS NULL ORDER BY d.library_id,position,d.name`, ids)
	for _, row := range rows {
		if sc := byLibrary[Str(row, "library_id")]; sc != nil {
			out[sc.library.ID] = append(out[sc.library.ID], sc.reachable([]M{row})...)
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
	managed := r.Query("managed") == "1"
	// Reading every library, and managing those that need it, is authorized
	// once for the whole listing, exactly as its folders, documents and the
	// caller's own marks are each read once.
	keys := make([]p.Item, 0, 2*len(seq))
	active, ids := []Record{}, make([]string, len(seq))
	for i, v := range seq {
		ids[i] = v.ID
		keys = append(keys, r.Item("library", "read", v.ID))
		if v.State != "active" || managed {
			keys = append(keys, r.Item("library", "manage", v.ID))
		}
		if v.State == "active" {
			active = append(active, v)
		}
	}
	x := r.Index(keys)
	docs := documentsOf(r, readScopes(r, active, x))
	marks, linked := map[string]M{}, map[string]bool{}
	for _, row := range r.Rows("SELECT library_id,favorite,recent FROM personal WHERE subject=$1 AND library_id=ANY($2::text[])", r.Subject, ids) {
		marks[Str(row, "library_id")] = row
	}
	var business Record
	if r.Query("business_id") != "" {
		Require(IsID(r.Query("business_id")), "业务标识无效")
		r.Read("asset", "/businesses/"+r.Query("business_id"), &business)
		for _, row := range r.Rows("SELECT library_id FROM library_links WHERE business_id=$1 AND library_id=ANY($2::text[])", business.ID, ids) {
			linked[Str(row, "library_id")] = true
		}
	}
	out := []Record{}
	for _, v := range seq {
		if v.State != "active" && !Owned(x[r.Item("library", "manage", v.ID)], v.Group) {
			continue
		}
		if v.State == "active" {
			var size int64
			for _, d := range docs[v.ID] {
				size += int64(d["bytes"].(int32))
			}
			v.Data["documents"] = len(docs[v.ID])
			v.Data["current_bytes"] = size
		}
		if m, ok := marks[v.ID]; ok {
			v.Data["favorite"] = m["favorite"]
			v.Data["recent"] = m["recent"]
		}
		if r.Query("favorites") == "1" && v.Data["favorite"] != true {
			continue
		}
		if r.Query("recent") == "1" && v.Data["recent"] == nil {
			continue
		}
		if managed && !Owned(x[r.Item("library", "manage", v.ID)], v.Group) {
			continue
		}
		if r.Query("shared") == "1" && slices.Contains(r.Identity.Groups, v.Group) {
			continue
		}
		if business.ID != "" && !linked[v.ID] {
			continue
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
