package module

import (
	"bytes"
	. "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"strings"
	"time"
)

type Record struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Group    string    `json:"group_id"`
	Name     string    `json:"name"`
	State    string    `json:"state"`
	Revision int       `json:"revision"`
	Creator  string    `json:"creator"`
	Created  time.Time `json:"created_at"`
	Updated  time.Time `json:"updated_at"`
	Data     M         `json:"data"`
}

func As[T any](d any) T           { var v T; Decode(JSON(d), &v); return v }
func Map(value any) M             { return As[M](value) }
func Str(data M, k string) string { v, _ := data[k].(string); return v }
func Strings(data M, k string) []string {
	if data[k] == nil {
		return nil
	}
	return As[[]string](data[k])
}
func (r *Request) Item(kind, action, id string) Item {
	return Item{Permission: r.S.Name + "." + kind + "." + action, Type: kind, ID: id}
}
func (r *Request) Joint(items ...Item) Decision {
	var out Decision
	r.Platform("resources/joint", M{"items": items}, &out)
	Permit(out.Allow && out.Subject == r.Subject)
	return out
}
func (r *Request) CanCreate(kind, group string) {
	Permit(slices.Contains(r.Identity.Groups, group))
	it := r.Item(kind, "create", group)
	it.Type = "group"
	r.Joint(it)
}

// Owned is a decision about a record for its own group: the group holds the
// permission on that exact record.
func Owned(d Decision, group string) bool { return d.Allow && d.Owner == group && group != "" }
func (r *Request) CheckRecord(v Record, action string) Decision {
	d := r.Batch([]Item{r.Item(v.Kind, action, v.ID)})[0]
	ok := Owned(d, v.Group)
	if action == "read" {
		Visible(ok)
	} else {
		Permit(ok)
	}
	return d
}
func (r *Request) Batch(items []Item) []Decision {
	out := []Decision{}
	for sub := range slices.Chunk(items, 500) {
		var ds struct {
			Decisions []Decision
			Subject   string
		}
		r.Platform("resources/batch", M{"items": sub}, &ds)
		Permit(ds.Subject == r.Subject && len(ds.Decisions) == len(sub))
		out = append(out, ds.Decisions...)
	}
	return out
}
func (r *Request) Filter(seq []Record, action string) []Record {
	items := make([]Item, len(seq))
	for i, v := range seq {
		items[i] = r.Item(v.Kind, action, v.ID)
	}
	results := r.Batch(items)
	out := []Record{}
	for i, d := range results {
		if Owned(d, seq[i].Group) {
			out = append(out, seq[i])
		}
	}
	return out
}

// Indexed keeps the decisions of one authorization by item. A listing asks for
// everything its rows need before judging any of them, so its cost no longer
// grows with the number of rows.
type Indexed map[Item]Decision

// Index asks for each distinct item once. Every platform round trip costs the
// same whether it carries one item or five hundred.
func (r *Request) Index(items []Item) Indexed {
	uniq := slices.Clone(items)
	slices.SortFunc(uniq, func(a, b Item) int {
		if c := strings.Compare(a.Permission, b.Permission); c != 0 {
			return c
		}
		if c := strings.Compare(a.Type, b.Type); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	uniq = slices.Compact(uniq)
	x := make(Indexed, len(uniq))
	for i, d := range r.Batch(uniq) {
		x[uniq[i]] = d
	}
	return x
}

// Held reports whether the group holds every item. An item that was never
// authorized is not held.
func (x Indexed) Held(group string, items ...Item) bool {
	for _, it := range items {
		d := x[it]
		if !d.Allow || !slices.Contains(d.Groups, group) {
			return false
		}
	}
	return true
}

const fields = "id,kind,group_id,name,state,revision,creator,created_at,updated_at,data"

func scan(v *Record) []any {
	return []any{&v.ID, &v.Kind, &v.Group, &v.Name, &v.State, &v.Revision, &v.Creator, &v.Created, &v.Updated, &v.Data}
}
func (r *Request) Fetch(kind, id string, lock bool) Record {
	Visible(IsID(id))
	q := "SELECT " + fields + " FROM records WHERE id=$1 AND ($2='' OR kind=$2) AND deleted_at IS NULL"
	if lock {
		q += " FOR UPDATE"
	}
	var v Record
	Must(r.Row(q, id, kind).Scan(scan(&v)...))
	return v
}
func (r *Request) Get(kind, id, action string) Record {
	v := r.Fetch(kind, id, action != "read")
	r.CheckRecord(v, action)
	return v
}
func (r *Request) Candidates(kinds []string, query string, args ...any) []Record {
	// Query is static SQL supplied by the owning module. Parameters begin at $2.
	if query == "" {
		query = "TRUE"
	}
	rows, err := r.DB.Query(r, "SELECT "+fields+" FROM records WHERE deleted_at IS NULL AND kind=ANY($1) AND ("+query+") ORDER BY updated_at DESC,id", append([]any{kinds}, args...)...)
	Must(err)
	defer rows.Close()
	seq := []Record{}
	for rows.Next() {
		var v Record
		Must(rows.Scan(scan(&v)...))
		seq = append(seq, v)
	}
	Must(rows.Err())
	return seq
}
func (r *Request) ListRecords(kinds ...string) []Record {
	return r.Filter(r.Candidates(kinds, `strpos(lower(name),lower($2))>0 AND ($3='' OR state=$3) AND ($4='' OR group_id=$4)`, r.Query("q"), r.Query("state"), r.Query("group")), "read")
}
func (r *Request) Paginate(seq []Record) M {
	p, n := r.Page()
	start := min((p-1)*n, len(seq))
	if seq == nil {
		seq = []Record{}
	}
	return M{"items": seq[start:min(len(seq), start+n)], "total": len(seq), "page": p, "page_size": n}
}
func (r *Request) History(v Record) []Record {
	rows, err := r.DB.Query(r, "SELECT snapshot FROM record_history WHERE id=$1 ORDER BY revision DESC", v.ID)
	Must(err)
	defer rows.Close()
	versions := []Record{}
	for rows.Next() {
		var item Record
		Must(rows.Scan(&item))
		versions = append(versions, item)
	}
	Must(rows.Err())
	return versions
}
func (r *Request) At(v Record, at time.Time) (Record, bool) {
	var hist Record
	if at.IsZero() {
		return v, true
	}
	rows := r.Rows("SELECT snapshot FROM record_history WHERE id=$1 AND known_at<=$2 ORDER BY revision DESC LIMIT 1", v.ID, at)
	if len(rows) == 0 {
		return hist, false
	}
	return As[Record](rows[0]["snapshot"]), true
}
func (r *Request) track(v Record) {
	r.Exec("INSERT INTO record_history(id,revision,snapshot,actor,request_id) VALUES($1,$2,$3,$4,$5)", v.ID, v.Revision, v, r.Subject, r.ID)
	r.Resource = v.ID
	r.Kind = v.Kind
}

// changes counts what differs between two revisions of a record. Values are
// never reported: the platform accepts unsigned counts only, so an audit row
// shows the shape of a change without holding business data.
func changes(before, after Record) M {
	added, removed, updated := uint32(0), uint32(0), uint32(0)
	if before.Name != after.Name {
		updated++
	}
	if before.State != after.State {
		updated++
	}
	if before.Group != after.Group {
		updated++
	}
	for k, v := range after.Data {
		if old, had := before.Data[k]; !had {
			added++
		} else if !bytes.Equal(JSON(old), JSON(v)) {
			updated++
		}
	}
	for k := range before.Data {
		if _, had := after.Data[k]; !had {
			removed++
		}
	}
	out := M{}
	if added > 0 {
		out["added"] = added
	}
	if removed > 0 {
		out["removed"] = removed
	}
	if updated > 0 {
		out["updated"] = updated
	}
	return out
}
func (r *Request) Create(kind, name, group, key, state string, data M) Record {
	r.CanCreate(kind, group)
	v := Record{ID: NewID(), Kind: kind, Name: Text(name, 160), Group: group, State: state, Data: data}
	// Write the business object and its only owner in this transaction before
	// preparing a grant. Unique violations never register a duplicate resource.
	Must(r.Row(`INSERT INTO records(id,kind,name,group_id,natural_key,state,data,creator)
  VALUES($1,$2,$3,$4,NULLIF($5,''),$6,$7,$8) RETURNING `+fields, v.ID, kind, v.Name, group, key, state, data, r.Subject).Scan(scan(&v)...))
	r.track(v)
	ref := Resource{Type: kind, ID: v.ID, Group: group}
	r.Platform("resources/prepare", ref, nil)
	r.Platform("resources/confirm", ref, nil)
	r.CheckRecord(v, "read")
	fresh := v
	fresh.Data = M{}
	r.Diff = changes(fresh, v)
	r.Status = 201
	return v
}
func (r *Request) Save(v Record, expected int) Record {
	Check(expected > 0 && expected == v.Revision, "版本已变更，请刷新后重试")
	v.Name = Text(v.Name, 160)
	// The previous revision is read under the row lock the update takes, so
	// the audit counts describe exactly the change being committed.
	var before Record
	Must(r.Row("SELECT "+fields+" FROM records WHERE id=$1 AND group_id=$2 AND revision=$3 AND deleted_at IS NULL FOR UPDATE", v.ID, v.Group, v.Revision).Scan(scan(&before)...))
	Must(r.Row(`UPDATE records SET name=$1,state=$2,data=$3,revision=revision+1,updated_at=clock_timestamp()
  WHERE id=$4 AND group_id=$5 AND revision=$6 AND deleted_at IS NULL RETURNING `+fields, v.Name, v.State, v.Data, v.ID, v.Group, v.Revision).Scan(scan(&v)...))
	r.track(v)
	r.Diff = changes(before, v)
	return v
}
func (r *Request) Retire(v Record) {
	r.CheckRecord(v, "delete")
	r.Exec("UPDATE records SET deleted_at=now() WHERE id=$1", v.ID)
	r.Platform("resources/retire", Resource{ID: v.ID, Type: v.Kind, Group: v.Group}, nil)
}
func (r *Request) Transfer(v Record, target string) {
	r.CheckRecord(v, "transfer")
	r.Exec("UPDATE records SET group_id=$1,updated_at=now(),revision=revision+1 WHERE id=$2", target, v.ID)
	updated := r.Fetch(v.Kind, v.ID, true)
	r.track(updated)
	r.Diff = changes(v, updated)
	r.Platform("resources/transfer", Resource{ID: v.ID, Type: v.Kind, Group: v.Group, Target: target}, nil)
}
func (r *Request) Key(terms ...string) string {
	for i, term := range terms {
		terms[i] = strings.ToLower(strings.TrimSpace(term))
	}
	return Digest(JSON(terms))
}
func (s *Server) Browse(kind, path string, render func(*Request, Record) Record) {
	s.API("GET", path, kind+".list", func(r *Request) any {
		seq := r.ListRecords(kind)
		if render != nil {
			for i, v := range seq {
				seq[i] = render(r, v)
			}
		}
		return r.Paginate(seq)
	})
	s.API("GET", path+"/{id}", kind+".read", func(r *Request) any {
		v := r.Get(kind, r.Resource, "read")
		if render != nil {
			return render(r, v)
		}
		return v
	})
}
