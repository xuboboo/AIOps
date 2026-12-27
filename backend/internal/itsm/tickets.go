package itsm

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"strings"
	"time"
)

var categories = []string{"fault", "resource", "permission", "operation", "other"}

type rights map[string]map[string]bool

func permissions(r *Request) rights {
	m := rights{}
	keys := []p.Item{}
	for _, g := range r.Identity.Groups {
		m[g] = map[string]bool{}
		for _, action := range []string{"apply", "handle", "review", "configure"} {
			keys = append(keys, r.Item("group", action, g))
		}
	}
	for i, d := range r.Batch(keys) {
		k := keys[i]
		if d.Allow && slices.Contains(d.Groups, k.ID) {
			m[k.ID][strings.TrimPrefix(k.Permission, "itsm.group.")] = true
		}
	}
	return m
}
func (m rights) eligible(action string) []string {
	out := []string{}
	for g, actions := range m {
		if actions[action] {
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out
}
func (m rights) permits(r *Request, t M, action string) bool {
	appGroup := Str(t, "application_group")
	group := Str(t, "handling_group")
	app := m[appGroup]["apply"] && r.Subject == t["applicant"]
	// A designated verifier takes over confirmation after handover. Before
	// handover only an incident ticket (no applicant) uses the routing reviewer.
	verifier := m[group]["review"] && Str(t, "reviewer") != "" && r.Subject == t["reviewer"] &&
		(t["applicant"] == "" || boolAt(t, "handover"))
	review := app && !boolAt(t, "handover") || verifier
	staff := m[group]["handle"]
	// Configuring both the application group and the handling group is the
	// ITSM administrator role; it is narrower than merely being a member of
	// the applicant group (which every applicant group member can be).
	admin := m[appGroup]["configure"] && m[group]["configure"]
	switch action {
	case "read":
		return app || staff || review || admin
	case "confirm", "return":
		return review && t["status"] == "confirmation" && r.Subject != t["handler"]
	case "withdraw":
		return app && !boolAt(t, "handover") && t["status"] == "pending" && t["handler"] == ""
	case "claim":
		return staff && t["status"] == "pending" && t["handler"] == "" && r.Subject != t["reviewer"] && r.Subject != t["applicant"]
	case "assign":
		return staff && (t["status"] == "processing" || t["status"] == "pending")
	case "submit":
		return staff && r.Subject == t["handler"] && t["status"] == "processing"
	case "comment", "attach":
		return (app || staff || review) && !OneOf(Str(t, "status"), "closed", "withdrawn")
	case "reopen":
		return staff && t["status"] == "closed" && Str(t, "incident_id") != ""
	case "retry":
		return staff
	case "handover":
		return admin && OneOf(Str(t, "status"), "pending", "processing", "confirmation")
	}
	return false
}
func view(r *Request, t M, m rights) M {
	Visible(m.permits(r, t, "read"))
	actions := []string{}
	for _, op := range []string{"claim", "assign", "submit", "confirm", "return", "withdraw", "comment", "attach", "retry", "reopen", "handover"} {
		if m.permits(r, t, op) {
			actions = append(actions, op)
		}
	}
	t["actions"] = actions
	active := OneOf(Str(t, "status"), "pending", "processing", "confirmation")
	t["overdue"] = active && t["expected_at"] != nil && !timeAt(t, "expected_at").After(Now())
	t["fallback_waiting"] = active && boolAt(t, "fallback_used") && Str(t, "handler") == "" && !boolAt(t, "assignment_issue")
	return t
}
func ticket(r *Request, lock bool) M {
	query := "SELECT * FROM tickets WHERE id=$1"
	if lock {
		query += " FOR UPDATE"
	}
	return r.One(query, r.Resource)
}
func list(r *Request) any {
	m := permissions(r)
	q := r.Query
	var from, until *time.Time
	for name, dest := range map[string]**time.Time{"from": &from, "until": &until} {
		if q(name) != "" {
			t, err := time.Parse(time.RFC3339, q(name))
			Require(err == nil, "日期格式无效")
			*dest = &t
		}
	}
	tab := q("tab")
	if q("pending") == "1" {
		tab = "pending"
	}
	Require(OneOf(tab, "", "mine", "pending", "history", "all"), "未知标签")
	configure := m.eligible("configure")
	rows := r.Rows(`SELECT * FROM tickets WHERE
 ((applicant=$1 AND application_group=ANY($2::text[])) OR handling_group=ANY($3::text[])
   OR (applicant='' AND reviewer=$1 AND handling_group=ANY($4::text[]))
   OR (application_group=ANY($16::text[]) AND handling_group=ANY($16::text[])))
 AND ($5='' OR number=$5 OR strpos(lower(title),lower($5))>0 OR strpos(lower(result),lower($5))>0)
 AND ($6='' OR status=$6) AND ($7='' OR category=$7) AND ($8='' OR applicant=$8)
 AND ($9='' OR handler=$9) AND ($10='' OR handling_group=$10) AND ($11='' OR business_id=$11)
 AND ($12::timestamptz IS NULL OR CASE WHEN $14 THEN closed_at ELSE created_at END >= $12)
 AND ($13::timestamptz IS NULL OR CASE WHEN $14 THEN closed_at ELSE created_at END < $13)
 AND ($15='' OR incident_id=$15) ORDER BY updated_at DESC,id`,
		r.Subject, m.eligible("apply"), m.eligible("handle"), m.eligible("review"), q("q"), q("status"), q("category"), q("applicant"), q("handler"), q("group"), q("business_id"), from, until, q("time") == "closed", q("incident_id"), configure)
	out := []M{}
	for _, t := range rows {
		if !m.permits(r, t, "read") {
			continue
		}
		switch tab {
		case "mine":
			if t["applicant"] != r.Subject {
				continue
			}
		case "pending":
			switch {
			case m.permits(r, t, "confirm"):
				t["queue"] = "confirm"
			case m.permits(r, t, "submit"):
				t["queue"] = "assigned"
			case m.permits(r, t, "claim"):
				t["queue"] = "unassigned"
			default:
				continue
			}
			if q("queue") != "" && q("queue") != t["queue"] {
				continue
			}
		case "history":
			if q("status") == "" && !OneOf(Str(t, "status"), "closed", "withdrawn") {
				continue
			}
		}
		delete(t, "description")
		out = append(out, view(r, t, m))
	}
	return r.List(out)
}
func detail(r *Request) any {
	t := view(r, ticket(r, false), permissions(r))
	t["timeline"] = r.Rows("SELECT * FROM timeline WHERE ticket_id=$1 ORDER BY at,id", r.Resource)
	t["episodes"] = r.Rows("SELECT * FROM episodes WHERE incident_id=$1 ORDER BY occurred_at", t["incident_id"])
	t["attachments"] = r.Rows("SELECT id,actor,name,(object->>'bytes')::int bytes,created_at FROM attachments WHERE ticket_id=$1 ORDER BY created_at", r.Resource)
	t["notifications"] = r.Notices(r.Resource)
	t["policy"] = policyJSON(Str(t, "handling_group"), loadPolicy(r, Str(t, "handling_group")))
	return t
}
func create(r *Request) any {
	var v struct {
		Title, Description, Category, Urgency string
		Expected                              *time.Time `json:"expected_at"`
		Group                                 string     `json:"group_id"`
		Business                              string     `json:"business_id"`
		Resource                              string     `json:"resource_id"`
	}
	r.Bind(&v)
	m := permissions(r)
	gs := m.eligible("apply")
	if v.Group == "" && len(gs) == 1 {
		v.Group = gs[0]
	}
	Permit(m[v.Group]["apply"])
	if v.Urgency == "" {
		v.Urgency = "normal"
	}
	Require(slices.Contains(categories, v.Category) && OneOf(v.Urgency, "normal", "high", "critical"), "无效类型或紧急度")
	Require(v.Expected == nil || v.Expected.After(Now()), "期望时间需在未来")
	if v.Business != "" {
		Require(IsID(v.Business), "业务标识无效")
		var b Record
		r.Read("asset", "/businesses/"+v.Business, &b)
	}
	if v.Resource != "" {
		Require(IsID(v.Resource), "资源标识无效")
		var obj Record
		r.Read("asset", "/resources/"+v.Resource, &obj)
	}
	g := v.Group
	if routes := r.Rows("SELECT handling_group FROM routing WHERE application_group=$1 AND category IN ($2,'default') ORDER BY category=$2 DESC LIMIT 1", g, v.Category); len(routes) > 0 {
		g = Str(routes[0], "handling_group")
	}
	t := r.One(`INSERT INTO tickets(title,description,category,urgency,applicant,application_group,handling_group,business_id,resource_id,expected_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING *`, Text(v.Title, 160), Paragraph(v.Description, 8000), v.Category, v.Urgency, r.Subject, v.Group, g, v.Business, v.Resource, v.Expected)
	r.Resource = Str(t, "id")
	r.Status = 201
	record(r, t, "create", "", "", "")
	return view(r, t, m)
}
func Configure(s *Server) {
	s.RequireStorage()
	s.EnableNotifications()
	s.Subscribe(consume)
	s.API("GET", "tickets", "ticket.list", list)
	s.API("POST", "tickets", "ticket.create", create)
	s.API("GET", "tickets/{id}", "ticket.read", detail)
	s.API("POST", "tickets/{id}/actions", "ticket.transition", transition)
	s.API("POST", "tickets/{id}/attachments", "ticket.attach", attachment)
	s.API("GET", "tickets/{id}/attachments/{file}", "ticket.download", attachment)
	s.API("POST", "tickets/{id}/notifications/{notice}/retry", "ticket.retry", retry)
	s.API("GET", "options", "queue.list", options)
	s.API("PUT", "routes", "queue.configure", configure)
	go monitor(s)
}
