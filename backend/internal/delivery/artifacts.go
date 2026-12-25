package delivery

import (
	"github.com/xuboboo/AIOps/backend/pkg/infra"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"path/filepath"
	"strings"
)

func archive(r *Request, project, build, actor, name, kind string, data []byte, manifest string) M {
	id := NewID()
	storage := r.Storage()
	ref := storage.Put(r, "artifacts", id, data)
	Check(Digest(storage.Get(r, ref)) == ref.Digest, "对象回读摘要不符")
	return r.One(`INSERT INTO artifacts(id,project_id,build_id,name,kind,digest,bytes,object,actor,manifest)
   VALUES($1,$2,nullif($3,''),$4,$5,$6,$7,$8,$9,$10) RETURNING id,name,kind,digest,bytes,manifest`,
		id, project, build, name, kind, ref.Digest, ref.Bytes, ref, actor, manifest)
}
func upload(r *Request) any {
	var in struct {
		Project string `json:"project_id"`
		Name    string
		Bytes   []byte
	}
	input(r, &in)
	project := r.Get("project", in.Project, "upload")
	same(r, project.Group, r.Item("project", "artifacts", project.ID), r.Item("project", "upload", project.ID))
	Require(in.Name == filepath.Base(in.Name) && !strings.ContainsAny(in.Name, "/\\\n\r:") && !strings.Contains(in.Name, "..") &&
		OneOf(strings.ToLower(filepath.Ext(in.Name)), ".bin", ".zip", ".tar", ".json", ".txt", ".md"), "请输入无目录的归档文件名")
	Require(!strings.HasSuffix(strings.ToLower(strings.TrimSpace(in.Name)), ".config.json"), "请使用新建配置入口校验并归档配置文件")
	out := archive(r, in.Project, "", r.Subject, Text(in.Name, 96), "file", in.Bytes, "")
	r.Resource = Str(out, "id")
	r.Status = 201
	return out
}
func listArtifacts(r *Request) any {
	rows := r.Rows(`SELECT a.id,a.name,a.kind,a.digest,a.bytes,a.created_at,a.actor,a.project_id,a.build_id,a.manifest,b.commit_id,b.version,
   b.repository_id,b.pipeline_id,pr.name project,pr.group_id FROM artifacts a JOIN records pr ON pr.id=a.project_id
   LEFT JOIN builds b ON b.id=a.build_id WHERE a.retired_at IS NULL AND ($1='' OR a.project_id=$1)
   AND ($2='' OR a.kind=$2) AND strpos(lower(a.name),lower($3))>0 ORDER BY a.created_at DESC`, r.Query("project"), r.Query("kind"), r.Query("q"))
	ok := listing(r, rows, func(row M) string { return Str(row, "group_id") }, func(row M) []p.Item {
		id := Str(row, "project_id")
		return []p.Item{r.Item("project", "read", id), r.Item("project", "artifacts", id)}
	})
	out := []M{}
	var bytes int64
	for i, row := range rows {
		if ok[i] {
			bytes += row["bytes"].(int64)
			out = append(out, row)
		}
	}
	data := r.List(out)
	data["bytes"] = bytes
	return data
}
func artifact(r *Request, id string, lock bool) M {
	q := "SELECT * FROM artifacts WHERE id=$1 AND retired_at IS NULL"
	if lock {
		q += " FOR UPDATE"
	}
	return r.One(q, id)
}
func verifyArtifact(r *Request, row M) []byte {
	ref := As[infra.Object](row["object"])
	Check(ref.Digest == row["digest"] && ref.Bytes == row["bytes"] && ref.Key == "artifacts/"+Str(row, "id")+"/"+ref.Digest, "归档清单不一致")
	return r.Storage().Get(r, ref)
}
func download(r *Request) any {
	row := artifact(r, r.Resource, false)
	id := Str(row, "project_id")
	v := r.Get("project", id, "read")
	same(r, v.Group, r.Item("project", "artifacts", id), r.Item("project", "download", id))
	return M{"name": row["name"], "bytes": verifyArtifact(r, row), "digest": row["digest"]}
}
func retireArtifact(r *Request) any {
	row := artifact(r, r.Resource, true)
	id := Str(row, "project_id")
	v := r.Get("project", id, "clean")
	same(r, v.Group, r.Item("project", "artifacts", id), r.Item("project", "clean", id))
	protected := r.Exists("SELECT 1 FROM releases WHERE artifact_id=$1 UNION ALL SELECT 1 FROM package_items WHERE artifact_id=$1", r.Resource)
	var body struct{ Digest string }
	input(r, &body)
	if body.Digest == "" {
		return M{"protected": protected, "bytes": row["bytes"], "action": "unlist", "digest": row["digest"]}
	}
	Check(!protected && body.Digest == row["digest"], "制品已被发布或冻结清单引用，或摘要已变更")
	r.Exec("UPDATE artifacts SET retired_at=now() WHERE id=$1", r.Resource)
	return M{"unlisted": true, "storage_reclaimed": false}
}
