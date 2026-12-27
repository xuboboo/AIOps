package aiops

import (
	"github.com/xuboboo/AIOps/backend/internal/aiops/analysis"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"time"
)

// Source-owned, terminal summaries only. No log, arbitrary step output,
// credential, command, build source or target list is accepted as evidence.
type executionSummary struct {
	ID                     string    `json:"id"`
	Group                  string    `json:"group_id"`
	Ended                  time.Time `json:"ended_at"`
	Version, Total, Passed int
	State, Phase, Category string
}

func (s *investigation) executionScope(in Input, sc Scope) Scope {
	var v executionSummary
	id, provider, kind, code, collection := in.Job, "automation", "job", "T03", "jobs"
	sc.Intent = "作业报告"
	if in.Build != "" {
		id, provider, kind, code, collection = in.Build, "delivery", "build", "T04", "builds"
		sc.Intent = "构建异常"
	}
	path := "/" + collection + "/" + id + "/analysis"
	s.queries++
	ctx := s.ctx
	var sp span
	if s.recordSpans {
		ctx, sp = begin(s.ctx, "read."+provider)
	}
	req := *s.r
	req.C = s.r.Fork(ctx)
	req.Read(provider, path, &v)
	if s.recordSpans {
		sp.finish(s.r, s.rev)
	}
	Visible(v.ID == id && v.Group == in.Group)
	Check(!v.Ended.IsZero() && v.Ended.Before(s.end) && v.Version > 0, "截止时尚无可核验的执行结果")
	if kind == "build" {
		Check(OneOf(v.Phase, "dispatch", "pull", "validate", "dependencies", "compile", "test", "image", "archive", "wait") &&
			OneOf(v.State, "failed", "timeout", "denied") && OneOf(v.Category, "code", "policy", "environment", "permission", "artifact"), "无法识别构建摘要")
	} else {
		Check(OneOf(v.Phase, "inspection", "diagnosis", "verification") &&
			OneOf(v.State, "succeeded", "failed", "timeout", "denied", "partial", "unknown") && v.Passed >= 0 && v.Total >= v.Passed &&
			OneOf(v.Category, "completed", "permission", "environment", "execution", "policy", "check", "uncertain"), "无法识别作业摘要")
		if v.State != "succeeded" {
			sc.Intent = "作业异常"
		} else if v.Phase == "inspection" {
			sc.Intent = "巡检报告"
		}
	}
	s.mode = kind
	sc.Build, sc.Job = in.Build, in.Job
	// An explicit execution is a point-in-time investigation, even for older builds.
	if end := v.Ended.Add(time.Millisecond); end.Before(s.end) {
		s.end = end
	}
	s.start = s.end.Add(-time.Duration(in.Minutes) * time.Minute)
	s.addCheck(provider, path)
	s.add(analysis.Evidence{Source: code, Kind: kind, Ref: id, Target: id, Version: v.Version, Metric: v.Category,
		State: v.State, Phase: v.Phase, Count: v.Total, Passed: v.Passed, Occurred: v.Ended, Available: v.Ended})
	if kind == "job" && v.State == "succeeded" {
		s.gap("结论仅覆盖本次任务的实际检查项，不能据此判定整个业务正常")
	} else {
		s.gap("请在来源页核对执行步骤和审核记录，本次分析不会重试任务")
	}
	return sc
}
