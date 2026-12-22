package knowledge

import (
	"fmt"
	"github.com/xuboboo/AIOps/backend/pkg/infra"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"strings"
	"unicode/utf8"
)

type input struct {
	Name, Format, Text, Folder, Summary string
	Base, Position, Restore             int
	Groups                              []string `json:"restricted_to"`
}

func validText(body string) {
	Require(utf8.ValidString(body) && !strings.ContainsRune(body, 0) && len(body) <= 2<<20 && strings.TrimSpace(body) != "" && strings.Count(body, "\n") < 65536, "仅接受 2 MiB、65536 行以内的非空 UTF-8 文本")
}
func original(r *Request, id string, v int) M {
	row := r.One("SELECT title,author,summary,object,available_at FROM versions WHERE document=$1 AND version=$2", id, v)
	ref := As[infra.Object](row["object"])
	delete(row, "object")
	row["text"] = string(r.Storage().Get(r, ref))
	row["version"] = v
	row["digest"] = ref.Digest
	return row
}
func readDoc(r *Request) any {
	action := "read"
	if r.Query("download") == "1" {
		action = "download"
		r.Action = "document.download"
	}
	sc := access(r, r.Resource, action)
	id := r.Param("doc")
	doc := sc.doc(r, id, false, false)
	v := r.Int("version", int(doc["version"].(int32)), 1, 1<<30)
	version := original(r, id, v)
	if r.Query("as_of") != "" {
		Visible(r.Exists("SELECT 1 FROM versions WHERE document=$1 AND version=$2 AND available_at<=$3", id, v, asOf(r)))
	}
	return M{"document": doc, "version": version, "history": r.Rows("SELECT title,author,summary,version,available_at,(object->>'bytes')::int AS bytes FROM versions WHERE document=$1 ORDER BY version DESC", id),
		"attachments": r.Rows("SELECT name,id,created_at,(object->>'bytes')::int AS bytes FROM attachments WHERE document=$1 ORDER BY created_at DESC", id)}
}
func saveDoc(r *Request) any {
	var in input
	r.Bind(&in)
	sc := access(r, r.Resource, "write")
	id := r.Param("doc")
	v := 1
	if id == "" {
		Require(in.Base == 0 && in.Restore == 0, "新建文档不应指定历史版本")
		id = NewID()
		_, ok := sc.path(in.Folder, nil)
		Visible(ok)
		if in.Format == "" {
			in.Format = "md"
		}
		Require(OneOf(in.Format, "md", "txt"), "尚未验证此格式")
		in.Name = Text(in.Name, 160)
		Require(!strings.ContainsAny(in.Name, "/\\"), "标题不能含斜线")
		groups := checkedRestrictions(r, in.Groups)
		if len(groups) > 0 {
			_, ok = sc.path(in.Folder, groups)
			Permit(ok)
		}
		r.Exec("INSERT INTO documents(id,name,library_id,folder,version,format,position,restricted_to) VALUES($1,$2,$3,$4,1,$5,$6,$7)", id, in.Name, r.Resource, in.Folder, in.Format, in.Position, groups)
		r.Status = 201
	} else {
		doc := sc.doc(r, id, false, true)
		v = int(doc["version"].(int32)) + 1
		Check(v == in.Base+1, "已有新版，请查看差异后再保存")
		Require(in.Folder == "" || in.Folder == doc["folder"], "请通过移动预览调整目录")
		Require(in.Groups == nil, "请通过共享设置调整可见范围")
		in.Format = Str(doc, "format")
		if in.Restore > 0 {
			ver := original(r, id, in.Restore)
			in.Text = Str(ver, "text")
			in.Name = Str(ver, "title")
			in.Summary = fmt.Sprintf("恢复 V%d", in.Restore)
			r.Action = "document.restore"
		}
		if in.Name == "" {
			in.Name = Str(doc, "name")
		}
		in.Name = Text(in.Name, 160)
		Require(!strings.ContainsAny(in.Name, "/\\"), "标题不能含斜线")
		r.Exec("UPDATE documents SET name=$1,version=$2,updated_at=clock_timestamp() WHERE id=$3", in.Name, v, id)
	}
	validText(in.Text)
	Require(len(in.Summary) <= 500, "修改说明过长")
	if v > 1 {
		Check(!r.Exists("SELECT 1 FROM versions WHERE document=$1 AND version=$2 AND title=$3 AND object->>'digest'=$4", id, v-1, in.Name, Hash(in.Text)), "内容与当前版本相同")
	}
	ref := r.Storage().Put(r, "document", id, []byte(in.Text))
	r.Exec("INSERT INTO versions(document,version,title,author,summary,object) VALUES($1,$2,$3,$4,$5,$6)", id, v, in.Name, r.Subject, in.Summary, ref)
	reindex(r, id, v, in.Format, in.Text)
	r.Exec("UPDATE versions SET available_at=clock_timestamp() WHERE document=$1 AND version=$2", id, v)
	r.Exec("DELETE FROM drafts WHERE subject=$1 AND library_id=$2 AND document=$3", r.Subject, r.Resource, id)
	return M{"id": id, "version": v, "digest": ref.Digest, "state": "ready"}
}
func trashDoc(r *Request) any {
	recoverDoc := r.R.Method == "POST"
	action := "write"
	if recoverDoc {
		action = "manage"
	}
	sc := access(r, r.Resource, action)
	id := r.Param("doc")
	sc.doc(r, id, recoverDoc, true)
	if recoverDoc {
		r.Exec("UPDATE documents SET deleted_at=NULL,deleted_by=NULL,updated_at=clock_timestamp() WHERE id=$1", id)
	} else {
		r.Exec("UPDATE documents SET deleted_at=clock_timestamp(),deleted_by=$1 WHERE id=$2", r.Subject, id)
		r.Exec("DELETE FROM drafts WHERE document=$1", id)
	}
	return nil
}
func draft(r *Request) any {
	sc := access(r, r.Resource, "write")
	id := r.Param("doc")
	sc.doc(r, id, false, r.R.Method != "GET")
	if r.R.Method == "GET" {
		seq := r.Rows("SELECT object,base,updated_at FROM drafts WHERE subject=$1 AND library_id=$2 AND document=$3", r.Subject, r.Resource, id)
		if len(seq) == 0 {
			return M{"exists": false}
		}
		row := seq[0]
		row["text"] = string(r.Storage().Get(r, As[infra.Object](row["object"])))
		delete(row, "object")
		row["exists"] = true
		return row
	}
	var in struct {
		Text string
		Base int
	}
	r.Bind(&in)
	validText(in.Text)
	ref := r.Storage().Put(r, "draft", id, []byte(in.Text))
	r.Exec(`INSERT INTO drafts(subject,library_id,document,object,base) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(subject,library_id,document) DO UPDATE SET object=excluded.object,base=excluded.base,updated_at=now()`, r.Subject, r.Resource, id, ref, in.Base)
	return nil
}
func attachment(r *Request) any {
	id := r.Param("doc")
	if r.R.Method == "GET" {
		sc := access(r, r.Resource, "download")
		sc.doc(r, id, false, false)
		file := r.One("SELECT name,object FROM attachments WHERE id=$1 AND document=$2", r.Param("attachment"), id)
		return M{"name": file["name"], "bytes": r.Storage().Get(r, As[infra.Object](file["object"]))}
	}
	sc := access(r, r.Resource, "write")
	sc.doc(r, id, false, true)
	var in struct {
		Name  string
		Bytes []byte
	}
	r.Bind(&in)
	in.Name = Text(in.Name, 128)
	Require(!strings.ContainsAny(in.Name, "/\\"), "文件名无效")
	aid := NewID()
	ref := r.Storage().Put(r, "attachment", aid, in.Bytes)
	r.Exec("INSERT INTO attachments(id,document,name,object) VALUES($1,$2,$3,$4)", aid, id, in.Name, ref)
	return M{"id": aid, "state": "download_only"}
}
func (sc scope) limits(id string, own []string) []string {
	allowed := slices.Clone(own)
	for id != "" {
		f, ok := sc.folders[id]
		Visible(ok)
		gs := Strings(f, "restricted_to")
		if len(allowed) == 0 {
			allowed = gs
		} else {
			allowed = restrict(allowed, gs)
			Permit(len(allowed) > 0)
		}
		id = Str(f, "parent")
	}
	slices.Sort(allowed)
	return allowed
}
func move(r *Request) any {
	var in struct {
		Documents       []string
		Folder, Confirm string
		Position        int
	}
	r.Bind(&in)
	sc := access(r, r.Resource, "manage")
	path, ok := sc.path(in.Folder, nil)
	Visible(ok)
	Require(len(in.Documents) > 0 && len(in.Documents) <= 100, "请选择 1 至 100 篇文档")
	seq := slices.Clone(in.Documents)
	slices.Sort(seq)
	Check(len(slices.Compact(seq)) == len(in.Documents), "文档编号重复")
	result := []M{}
	conflict := false
	seen := map[string]bool{}
	for _, id := range in.Documents {
		doc := sc.doc(r, id, false, true)
		name := Str(doc, "name")
		prev := sc.limits(Str(doc, "folder"), Strings(doc, "restricted_to"))
		after := sc.limits(in.Folder, prev)
		c := seen[name] || r.Exists("SELECT 1 FROM documents WHERE library_id=$1 AND folder=$2 AND name=$3 AND id!=$4 AND deleted_at IS NULL", r.Resource, in.Folder, name, id)
		seen[name] = true
		conflict = conflict || c
		if len(after) > 0 {
			Permit(len(restrict(sc.groups, after)) > 0)
		}
		result = append(result, M{"id": id, "name": name, "from": doc["path"], "before": prev, "after": after, "version": doc["version"], "conflict": c})
	}
	digest := Digest(JSON([]any{r.Resource, in.Folder, in.Position, path, result}))
	if in.Confirm != "" {
		Check(in.Confirm == digest && !conflict, "范围或目录已变化，或存在同名冲突，请重新预览")
		for i, item := range result {
			g := item["after"].([]string)
			if g == nil {
				g = []string{}
			}
			r.Exec("UPDATE documents SET folder=$1,position=$2,restricted_to=$3,updated_at=clock_timestamp() WHERE id=$4", in.Folder, in.Position+i, g, item["id"])
		}
	}
	return M{"items": result, "conflict": conflict, "target": path, "confirm": digest}
}
func limits(r *Request) any {
	var in struct {
		Groups  []string `json:"restricted_to"`
		Version int
		Confirm string
	}
	r.Bind(&in)
	sc := access(r, r.Resource, "manage")
	id := r.Param("doc")
	doc := sc.doc(r, id, false, true)
	folder := Str(doc, "folder")
	groups := checkedRestrictions(r, in.Groups)
	before := sc.limits(folder, Strings(doc, "restricted_to"))
	after := sc.limits(folder, groups)
	digest := Digest(JSON([]any{id, folder, before, after, groups, doc["version"]}))
	if in.Confirm != "" {
		Check(digest == in.Confirm && int(doc["version"].(int32)) == in.Version, "授权或版本已变化")
		r.Exec("UPDATE documents SET restricted_to=$1 WHERE id=$2", groups, id)
	}
	return M{"before": before, "after": after, "confirm": digest}
}
func documentRoutes(s *Server) {
	const prefix = "libraries/{id}/documents"
	const doc = prefix + "/{doc}"
	s.API("POST", prefix, "document.create", saveDoc)
	s.API("POST", "libraries/{id}/move", "document.move", move)
	s.API("GET", doc, "document.read", readDoc)
	s.API("PUT", doc, "document.update", saveDoc)
	s.API("DELETE", doc, "document.trash", trashDoc)
	s.API("POST", doc+"/recover", "document.recover", trashDoc)
	s.API("GET", doc+"/draft", "document.draft", draft)
	s.API("PUT", doc+"/draft", "document.draft", draft)
	s.API("PUT", doc+"/limits", "document.share", limits)
	s.API("GET", doc+"/attachments/{attachment}", "attachment.download", attachment)
	s.API("POST", doc+"/attachments", "attachment.create", attachment)
	s.API("POST", doc+"/rebuild", "document.rebuild", rebuild)
	s.API("DELETE", "libraries/{id}", "library.delete", func(r *Request) any {
		v := r.Get("library", r.Resource, "delete")
		Check(!r.Exists("SELECT 1 FROM documents WHERE library_id=$1", v.ID), "库内仍有文档或保留期内的版本")
		r.Retire(v)
		return nil
	})
}
