package aiops

import (
	"context"
	"strings"
	"time"

	"github.com/xuboboo/AIOps/backend/internal/aiops/analysis"
	"github.com/xuboboo/AIOps/backend/internal/aiops/guard"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

func checkLinks(r *Request, checks []check) (ok bool) {
	defer func() {
		if p := recover(); p != nil {
			problem := ProblemFor(p)
			if problem.Status == 503 {
				panic(problem)
			}
			ok = false
		}
	}()
	for _, ref := range checks {
		Permit(OneOf(ref.Source, "asset", "knowledge", "alert", "observability", "automation", "delivery"))
		r.Read(ref.Source, ref.Path, nil)
	}
	return true
}
func verifyHistory(r *Request, row M, action string) {
	g := Str(row, "group_id")
	own := row["subject"] == r.Subject
	Visible(own && row["deleted_at"] == nil && row["expires_at"].(time.Time).After(Now()))
	groupAccess(r, g, action)
	Visible(checkLinks(r, As[[]check](row["access_checks"])))
}
func fetchRun(r *Request, id string) M {
	row := r.One("SELECT a.*,c.deleted_at FROM analysis_run a JOIN conversations c ON a.conversation=c.id WHERE a.id=$1 AND a.subject=$2", id, r.Subject)
	verifyHistory(r, row, "analyze")
	return row
}
func analyze(r *Request) any {
	var v Input
	r.Bind(&v)
	groupAccess(r, v.Group, "analyze")
	Require(len(v.Question) <= 4000, "问题过长")
	guard.ValidateInput(v.Question)
	cfg, rev := policy(r, v.Group)
	if v.Minutes == 0 {
		v.Minutes = cfg.Minutes
	}
	if v.Cutoff.IsZero() {
		v.Cutoff = Now()
	}
	Require(v.Minutes > 0 && v.Minutes <= 720 && !v.Cutoff.After(Now()), "每个比较窗口最多 12 小时，截止时间不能在未来")
	if v.Parent != "" {
		past := fetchRun(r, v.Parent)
		Check(past["group_id"] == v.Group, "追问不能直接改变授权组")
		if v.Conversation == "" {
			v.Conversation = Str(past, "conversation")
		}
		Check(past["conversation"] == v.Conversation, "会话不匹配")
		old := As[Scope](past["scope"])
		if v.Business == "" && v.Monitor == "" && v.Target == "" && v.Incident == "" && v.Build == "" && v.Job == "" {
			v.Build, v.Job = old.Build, old.Job
			v.Business = old.Business
			v.Environment = old.Environment
			v.Monitor = old.Monitor
			v.Metric = old.Metric
			v.Incident = old.Incident
			v.Episode = old.Episode
			if v.Business == "" && v.Incident == "" && v.Monitor == "" && len(old.Targets) == 1 {
				v.Target = old.Targets[0].ID
			}
			v.Confirm = true
		}
	}
	ctx, stop := context.WithTimeout(r.Context, time.Duration(cfg.Timeout)*time.Second)
	defer stop()
	ctx, root := begin(ctx, "investigation")
	defer root.finish(r, rev)
	run := investigation{r: r, ctx: ctx, policy: cfg, rev: rev, start: v.Cutoff.Add(-time.Duration(v.Minutes) * time.Minute), end: v.Cutoff, aliases: map[string]string{}, checks: []check{}, facts: []analysis.Evidence{}, missing: []string{}, recordSpans: true}
	run.scope = run.plan(v)
	if v.Conversation == "" {
		v.Conversation = NewID()
		r.Exec("INSERT INTO conversations(id,subject,group_id,name) VALUES($1,$2,$3,$4)", v.Conversation, r.Subject, v.Group, run.scope.Intent+"调查")
	} else {
		Visible(r.Exists("SELECT 1 FROM conversations WHERE id=$1 AND group_id=$2 AND subject=$3 AND deleted_at IS NULL FOR UPDATE", v.Conversation, v.Group, r.Subject))
	}
	run.collect()
	_, rank := begin(ctx, "analysis.rank")
	candidates := analysis.Rank(run.facts)
	rank.finish(r, rev)
	status := "baseline"
	reason := "rules_only"
	if len(candidates) == 0 && !(run.mode == "job" && len(run.facts) == 1 && run.facts[0].State == "succeeded") {
		status = "insufficient"
	}
	// A policy that names a model without a budget predates model readings.
	if cfg.Model != "" && cfg.MaxModels == 0 {
		status = "degraded"
		reason = "model_blocked"
		run.gap("策略引用了模型但没有调用额度，保留本地规则分析")
	}
	if run.queries >= cfg.MaxQueries || ctx.Err() != nil {
		status = "degraded"
	}
	_, verify := begin(r.Context, "recheck")
	groupAccess(r, v.Group, "analyze")
	Visible(checkLinks(r, run.checks))
	_, latest := policy(r, v.Group)
	Check(latest == rev, "分析期间策略已更新，请重新调查")
	verify.finish(r, rev)
	id := NewID()
	r.Resource = id
	trace := root.span.SpanContext().TraceID().String()
	r.Exec(`INSERT INTO analysis_run(id,conversation,subject,group_id,parent_id,request_id,trace_id,scope,analysis_cutoff,window_start,
  policy_version,rule_version,source,duration_ms,status,missing,expires_at,reason,access_checks)
 VALUES($1,$2,$3,$4,NULLIF($5,''),$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,now()+make_interval(days=>$17),$18,$19)`, id, v.Conversation, r.Subject, v.Group, v.Parent, r.ID, trace, run.scope, run.end, run.start, rev, analysis.Version, run.mode, int(time.Since(root.start).Milliseconds()), status, run.missing, cfg.Retention, reason, run.checks)
	for n, e := range run.facts {
		r.Exec("INSERT INTO evidence_ref VALUES($1,$2,$3)", id, n+1, e)
	}
	for n, c := range candidates {
		r.Exec("INSERT INTO candidate VALUES($1,$2,$3)", id, n+1, c)
	}
	r.Status = 201
	return M{"id": id, "status": status, "trace_id": trace, "conversation_id": v.Conversation, "queries": run.queries}
}
func list(r *Request) any {
	gs := myGroups(r, "analyze")
	rows := r.Rows(`SELECT a.*,c.name FROM analysis_run a JOIN conversations c ON a.conversation=c.id
 WHERE a.subject=$1 AND a.group_id=ANY($2::text[]) AND c.deleted_at IS NULL AND a.expires_at>now()
 AND ($3='' OR a.group_id=$3) AND ($4='' OR a.source=$4) AND ($5='' OR a.scope->>'business_id'=$5)
 AND ($6='' OR a.conversation=$6) AND ($7='' OR strpos(lower(c.name),lower($7))>0)
 ORDER BY a.at DESC,a.id`, r.Subject, gs, r.Query("group"), r.Query("source"), r.Query("business_id"), r.Query("conversation_id"), r.Query("q"))
	out := []M{}
	seen := map[string]bool{}
	for _, row := range rows {
		if r.Query("threads") == "1" && seen[Str(row, "conversation")] {
			continue
		}
		if !checkLinks(r, As[[]check](row["access_checks"])) {
			continue
		}
		seen[Str(row, "conversation")] = true
		delete(row, "access_checks")
		delete(row, "missing")
		out = append(out, row)
	}
	return r.List(out)
}
func detail(r *Request) any {
	row := fetchRun(r, r.Resource)
	delete(row, "access_checks")
	for k, q := range map[string]string{"evidence": "SELECT body FROM evidence_ref WHERE analysis_id=$1 ORDER BY position", "candidates": "SELECT body FROM candidate WHERE analysis_id=$1 ORDER BY rank"} {
		out := []M{}
		for _, entry := range r.Rows(q, r.Resource) {
			out = append(out, entry["body"].(M))
		}
		row[k] = out
	}
	row["feedback"] = r.Rows("SELECT helpful,category,suggestion,at FROM feedback WHERE analysis_id=$1 AND subject=$2", r.Resource, r.Subject)
	row["spans"] = r.Rows("SELECT name,started_at,duration_ms,attrs FROM protected_spans WHERE trace_id=$1 ORDER BY started_at", row["trace_id"])
	row["assist"] = assist(r, row)
	return row
}
func conversation(r *Request) any {
	c := r.One("SELECT * FROM conversations WHERE id=$1 AND subject=$2 AND deleted_at IS NULL FOR UPDATE", r.Resource, r.Subject)
	groupAccess(r, Str(c, "group_id"), "analyze")
	if r.R.Method == "DELETE" {
		r.Exec("UPDATE conversations SET deleted_at=now(),name='已删除' WHERE id=$1", r.Resource)
		r.Exec("UPDATE analysis_run SET expires_at=now() WHERE conversation=$1", r.Resource)
	} else {
		var in struct{ Name string }
		r.Bind(&in)
		r.Exec("UPDATE conversations SET name=$1 WHERE id=$2", normalizeName(in.Name), r.Resource)
	}
	return nil
}
func feedback(r *Request) any {
	row := fetchRun(r, r.Resource)
	groupAccess(r, Str(row, "group_id"), "feedback")
	var v struct {
		Helpful              bool
		Category, Suggestion string
	}
	r.Bind(&v)
	Require(OneOf(v.Category, "helpful", "wrong_scope", "missing", "ranking", "other"), "未知反馈类型")
	if strings.TrimSpace(v.Suggestion) != "" {
		v.Suggestion = normalizeName(v.Suggestion)
	}
	r.Exec(`INSERT INTO feedback(analysis_id,subject,helpful,category,suggestion) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(analysis_id,subject) DO UPDATE SET helpful=excluded.helpful,category=excluded.category,suggestion=excluded.suggestion,at=now()`, r.Resource, r.Subject, v.Helpful, v.Category, v.Suggestion)
	return nil
}
func cleanup(s *Server) {
	for s.Context().Err() == nil {
		select {
		case <-s.Context().Done():
			return
		case <-time.After(time.Minute):
		}
		Background(func() {
			r := s.Background()
			r.TX(func() any {
				r.Exec("DELETE FROM protected_spans WHERE trace_id IN (SELECT trace_id FROM analysis_run WHERE expires_at<=now())")
				r.Exec("DELETE FROM analysis_run WHERE expires_at<=now()")
				r.Exec("DELETE FROM conversations WHERE NOT EXISTS(SELECT 1 FROM analysis_run WHERE conversation=conversations.id)")
				return nil
			})
		})
	}
}
func Configure(s *Server) {
	go cleanup(s)
	s.API("POST", "resolve", "investigation.resolve", resolve)
	s.API("POST", "runs", "investigation.start", analyze)
	s.API("GET", "runs", "investigation.list", list)
	s.API("GET", "remediation-advice", "remediation.advice", advice)
	s.API("GET", "runs/{id}", "investigation.read", detail)
	s.API("POST", "runs/{id}/interpret", "investigation.interpret", interpret)
	s.API("PUT", "runs/{id}/feedback", "investigation.feedback", feedback)
	s.API("PUT", "conversations/{id}", "conversation.rename", conversation)
	s.API("DELETE", "conversations/{id}", "conversation.delete", conversation)
	s.API("GET", "settings", "policy.read", settings)
	s.API("PUT", "settings", "policy.update", settings)
	s.API("POST", "preview", "policy.preview", preview)
	s.API("GET", "usage", "statistics.read", stats)
	s.API("POST", "evaluate", "evaluation.run", evaluate)
	s.API("GET", "evaluations", "evaluation.read", reports)
}
