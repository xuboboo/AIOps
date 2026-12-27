package itsm

import (
	"github.com/xuboboo/AIOps/backend/pkg/infra"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"strings"
)

var states = map[string]string{"pending": "待处理", "processing": "处理中", "confirmation": "待确认", "closed": "已关闭", "withdrawn": "已撤回"}

func handlers(r *Request, g, action string) []p.Recipient {
	return r.Recipients(r.Item("group", action, g), g, "")
}
func eligible(r *Request, g, action, user string) bool {
	return IsID(user) && len(r.Recipients(r.Item("group", action, g), g, user)) == 1
}
func channels(r *Request, g, category string) []string {
	routes := r.Rows("SELECT channels FROM routing WHERE application_group=$1 AND category IN ($2,'default') ORDER BY category=$2 DESC LIMIT 1", g, category)
	if len(routes) == 0 {
		return []string{"inbox"}
	}
	return append([]string{"inbox"}, Strings(routes[0], "channels")...)
}
func record(r *Request, t M, action, before, note, episode string) string {
	event := NewID()
	id := Str(t, "id")
	g := Str(t, "handling_group")
	r.Exec(`INSERT INTO timeline(id,ticket_id,action,actor,before_state,after_state,note,handler,handling_group,revision,episode_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, event, id, action, r.Subject, before, t["status"], note, t["handler"], g, t["revision"], episode)
	notify := func(group, perm, subject string) {
		label := states[Str(t, "status")]
		if action == "recurrence" {
			label = "故障复发"
		} else if action == "comment" || action == "attach" {
			label = "补充记录"
		} else if action == "handover" {
			label = "核验人交接"
		}
		r.Notify(id, event, p.Audience{Item: r.Item("group", perm, group), Group: group, Subject: subject}, channels(r, group, Str(t, "category")), Str(t, "number"), label, "/itsm/tickets?id="+id)
	}
	reviewer := func() {
		if subject := Str(t, "applicant"); subject != "" && !boolAt(t, "handover") {
			notify(Str(t, "application_group"), "apply", subject)
		} else if v := Str(t, "reviewer"); v != "" {
			notify(g, "review", v)
		}
	}
	handler := func() { notify(g, "handle", Str(t, "handler")) }
	switch action {
	case "create", "reopen", "incident", "recurrence":
		notify(g, "handle", "")
	case "assign", "withdraw", "return":
		handler()
	case "claim", "submit":
		reviewer()
	case "confirm":
		reviewer()
		handler()
	case "attach", "comment":
		if r.Subject == t["applicant"] || r.Subject == t["reviewer"] {
			handler()
		} else {
			reviewer()
		}
	case "handover":
		notify(g, "review", Str(t, "reviewer"))
		if Str(t, "handler") != "" {
			handler()
		}
	}
	return event
}
func transition(r *Request) any {
	var v struct {
		Action, Note, Handler, Reviewer string
		Group                           string `json:"group_id"`
		Revision                        int32
	}
	r.Bind(&v)
	t := ticket(r, true)
	m := permissions(r)
	view(r, t, m)
	Check(t["revision"] == v.Revision, "工单已变化，请刷新")
	Permit(m.permits(r, t, v.Action))
	r.Action = "ticket." + v.Action
	prior := Str(t, "status")
	episode := ""
	if len(v.Note) > 0 {
		v.Note = Paragraph(v.Note, 8000)
	}
	now := Now()
	group := Str(t, "handling_group")
	round := intAt(t, "round")
	statusAt := timeAt(t, "status_at")
	progressAt := timeAt(t, "progress_at")
	roundChanged := false
	progressReset := false
	reviewerInvalid := boolAt(t, "reviewer_invalid")
	assignmentIssue := boolAt(t, "assignment_issue")
	assignmentReason := Str(t, "assignment_reason")
	previousReviewer := Str(t, "reviewer")
	switch v.Action {
	case "claim":
		t["status"] = "processing"
		t["handler"] = r.Subject
		roundChanged, progressReset = true, true
		assignmentIssue, assignmentReason = false, ""
	case "assign":
		if v.Group == "" {
			v.Group = Str(t, "handling_group")
		}
		Permit(m[v.Group]["handle"])
		if t["applicant"] == "" && v.Group != t["handling_group"] {
			review := r.One("SELECT reviewer FROM routing WHERE application_group=$1 AND category IN ('fault','default') ORDER BY category='fault' DESC LIMIT 1", v.Group)
			Permit(eligible(r, v.Group, "review", Str(review, "reviewer")))
			t["reviewer"] = review["reviewer"]
		}
		if v.Handler != "" {
			Permit(v.Handler != t["applicant"] && v.Handler != t["reviewer"] && eligible(r, v.Group, "handle", v.Handler))
			t["status"] = "processing"
		} else {
			Check(t["handling_group"] != v.Group || t["handler"] != "", "接收队列未变化")
			Check(len(handlers(r, v.Group, "handle")) > 0, "目标队列无有效人员")
			t["status"] = "pending"
		}
		t["handler"] = v.Handler
		t["handling_group"] = v.Group
		roundChanged, progressReset = true, true
		assignmentIssue, assignmentReason = false, ""
	case "comment":
		v.Note = Paragraph(v.Note, 8000)
		if r.Subject == t["handler"] && Str(t, "status") == "processing" {
			progressReset = true
		}
	case "submit":
		t["result"] = Paragraph(v.Note, 8000)
		t["status"] = "confirmation"
		roundChanged = true
	case "return":
		v.Note = Paragraph(v.Note, 8000)
		t["status"] = "processing"
		roundChanged, progressReset = true, true
	case "confirm":
		t["status"] = "closed"
		roundChanged = true
	case "withdraw":
		t["status"] = "withdrawn"
		roundChanged = true
	case "reopen":
		v.Note = Paragraph(v.Note, 8000)
		e := r.One("SELECT episode_id FROM episodes WHERE incident_id=$1 ORDER BY occurred_at DESC LIMIT 1", t["incident_id"])
		episode = Str(e, "episode_id")
		t["status"] = "pending"
		t["handler"] = ""
		t["result"] = ""
		roundChanged, progressReset = true, true
	case "handover":
		v.Note = Paragraph(v.Note, 8000)
		Require(IsID(v.Reviewer), "核验人无效")
		Permit(eligible(r, group, "review", v.Reviewer))
		Require(v.Reviewer != Str(t, "handler") && v.Reviewer != Str(t, "applicant"), "核验人须为独立授权人员")
		t["reviewer"] = v.Reviewer
		t["handover"] = true
		reviewerInvalid = false
		roundChanged, progressReset = true, true
		if previousReviewer != "" && previousReviewer != v.Reviewer {
			v.Note += "（原核验人 " + previousReviewer[:8] + "，新核验人 " + v.Reviewer[:8] + "）"
		} else {
			v.Note += "（指定核验人 " + v.Reviewer[:8] + "）"
		}
	default:
		Fail(400, "action", "操作不支持")
	}
	if roundChanged {
		round++
		statusAt = now
	}
	if progressReset {
		progressAt = now
	}
	t = r.One(`UPDATE tickets SET revision=revision+1,status=$1,handler=$2,handling_group=$3,result=$4,reviewer=$5,updated_at=clock_timestamp(),
 round=$6,status_at=$7,progress_at=$8,reviewer_invalid=$9,handover=$10,assignment_issue=$11,assignment_reason=$12,next_check=clock_timestamp(),
 closed_at=CASE WHEN $1='closed' THEN clock_timestamp() END WHERE id=$13 RETURNING *`,
		t["status"], t["handler"], t["handling_group"], t["result"], t["reviewer"], round, statusAt, progressAt,
		reviewerInvalid, boolAt(t, "handover"), assignmentIssue, assignmentReason, r.Resource)
	record(r, t, v.Action, prior, v.Note, episode)
	if roundChanged {
		cancelReminders(r, r.Resource, round, "state_changed")
	}
	return view(r, t, m)
}
func attachment(r *Request) any {
	write := r.R.Method == "POST"
	m := permissions(r)
	t := view(r, ticket(r, write), m)
	if !write {
		row := r.One("SELECT name,object FROM attachments WHERE ticket_id=$1 AND id=$2", r.Resource, r.Param("file"))
		return M{"name": row["name"], "bytes": r.Storage().Get(r, As[infra.Object](row["object"]))}
	}
	Permit(m.permits(r, t, "attach"))
	var v struct {
		Name  string
		Bytes []byte
	}
	r.Bind(&v)
	v.Name = Text(v.Name, 128)
	Require(!strings.ContainsAny(v.Name, "/\\"), "文件名不能包含斜线")
	id := NewID()
	obj := r.Storage().Put(r, "attachment", id, v.Bytes)
	r.Exec("INSERT INTO attachments(id,ticket_id,actor,name,object) VALUES($1,$2,$3,$4,$5)", id, r.Resource, r.Subject, v.Name, obj)
	if r.Subject == Str(t, "handler") && Str(t, "status") == "processing" {
		r.Exec("UPDATE tickets SET progress_at=clock_timestamp(),next_check=clock_timestamp() WHERE id=$1", r.Resource)
	}
	record(r, t, "attach", Str(t, "status"), v.Name, "")
	return M{"id": id}
}
func retry(r *Request) any {
	t := ticket(r, false)
	Permit(permissions(r).permits(r, t, "retry"))
	r.RetryNotice(r.Resource, r.Param("notice"))
	return nil
}

func options(r *Request) any {
	m := permissions(r)
	g := r.Query("group")
	configure := m.eligible("configure")
	routes := r.Rows("SELECT * FROM routing WHERE application_group=ANY($1::text[]) ORDER BY application_group,category", configure)
	policies := map[string]M{}
	for _, row := range r.Rows("SELECT ack_seconds,progress_seconds,confirm_seconds,escalate_seconds,owner,fallback_group,handling_group FROM ticket_policy WHERE handling_group=ANY($1::text[])", configure) {
		policies[Str(row, "handling_group")] = policyJSON(Str(row, "handling_group"), policyFromRow(row))
	}
	for _, route := range routes {
		pol, ok := policies[Str(route, "handling_group")]
		if !ok {
			pol = policyJSON(Str(route, "handling_group"), defaultReminderPolicy())
		}
		for _, key := range []string{"ack_seconds", "progress_seconds", "confirm_seconds", "escalate_seconds", "owner", "fallback_group"} {
			route[key] = pol[key]
		}
	}
	data := M{"groups": m, "routes": routes, "policies": policies}
	if g != "" {
		Permit(m[g]["handle"] || m[g]["configure"])
		data["handlers"] = handlers(r, g, "handle")
		if m[g]["configure"] {
			data["reviewers"] = handlers(r, g, "review")
			data["owners"] = ownerOptions(r, g)
			var channels []M
			r.Platform("connections/options", M{"consumer": g, "category": "message", "group_id": g}, &channels)
			data["channels"] = channels
			data["policy"] = policyJSON(g, loadPolicy(r, g))
		}
	}
	return data
}
func configure(r *Request) any {
	var v struct {
		Application        string `json:"application_group"`
		Handling           string `json:"handling_group"`
		Category, Reviewer string
		Channels           []string
		Revision           int
		AckSeconds         *int    `json:"ack_seconds"`
		ProgressSeconds    *int    `json:"progress_seconds"`
		ConfirmSeconds     *int    `json:"confirm_seconds"`
		EscalateSeconds    *int    `json:"escalate_seconds"`
		Owner              *string `json:"owner"`
		FallbackGroup      *string `json:"fallback_group"`
	}
	r.Bind(&v)
	m := permissions(r)
	Permit(m[v.Application]["configure"] && m[v.Handling]["configure"])
	Require(OneOf(v.Category, "default", "fault", "permission", "operation", "resource", "other"), "未知分类")
	if v.Reviewer != "" {
		Permit(eligible(r, v.Handling, "review", v.Reviewer))
	}
	if v.Channels == nil {
		v.Channels = []string{}
	}
	Require(len(v.Channels) <= 12, "渠道过多")
	for _, channel := range v.Channels {
		Require(IsID(channel), "渠道无效")
		var available []M
		r.Platform("connections/options", M{"group_id": v.Application, "category": "message", "consumer": v.Application}, &available)
		found := false
		for _, entry := range available {
			if entry["id"] == channel && entry["healthy"] == true {
				found = true
			}
		}
		Permit(found)
	}
	policyChanged := v.AckSeconds != nil || v.ProgressSeconds != nil || v.ConfirmSeconds != nil || v.EscalateSeconds != nil || v.Owner != nil || v.FallbackGroup != nil
	var policy reminderPolicy
	if policyChanged {
		policy = loadPolicy(r, v.Handling)
		if v.AckSeconds != nil {
			policy.AckSeconds = *v.AckSeconds
		}
		if v.ProgressSeconds != nil {
			policy.ProgressSeconds = *v.ProgressSeconds
		}
		if v.ConfirmSeconds != nil {
			policy.ConfirmSeconds = *v.ConfirmSeconds
		}
		if v.EscalateSeconds != nil {
			policy.EscalateSeconds = *v.EscalateSeconds
		}
		if v.Owner != nil {
			policy.Owner = strings.TrimSpace(*v.Owner)
		}
		if v.FallbackGroup != nil {
			policy.FallbackGroup = strings.TrimSpace(*v.FallbackGroup)
		}
		validatePolicy(r, v.Handling, policy)
	}
	r.Resource = v.Application
	if v.Revision == 0 {
		r.Exec("INSERT INTO routing(application_group,category,handling_group,reviewer,channels) VALUES($1,$2,$3,$4,$5)", v.Application, v.Category, v.Handling, v.Reviewer, v.Channels)
	} else {
		Check(r.Exec("UPDATE routing SET handling_group=$1,reviewer=$2,channels=$3,revision=revision+1 WHERE application_group=$4 AND category=$5 AND revision=$6", v.Handling, v.Reviewer, v.Channels, v.Application, v.Category, v.Revision) > 0, "分派规则已变化")
	}
	if policyChanged {
		savePolicy(r, v.Handling, policy)
	}
	return nil
}
