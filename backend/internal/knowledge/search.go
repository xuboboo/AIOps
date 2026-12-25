package knowledge

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Positions are physical line numbers in the immutable original. A re-index
// never invents a new reference, even when heading parsing changes.
func parseLines(format, text string) ([]string, []string) {
	body := strings.Split(text, "\n")
	headings := make([]string, len(body))
	trail := make([]string, 6)
	fence := ""
	for i, raw := range body {
		s := strings.TrimSpace(raw)
		if format == "md" {
			if strings.HasPrefix(s, "```") || strings.HasPrefix(s, "~~~") {
				if fence == "" {
					fence = s[:3]
				} else if strings.HasPrefix(s, fence) {
					fence = ""
				}
			}
			if fence == "" {
				left := strings.TrimLeft(s, "#")
				depth := len(s) - len(left)
				if depth > 0 && depth <= 6 && strings.HasPrefix(left, " ") {
					clear(trail[depth-1:])
					trail[depth-1] = clip(strings.TrimSpace(left), "", 100)
				}
			}
			names := []string{}
			for _, name := range trail {
				if name != "" {
					names = append(names, name)
				}
			}
			headings[i] = strings.Join(names, " / ")
		}
	}
	return headings, body
}
func reindex(r *Request, id string, v int, format, text string) {
	headings, body := parseLines(format, text)
	r.Exec("DELETE FROM passages WHERE document=$1 AND version=$2", id, v)
	r.Exec(`INSERT INTO passages(document,version,position,heading,body)
 SELECT $1,$2,n,h,b FROM unnest($3::text[],$4::text[]) WITH ORDINALITY p(h,b,n)`, id, v, headings, body)
	r.Exec("UPDATE versions SET line_count=$1 WHERE document=$2 AND version=$3", len(body), id, v)
}
func rebuild(r *Request) any {
	sc := access(r, r.Resource, "manage")
	id := r.Param("doc")
	doc := sc.doc(r, id, false, true)
	v := r.Int("version", int(doc["version"].(int32)), 1, 1<<30)
	src := original(r, id, v)
	reindex(r, id, v, Str(doc, "format"), Str(src, "text"))
	return M{"version": v, "state": "ready"}
}
func clip(s, term string, size int) string {
	chars := []rune(s)
	if len(chars) <= size {
		return s
	}
	lower := strings.ToLower(s)
	i := strings.Index(lower, strings.ToLower(term))
	start := 0
	if i > 0 {
		start = max(0, utf8.RuneCountInString(lower[:i])-size/4)
	}
	return string(chars[start:min(start+size, len(chars))])
}
func (sc scope) contains(folder, root string) bool {
	if root == "" {
		return true
	}
	for folder != "" {
		if folder == root {
			return true
		}
		folder = Str(sc.folders[folder], "parent")
	}
	return false
}
func search(r *Request) any {
	term := Text(r.Query("q"), 120)
	mode := r.Query("in")
	format := r.Query("format")
	until := asOf(r)
	Require(OneOf(mode, "", "title", "body") && OneOf(format, "", "md", "txt"), "搜索范围无效")
	var since time.Time
	if q := r.Query("since"); q != "" {
		t, e := time.Parse(time.RFC3339Nano, q)
		Require(e == nil, "更新时间无效")
		since = t
	}
	business := r.Query("business_id")
	var businessName string
	if business != "" {
		Require(IsID(business), "无效业务标识")
		var biz Record
		r.Read("asset", "/businesses/"+business, &biz)
		businessName = biz.Name
	}
	seq := r.Filter(r.Candidates([]string{"library"}, "state='active' AND ($2='' OR id=$2)", r.Query("library_id")), "read")
	// Every library is read through one authorization instead of one each.
	keys := make([]p.Item, len(seq))
	for i, v := range seq {
		keys[i] = r.Item("library", "read", v.ID)
	}
	x := r.Index(keys)
	// The folders and the live documents of every library are each read once.
	scopes := readScopes(r, seq, x)
	docsOf := documentsOf(r, scopes)
	out := []M{}
	missing := 0
	for _, v := range seq {
		sc := *scopes[v.ID]
		env := ""
		if business != "" {
			links := r.Rows("SELECT environment FROM library_links WHERE business_id=$1 AND library_id=$2 AND attached_at<=$3", business, v.ID, until)
			if len(links) == 0 {
				continue
			}
			env = Str(links[0], "environment")
		}
		ids := []string{}
		docs := map[string]M{}
		for _, d := range docsOf[v.ID] {
			if (format == "" || format == d["format"]) && sc.contains(Str(d, "folder"), r.Query("folder")) {
				id := Str(d, "id")
				docs[id] = d
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		// Only explicitly authorized IDs enter the text lookup. Pick the latest
		// *available* version at the cutoff before applying any keyword predicate.
		rows := r.Rows(`WITH chosen AS (
  SELECT DISTINCT ON (v.document) v.document,v.title,v.version,v.available_at,v.object->>'digest' digest,v.line_count
  FROM versions v JOIN documents d ON d.id=v.document AND d.deleted_at IS NULL
  WHERE v.document=ANY($1::text[]) AND v.available_at <= $2 ORDER BY v.document,v.version DESC)
  SELECT c.*, p.position,p.heading,p.body, strpos(lower(title),lower($3))>0 AS hit_title,
  c.line_count>0 AND c.line_count=(SELECT count(*) FROM passages p WHERE p.document=c.document AND p.version=c.version) AS indexed
  FROM chosen c LEFT JOIN LATERAL (SELECT position,heading,body FROM passages
   WHERE document=c.document AND version=c.version AND strpos(lower(body),lower($3))>0 AND $4!='title'
   ORDER BY position LIMIT 1) p ON true WHERE available_at >= $5`, ids, until, term, mode, since)
		for _, row := range rows {
			if row["indexed"] != true {
				missing++
				continue
			}
			if row["position"] == nil {
				if row["hit_title"] != true || mode == "body" {
					continue
				}
				row["position"] = int32(1)
				row["body"] = ""
			}
			d := docs[Str(row, "document")]
			row["excerpt"] = clip(Str(row, "body"), term, 240)
			delete(row, "body")
			delete(row, "line_count")
			row["path"] = d["path"]
			row["format"] = d["format"]
			row["library_id"] = v.ID
			row["library"] = v.Name
			row["environment"] = env
			row["business"] = businessName
			row["business_id"] = business
			out = append(out, row)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if mode != "body" && out[i]["hit_title"] != out[j]["hit_title"] {
			return out[i]["hit_title"] == true
		}
		return out[i]["available_at"].(time.Time).After(out[j]["available_at"].(time.Time))
	})
	result := r.List(out)
	result["unavailable"] = missing
	result["as_of"] = until
	return result
}
