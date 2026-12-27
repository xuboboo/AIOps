package itsm

import (
	"fmt"
	"slices"
	"strings"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// reminderPolicy is configured per handling group. Thresholds are stored in
// seconds so acceptance fixtures can use short intervals; the console shows
// minutes. A zero unclaimed/progress/confirmation threshold disables that kind;
// the expected_at reminder is always armed and fires immediately once due.
type reminderPolicy struct {
	AckSeconds      int
	ProgressSeconds int
	ConfirmSeconds  int
	EscalateSeconds int
	Owner           string
	FallbackGroup   string
}

var reminderKinds = []string{"unclaimed", "stalled", "confirmation", "overdue"}

var reminderKindLabels = map[string]string{
	"unclaimed":    "未领取",
	"stalled":      "处理中无进展",
	"confirmation": "待确认",
	"overdue":      "超过期望完成时间",
}

func defaultReminderPolicy() reminderPolicy {
	// Recommended V1.1 starting point: 15m / 4h / 24h, overdue immediate,
	// escalation steps five minutes apart.
	return reminderPolicy{AckSeconds: 900, ProgressSeconds: 14400, ConfirmSeconds: 86400, EscalateSeconds: 300}
}

func intAt(m M, key string) int {
	switch v := m[key].(type) {
	case int:
		return v
	case int32:
		return int(v)
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}

func timeAt(m M, key string) time.Time {
	if v, ok := m[key].(time.Time); ok {
		return v
	}
	return time.Time{}
}

func boolAt(m M, key string) bool {
	v, _ := m[key].(bool)
	return v
}

func policyFromRow(row M) reminderPolicy {
	return reminderPolicy{
		AckSeconds:      intAt(row, "ack_seconds"),
		ProgressSeconds: intAt(row, "progress_seconds"),
		ConfirmSeconds:  intAt(row, "confirm_seconds"),
		EscalateSeconds: intAt(row, "escalate_seconds"),
		Owner:           Str(row, "owner"),
		FallbackGroup:   Str(row, "fallback_group"),
	}
}

func loadPolicy(r *Request, group string) reminderPolicy {
	pol := defaultReminderPolicy()
	rows := r.Rows("SELECT ack_seconds,progress_seconds,confirm_seconds,escalate_seconds,owner,fallback_group FROM ticket_policy WHERE handling_group=$1", group)
	if len(rows) > 0 {
		pol = policyFromRow(rows[0])
	}
	return pol
}

func policyJSON(group string, pol reminderPolicy) M {
	return M{
		"handling_group":   group,
		"ack_seconds":      pol.AckSeconds,
		"progress_seconds": pol.ProgressSeconds,
		"confirm_seconds":  pol.ConfirmSeconds,
		"escalate_seconds": pol.EscalateSeconds,
		"owner":            pol.Owner,
		"fallback_group":   pol.FallbackGroup,
	}
}

func savePolicy(r *Request, group string, pol reminderPolicy) {
	r.Exec(`INSERT INTO ticket_policy(handling_group,ack_seconds,progress_seconds,confirm_seconds,escalate_seconds,owner,fallback_group,updated_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,clock_timestamp())
 ON CONFLICT(handling_group) DO UPDATE SET ack_seconds=excluded.ack_seconds,progress_seconds=excluded.progress_seconds,
 confirm_seconds=excluded.confirm_seconds,escalate_seconds=excluded.escalate_seconds,owner=excluded.owner,
 fallback_group=excluded.fallback_group,updated_at=clock_timestamp()`,
		group, pol.AckSeconds, pol.ProgressSeconds, pol.ConfirmSeconds, pol.EscalateSeconds, pol.Owner, pol.FallbackGroup)
}

func validatePolicy(r *Request, handling string, pol reminderPolicy) {
	Require(pol.AckSeconds >= 0 && pol.AckSeconds <= 2592000, "未领取提醒阈值需在 0～2592000 秒")
	Require(pol.ProgressSeconds >= 0 && pol.ProgressSeconds <= 2592000, "处理中无进展阈值需在 0～2592000 秒")
	Require(pol.ConfirmSeconds >= 0 && pol.ConfirmSeconds <= 2592000, "待确认提醒阈值需在 0～2592000 秒")
	Require(pol.EscalateSeconds >= 1 && pol.EscalateSeconds <= 2592000, "升级间隔需在 1～2592000 秒")
	if pol.Owner != "" {
		_, ok := ownerAudienceFor(r, handling, pol.FallbackGroup, pol.Owner)
		Require(ok, "组负责人/兜底联系人须为处理组或兜底组的有效授权人员")
	}
	if pol.FallbackGroup != "" {
		Require(IsID(pol.FallbackGroup) && pol.FallbackGroup != handling, "兜底组无效或与处理组相同")
		Require(len(handlers(r, pol.FallbackGroup, "handle")) > 0, "兜底组无有效处理人员")
	}
}

// stageDeadlines is the pure timing core: the first-line reminder is due after
// threshold seconds; each escalation step is escalate seconds later.
func stageDeadlines(base time.Time, threshold, escalate int) (first, firstEscalation, secondEscalation time.Time) {
	first = base.Add(time.Duration(threshold) * time.Second)
	firstEscalation = first.Add(time.Duration(escalate) * time.Second)
	secondEscalation = firstEscalation.Add(time.Duration(escalate) * time.Second)
	return
}

// fallbackDeadline moves the fallback step earlier when the first escalation
// did not reach a new recipient (for example no owner is configured).
func fallbackDeadline(first time.Time, escalate int, ownerNotified bool) time.Time {
	at := first.Add(time.Duration(escalate) * time.Second)
	if ownerNotified {
		at = at.Add(time.Duration(escalate) * time.Second)
	}
	return at
}

func reminderThreshold(pol reminderPolicy, kind string) int {
	switch kind {
	case "unclaimed":
		return pol.AckSeconds
	case "stalled":
		return pol.ProgressSeconds
	case "confirmation":
		return pol.ConfirmSeconds
	}
	return 0
}

// reminderAnchor returns the clock a reminder kind is measured from.
func reminderAnchor(t M, pol reminderPolicy, kind string) (time.Time, bool) {
	status := Str(t, "status")
	switch kind {
	case "unclaimed":
		return timeAt(t, "status_at"), status == "pending" && pol.AckSeconds > 0
	case "stalled":
		return timeAt(t, "progress_at"), status == "processing" && pol.ProgressSeconds > 0
	case "confirmation":
		return timeAt(t, "status_at"), status == "confirmation" && pol.ConfirmSeconds > 0
	case "overdue":
		if t["expected_at"] == nil || !OneOf(status, "pending", "processing", "confirmation") {
			return time.Time{}, false
		}
		return timeAt(t, "expected_at"), true
	}
	return time.Time{}, false
}

func reminderDue(t M, pol reminderPolicy, kind string, now time.Time) (time.Time, bool) {
	base, ok := reminderAnchor(t, pol, kind)
	if !ok {
		return time.Time{}, false
	}
	due := base.Add(time.Duration(reminderThreshold(pol, kind)) * time.Second)
	return due, !now.Before(due)
}

func reminderState(kind, stage string) string {
	label := reminderKindLabels[kind]
	switch stage {
	case "owner":
		label += "升级"
	case "fallback":
		label += "升级兜底"
	default:
		label += "提醒"
	}
	return label
}

func reminderNote(kind, stage string, pol reminderPolicy, count int) string {
	label := reminderKindLabels[kind]
	switch stage {
	case "owner":
		return fmt.Sprintf("%s升级：到达升级时点，已通知组负责人或兜底联系人（%d 人）", label, count)
	case "fallback":
		return fmt.Sprintf("%s升级：到达兜底升级时点，工单转授权兜底组待分派（%d 人）", label, count)
	}
	switch kind {
	case "unclaimed":
		return fmt.Sprintf("%s提醒：进入待处理超过 %d 秒仍无人领取，已通知处理组待领取人员（%d 人）", label, pol.AckSeconds, count)
	case "stalled":
		return fmt.Sprintf("%s提醒：处理中超过 %d 秒无进展，已提醒当前处理人（%d 人）", label, pol.ProgressSeconds, count)
	case "confirmation":
		return fmt.Sprintf("%s提醒：进入待确认超过 %d 秒未确认，已提醒核验责任人（%d 人）", label, pol.ConfirmSeconds, count)
	case "overdue":
		return fmt.Sprintf("%s提醒：已到或超过期望完成时间，已提醒当前责任人（%d 人）", label, count)
	}
	return label
}

func userAudience(r *Request, group, subject, action string) (p.Audience, bool) {
	if !IsID(subject) || group == "" {
		return p.Audience{}, false
	}
	item := r.Item("group", action, group)
	users := r.Recipients(item, group, subject)
	if len(users) == 1 && users[0].ID == subject {
		return p.Audience{Item: item, Group: group, Subject: subject}, true
	}
	return p.Audience{}, false
}

func groupAudiences(r *Request, group, action string) []p.Audience {
	item := r.Item("group", action, group)
	out := []p.Audience{}
	for _, user := range r.Recipients(item, group, "") {
		out = append(out, p.Audience{Item: item, Group: group, Subject: user.ID})
	}
	return out
}

func ownerAudienceFor(r *Request, handling, fallback, owner string) (p.Audience, bool) {
	if owner == "" || !IsID(owner) {
		return p.Audience{}, false
	}
	groups := []string{handling}
	if fallback != "" && fallback != handling {
		groups = append(groups, fallback)
	}
	for _, group := range groups {
		for _, action := range []string{"handle", "review", "configure", "apply"} {
			if a, ok := userAudience(r, group, owner, action); ok {
				return a, true
			}
		}
	}
	return p.Audience{}, false
}

func ownerAudience(r *Request, t M, pol reminderPolicy) (p.Audience, bool) {
	return ownerAudienceFor(r, Str(t, "handling_group"), pol.FallbackGroup, pol.Owner)
}

// primaryAudiences resolves the first-line responsible person for the current
// state. Only authorized recipients are ever returned.
func primaryAudiences(r *Request, t M) []p.Audience {
	g := Str(t, "handling_group")
	appG := Str(t, "application_group")
	switch Str(t, "status") {
	case "pending":
		return groupAudiences(r, g, "handle")
	case "processing":
		if h := Str(t, "handler"); h != "" {
			if a, ok := userAudience(r, g, h, "handle"); ok {
				return []p.Audience{a}
			}
		}
		return groupAudiences(r, g, "handle")
	case "confirmation":
		reviewer := Str(t, "reviewer")
		if boolAt(t, "handover") && reviewer != "" {
			if a, ok := userAudience(r, g, reviewer, "review"); ok {
				return []p.Audience{a}
			}
		} else if applicant := Str(t, "applicant"); applicant != "" {
			if a, ok := userAudience(r, appG, applicant, "apply"); ok {
				return []p.Audience{a}
			}
		}
		if reviewer != "" {
			if a, ok := userAudience(r, g, reviewer, "review"); ok {
				return []p.Audience{a}
			}
		}
		// Applicant unavailable and no designated verifier yet: only the
		// handling group's authorized reviewers are asked to pick a verifier.
		return groupAudiences(r, g, "review")
	}
	return nil
}

func stageDone(r *Request, id string, round int, kind, stage string) bool {
	return r.Exists("SELECT 1 FROM ticket_reminders WHERE ticket_id=$1 AND round=$2 AND kind=$3 AND stage=$4", id, round, kind, stage)
}

func skipStage(r *Request, id string, round int, kind, stage string) {
	r.Exec(`INSERT INTO ticket_reminders(ticket_id,round,kind,stage,recipient,event_id) VALUES($1,$2,$3,$4,'','') ON CONFLICT DO NOTHING`, id, round, kind, stage)
}

// alreadyNotified applies recipient-level dedupe across all stages of one
// reminder kind in one status round.
func alreadyNotified(r *Request, id string, round int, kind string) map[string]bool {
	out := map[string]bool{}
	for _, row := range r.Rows("SELECT recipient FROM ticket_reminders WHERE ticket_id=$1 AND round=$2 AND kind=$3 AND recipient<>''", id, round, kind) {
		out[Str(row, "recipient")] = true
	}
	return out
}

func emitReminder(r *Request, t M, kind, stage string, audiences []p.Audience, pol reminderPolicy) {
	id := Str(t, "id")
	round := intAt(t, "round")
	seen := alreadyNotified(r, id, round, kind)
	newAudiences := []p.Audience{}
	dedupe := map[string]bool{}
	for _, a := range audiences {
		if a.Subject == "" || seen[a.Subject] || dedupe[a.Subject] {
			continue
		}
		dedupe[a.Subject] = true
		newAudiences = append(newAudiences, a)
	}
	if len(newAudiences) == 0 {
		skipStage(r, id, round, kind, stage)
		return
	}
	slices.SortFunc(newAudiences, func(a, b p.Audience) int { return strings.Compare(a.Subject, b.Subject) })
	action := "remind"
	if stage != "remind" {
		action = "escalate"
	}
	note := reminderNote(kind, stage, pol, len(newAudiences))
	event := timeline(r, t, action, "system", Str(t, "status"), note, "")
	label := reminderState(kind, stage)
	path := "/itsm/tickets?id=" + id
	for _, a := range newAudiences {
		if r.Exec(`INSERT INTO ticket_reminders(ticket_id,round,kind,stage,recipient,event_id) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
			id, round, kind, stage, a.Subject, event) == 0 {
			continue
		}
		r.Notify(id, event, a, channels(r, a.Group, Str(t, "category")), Str(t, "number"), label, path)
	}
}

// cancelReminders retires reminders from superseded rounds. Pending and failed
// delivery attempts for those reminders are cancelled so a late retry cannot
// send an outdated reminder after the state or owner changed.
func cancelReminders(r *Request, id string, round int, reason string) {
	r.Exec(`UPDATE ticket_reminders SET cancelled_at=coalesce(cancelled_at,clock_timestamp()),
 cancel_reason=CASE WHEN cancel_reason='' THEN $3 ELSE cancel_reason END WHERE ticket_id=$1 AND round<>$2 AND cancelled_at IS NULL`, id, round, reason)
	r.Exec(`UPDATE notice_queue SET status='cancelled',next_attempt=now() WHERE resource_id=$1 AND status IN ('pending','failed')
 AND event_id IN (SELECT event_id FROM ticket_reminders WHERE ticket_id=$1 AND round<>$2 AND event_id<>'')`, id, round)
}

func timeline(r *Request, t M, action, actor, before, note, episode string) string {
	event := NewID()
	id := Str(t, "id")
	r.Exec(`INSERT INTO timeline(id,ticket_id,action,actor,before_state,after_state,note,handler,handling_group,revision,episode_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, event, id, action, actor, before, Str(t, "status"), note, Str(t, "handler"), Str(t, "handling_group"), intAt(t, "revision"), episode)
	// Background actions (reminders, reclamation, handover fallback) have no
	// user request audit row, so record the same shape in the platform audit
	// trail through the existing outbox relay. Business descriptions stay in
	// the ticket timeline; the audit row carries only the action and resource.
	r.Emit("audit", "ticket."+action, id, M{
		"action":   "ticket." + action,
		"resource": M{"type": "ticket", "id": id},
		"result":   "allowed",
		"receipt":  "",
		"diff":     M{},
	})
	return event
}

func notifyQueue(r *Request, t M, group, action, state, event string) {
	id := Str(t, "id")
	a := p.Audience{Item: r.Item("group", action, group), Group: group}
	r.Notify(id, event, a, channels(r, group, Str(t, "category")), Str(t, "number"), state, "/itsm/tickets?id="+id)
}

// moveToFallback hands an unresolved ticket to the authorized fallback queue
// as a pending, unclaimed task. It never closes the ticket or performs work.
func moveToFallback(r *Request, t M, fallback, action, state, note string) M {
	id := Str(t, "id")
	priorStatus := Str(t, "status")
	priorGroup := Str(t, "handling_group")
	rows := r.Rows(`UPDATE tickets SET status='pending',handler='',handling_group=$2,fallback_used=true,fallback_from=$3,
 assignment_issue=false,assignment_reason='',round=round+1,status_at=clock_timestamp(),progress_at=clock_timestamp(),
 revision=revision+1,updated_at=clock_timestamp(),next_check=clock_timestamp() WHERE id=$1 RETURNING *`, id, fallback, priorGroup)
	if len(rows) == 0 {
		return t
	}
	fresh := rows[0]
	event := timeline(r, fresh, action, "system", priorStatus, note, "")
	notifyQueue(r, fresh, fallback, "handle", state, event)
	cancelReminders(r, id, intAt(fresh, "round"), "ownership_fallback")
	return fresh
}

func transferToFallback(r *Request, t M, pol reminderPolicy, action, state, note string) (M, bool) {
	fallback := pol.FallbackGroup
	if fallback == "" || fallback == Str(t, "handling_group") || !IsID(fallback) {
		return t, false
	}
	if len(handlers(r, fallback, "handle")) == 0 {
		return t, false
	}
	return moveToFallback(r, t, fallback, action, state, note), true
}

// escalateFallback is the fallback stage of a timeout chain: the ticket is
// moved into the authorized fallback queue and that group is notified.
func escalateFallback(r *Request, t M, pol reminderPolicy, kind string) (M, bool) {
	fallback := pol.FallbackGroup
	if fallback == "" || fallback == Str(t, "handling_group") || !IsID(fallback) {
		return t, false
	}
	members := handlers(r, fallback, "handle")
	if len(members) == 0 {
		return t, false
	}
	note := reminderNote(kind, "fallback", pol, len(members))
	return moveToFallback(r, t, fallback, "escalate", reminderState(kind, "fallback"), note), true
}

func remind(r *Request, t M, pol reminderPolicy, now time.Time) M {
	id := Str(t, "id")
	for _, kind := range reminderKinds {
		base, ok := reminderAnchor(t, pol, kind)
		if !ok {
			continue
		}
		firstDue := base.Add(time.Duration(reminderThreshold(pol, kind)) * time.Second)
		if now.Before(firstDue) {
			continue
		}
		round := intAt(t, "round")
		if !stageDone(r, id, round, kind, "remind") {
			emitReminder(r, t, kind, "remind", primaryAudiences(r, t), pol)
			// Give the first-line reminder at least one delivery window before
			// the next escalation stage advances or ownership is handed over.
			continue
		}
		if now.Before(firstDue.Add(time.Duration(pol.EscalateSeconds) * time.Second)) {
			continue
		}
		if !stageDone(r, id, round, kind, "owner") {
			if a, ok := ownerAudience(r, t, pol); ok {
				emitReminder(r, t, kind, "owner", []p.Audience{a}, pol)
			} else {
				skipStage(r, id, round, kind, "owner")
			}
			continue
		}
		ownerNotified := r.Exists("SELECT 1 FROM ticket_reminders WHERE ticket_id=$1 AND round=$2 AND kind=$3 AND stage='owner' AND recipient<>''", id, round, kind)
		if now.Before(fallbackDeadline(firstDue, pol.EscalateSeconds, ownerNotified)) || stageDone(r, id, round, kind, "fallback") {
			continue
		}
		if fresh, moved := escalateFallback(r, t, pol, kind); moved {
			// Ownership changed and a new round began. The new handling group's
			// policy is evaluated on the next sweep.
			return fresh
		}
		if pol.FallbackGroup == "" || pol.FallbackGroup == Str(t, "handling_group") || !IsID(pol.FallbackGroup) {
			skipStage(r, id, round, kind, "fallback")
		}
		// A configured fallback group without eligible members is retried on
		// the next sweep while the ticket remains in this round.
	}
	return t
}

func refreshValidity(r *Request, t M) M {
	id := Str(t, "id")
	applicant := Str(t, "applicant")
	reviewer := Str(t, "reviewer")
	appBad := applicant != "" && !eligible(r, Str(t, "application_group"), "apply", applicant)
	revBad := reviewer != "" && !eligible(r, Str(t, "handling_group"), "review", reviewer)
	oldApp := boolAt(t, "applicant_invalid")
	oldRev := boolAt(t, "reviewer_invalid")
	if appBad == oldApp && revBad == oldRev {
		return t
	}
	rows := r.Rows(`UPDATE tickets SET applicant_invalid=$1,reviewer_invalid=$2,revision=revision+1,next_check=clock_timestamp(),
 updated_at=clock_timestamp() WHERE id=$3 RETURNING *`, appBad, revBad, id)
	if len(rows) == 0 {
		return t
	}
	fresh := rows[0]
	if appBad != oldApp {
		if appBad {
			timeline(r, fresh, "applicant_unavailable", "system", Str(fresh, "status"), "申请人已停用或退出申请组；请授权管理员指定核验人", "")
		} else {
			timeline(r, fresh, "applicant_available", "system", Str(fresh, "status"), "申请人已恢复有效授权", "")
		}
	}
	if revBad != oldRev {
		if revBad {
			timeline(r, fresh, "reviewer_unavailable", "system", Str(fresh, "status"), "核验人已停用或退出处理组；请授权管理员重新指定", "")
		} else {
			timeline(r, fresh, "reviewer_available", "system", Str(fresh, "status"), "核验人已恢复有效授权", "")
		}
	}
	return fresh
}

func reclaimHandler(r *Request, t M, note string) M {
	id := Str(t, "id")
	prior := Str(t, "status")
	rows := r.Rows(`UPDATE tickets SET status='pending',handler='',round=round+1,status_at=clock_timestamp(),progress_at=clock_timestamp(),
 assignment_issue=false,assignment_reason='',revision=revision+1,updated_at=clock_timestamp(),next_check=clock_timestamp()
 WHERE id=$1 RETURNING *`, id)
	if len(rows) == 0 {
		return t
	}
	fresh := rows[0]
	event := timeline(r, fresh, "reclaim", "system", prior, note, "")
	notifyQueue(r, fresh, Str(fresh, "handling_group"), "handle", "退回待分派", event)
	cancelReminders(r, id, intAt(fresh, "round"), "handler_unavailable")
	return fresh
}

func restoreQueue(r *Request, t M) M {
	id := Str(t, "id")
	prior := Str(t, "status")
	rows := r.Rows(`UPDATE tickets SET status='pending',handler='',assignment_issue=false,assignment_reason='',round=round+1,
 status_at=clock_timestamp(),progress_at=clock_timestamp(),revision=revision+1,updated_at=clock_timestamp(),next_check=clock_timestamp()
 WHERE id=$1 RETURNING *`, id)
	if len(rows) == 0 {
		return t
	}
	fresh := rows[0]
	event := timeline(r, fresh, "restored", "system", prior, "处理组已恢复有效人员，进入待分派队列", "")
	notifyQueue(r, fresh, Str(fresh, "handling_group"), "handle", "恢复待分派", event)
	cancelReminders(r, id, intAt(fresh, "round"), "assignment_restored")
	return fresh
}

func clearIssueForHandler(r *Request, t M) M {
	id := Str(t, "id")
	prior := Str(t, "status")
	rows := r.Rows(`UPDATE tickets SET status='processing',assignment_issue=false,assignment_reason='',round=round+1,
 status_at=clock_timestamp(),progress_at=clock_timestamp(),revision=revision+1,updated_at=clock_timestamp(),next_check=clock_timestamp()
 WHERE id=$1 RETURNING *`, id)
	if len(rows) == 0 {
		return t
	}
	fresh := rows[0]
	event := timeline(r, fresh, "restored", "system", prior, "处理组已恢复有效人员，工单继续由当前处理人处理", "")
	notifyQueue(r, fresh, Str(fresh, "handling_group"), "handle", "恢复处理", event)
	cancelReminders(r, id, intAt(fresh, "round"), "assignment_restored")
	return fresh
}

func markAssignmentIssue(r *Request, t M, reason string) M {
	id := Str(t, "id")
	prior := Str(t, "status")
	rows := r.Rows(`UPDATE tickets SET status='pending',handler='',assignment_issue=true,assignment_reason=$2,round=round+1,
 status_at=clock_timestamp(),progress_at=clock_timestamp(),revision=revision+1,updated_at=clock_timestamp(),next_check=clock_timestamp()
 WHERE id=$1 RETURNING *`, id, reason)
	if len(rows) == 0 {
		return t
	}
	fresh := rows[0]
	timeline(r, fresh, "assignment_issue", "system", prior, "分派异常："+reason+"；无合规接收人，不群发工单详情", "")
	cancelReminders(r, id, intAt(fresh, "round"), "assignment_issue")
	return fresh
}

func fallbackOrIssue(r *Request, t M, pol reminderPolicy, reason string) M {
	if fresh, moved := transferToFallback(r, t, pol, "fallback", "转兜底待分派", reason+"；工单转授权兜底组待分派"); moved {
		return fresh
	}
	if boolAt(t, "assignment_issue") {
		return t
	}
	return markAssignmentIssue(r, t, reason)
}

func reconcileAssignment(r *Request, t M, pol reminderPolicy) M {
	if Str(t, "status") == "confirmation" {
		// Confirmation is owned by the applicant or the designated verifier;
		// a submitted result is kept while the handler or group changes.
		return t
	}
	g := Str(t, "handling_group")
	h := Str(t, "handler")
	members := handlers(r, g, "handle")
	groupValid := len(members) > 0
	handlerValid := h != "" && slices.ContainsFunc(members, func(u p.Recipient) bool { return u.ID == h })
	issue := boolAt(t, "assignment_issue")
	switch {
	case h != "" && handlerValid:
		if issue {
			return clearIssueForHandler(r, t)
		}
		return t
	case h == "" && groupValid:
		if issue {
			return restoreQueue(r, t)
		}
		if Str(t, "status") == "processing" {
			return reclaimHandler(r, t, "处理中工单没有有效处理人；已退回处理组待分派")
		}
		return t
	case h != "" && !handlerValid && groupValid:
		return reclaimHandler(r, t, "当前处理人已停用或退出授权组；未结工单退回原处理组待分派")
	default:
		reason := "处理组无有效处理人员"
		if h != "" && !handlerValid {
			reason = "当前处理人已失效且原处理组无有效处理人员"
		}
		return fallbackOrIssue(r, t, pol, reason)
	}
}

func sweep(r *Request, id string) {
	rows := r.Rows("SELECT * FROM tickets WHERE id=$1 AND status IN ('pending','processing','confirmation') FOR UPDATE SKIP LOCKED", id)
	if len(rows) == 0 {
		return
	}
	t := rows[0]
	now := Now()
	pol := loadPolicy(r, Str(t, "handling_group"))
	t = refreshValidity(r, t)
	t = reconcileAssignment(r, t, pol)
	if Str(t, "handling_group") != Str(rows[0], "handling_group") {
		pol = loadPolicy(r, Str(t, "handling_group"))
	}
	if !boolAt(t, "assignment_issue") {
		t = remind(r, t, pol, now)
	}
	r.Exec("UPDATE tickets SET next_check=clock_timestamp()+interval '2 seconds' WHERE id=$1", id)
}

func monitor(s *Server) {
	for s.Context().Err() == nil {
		select {
		case <-s.Context().Done():
			return
		case <-time.After(time.Second):
		}
		Background(func() {
			r := s.Background()
			if !s.Config.Ready(r) {
				return
			}
			for _, item := range r.Rows(`SELECT id FROM tickets WHERE status IN ('pending','processing','confirmation')
 AND next_check<=clock_timestamp() ORDER BY next_check,id LIMIT 100`) {
				id := Str(item, "id")
				Background(func() {
					req := s.Background()
					req.TX(func() any {
						sweep(req, id)
						return nil
					})
				})
			}
		})
	}
}

func ownerOptions(r *Request, group string) []p.Recipient {
	seen := map[string]bool{}
	out := []p.Recipient{}
	for _, action := range []string{"handle", "review", "configure", "apply"} {
		for _, user := range r.Recipients(r.Item("group", action, group), group, "") {
			if !seen[user.ID] {
				seen[user.ID] = true
				out = append(out, user)
			}
		}
	}
	slices.SortFunc(out, func(a, b p.Recipient) int { return strings.Compare(a.ID, b.ID) })
	return out
}
