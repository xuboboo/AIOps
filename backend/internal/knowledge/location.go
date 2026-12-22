package knowledge

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"strings"
)

func locate(r *Request) any {
	id := r.Param("doc")
	sc := access(r, r.Resource, "read")
	d := sc.doc(r, id, false, false)
	v := r.Int("version", 0, 1, 1<<30)
	line := r.Int("line", 0, 1, 65536)
	Require(v != 0 && line != 0, "需要指定文档版本和原文行号")
	at := asOf(r)
	Visible(r.Exists("SELECT 1 FROM versions WHERE document=$1 AND version=$2 AND available_at<=$3", id, v, at))
	if business := r.Query("business_id"); business != "" {
		Visible(IsID(business) && r.Exists("SELECT 1 FROM library_links WHERE library_id=$1 AND business_id=$2 AND attached_at<=$3", r.Resource, business, at))
		var b Record
		r.Read("asset", "/businesses/"+business, &b)
	}
	vdata := original(r, id, v)
	body := Str(vdata, "text")
	lines := strings.Split(body, "\n")
	Visible(line <= len(lines))
	return M{"document": id, "version": v, "library_id": r.Resource, "position": line, "format": d["format"], "available_at": vdata["available_at"],
		"digest": vdata["digest"], "excerpt": clip(lines[line-1], "", 240)}
}
