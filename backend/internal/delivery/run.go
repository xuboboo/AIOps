package delivery

import (
	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	"github.com/xuboboo/AIOps/backend/pkg/infra"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"slices"
	"strconv"
	"time"
)

func checkBuild(r *Request, row M) (Profile, Authority) {
	pipe := r.Fetch("pipeline", Str(row, "pipeline_id"), false)
	repo := r.Fetch("repository", Str(row, "repository_id"), false)
	profile, digest := current(r, pipe)
	a := As[Authority](row["authority"])
	Permit(a.Group == pipe.Group && a.Subject == row["actor"] && a.Manifest.Job == row["id"] && a.Manifest.Version == digest &&
		row["project_id"] == profile.Project && row["version"] == int32(pipe.Revision) && row["request_id"] == a.Request &&
		repo.Group == pipe.Group && repo.State == "active" && repo.ID == profile.Repo && slices.Equal(a.Manifest.Items, buildItems(r, pipe, repo)))
	r.Authorize(a)
	return profile, a
}
func verify(r *Request, claim p.Claim, result bool) (M, p.Placement) {
	place := r.VerifyWorker(claim, "build", result)
	row := buildRow(r, claim.Job, true)
	Permit(row["request_id"] == claim.Request && row["node_id"] == claim.Node && claim.Delegation == As[Authority](row["authority"]).Delegation)
	r.Resource = claim.Job
	return row, place
}
func start(r *Request) any {
	var cl p.Claim
	input(r, &cl)
	if r.Peer == "release-runner" {
		return releaseStart(r, cl)
	}
	row, place := verify(r, cl, false)
	Check(row["state"] == "waiting", "构建不可重复领取")
	cfg, a := checkBuild(r, row)
	Check(cfg.Recipe.Capability() == place.Capability && cfg.Recipe.Region == place.Region && (cfg.Recipe.Node == "" || cfg.Recipe.Node == place.Node), "执行环境与版本不符")
	src := As[infra.Object](row["source"])
	body := r.Storage().Get(r, src)
	sourceKind := Str(row, "source_kind")
	if sourceKind == "" {
		sourceKind = "single"
	}
	inputs := As[map[string]string](row["inputs"])
	resolved, validInputs := cfg.Recipe.Resolve(inputs)
	if !validInputs || !slices.Equal(keysOf(resolved), keysOf(inputs)) || Digest(JSON(resolved)) != Digest(JSON(inputs)) {
		guard(r)
	}
	if sourceKind == "single" && !SafeSource(body) || sourceKind == "archive" && (len(body) == 0 || cfg.Recipe.Mode != "native") ||
		sourceKind != "single" && sourceKind != "archive" {
		guard(r)
	}
	r.Exec("UPDATE builds SET state='running',started_at=clock_timestamp() WHERE id=$1", cl.Job)
	note(r, cl.Job, "build", "start", "running")
	return BuildInput{Recipe: cfg.Recipe, Version: a.Manifest.Version, Commit: Str(row, "commit_id"), Source: body, Digest: src.Digest,
		Parameter: Str(row, "parameter"), SourceKind: sourceKind, Params: inputs}
}

func keysOf(v map[string]string) []string {
	out := make([]string, 0, len(v))
	for k := range v {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
func validCode(code string) bool {
	return OneOf(code, "", "policy", "compile", "validation", "engine", "digest", "unknown", "archive", "test", "workspace", "access", "stopped", "timeout", "unavailable")
}
func progress(r *Request) any {
	var v Progress
	input(r, &v)
	starting := r.Action == "worker.step"
	row, _ := verify(r, v.Claim, !starting)
	Require(validCode(v.Code) && (v.Digest == "" || HashRE.MatchString(v.Digest)) && OneOf(v.Tool, Toolchain, Image, "buildkit"), "构建结果不合法")
	id := v.Claim.Job
	result := "ok"
	if v.Code != "" {
		result = v.Code
	}
	if starting {
		Check(row["state"] == "running" && v.State == "running", "构建已停止")
		profile, _ := checkBuild(r, row)
		Require(v.Step > 0 && v.Step <= len(profile.Recipe.Steps), "步骤不存在")
		Check(r.Exec(`UPDATE build_steps s SET state='running',started_at=clock_timestamp()
   WHERE build_id=$1 AND step=$2 AND state='pending'
   AND NOT EXISTS(SELECT 1 FROM build_steps x WHERE x.build_id=s.build_id AND x.step<s.step AND state!='succeeded')`,
			id, v.Step) > 0, "步骤重复或顺序错误")
		stage := profile.Recipe.Steps[v.Step-1].Kind
		r.Exec("UPDATE builds SET phase=$1 WHERE id=$2", stage, id)
		note(r, id, "build", stage, "running")
		return M{"allow": true}
	}
	Require(OneOf(v.State, "succeeded", "failed") && (v.State == "succeeded") == (v.Code == ""), "状态与结果不符")
	Check(r.Exec(`UPDATE build_steps SET ended_at=clock_timestamp(),state=$3,output=kind||' '||$4,
  evidence=$5 WHERE build_id=$1 AND step=$2 AND state='running'`, id, v.Step, v.State, result, M{"tool": v.Tool, "digest": v.Digest, "os": "linux", "arch": "amd64", "node_id": v.Claim.Node}) > 0, "非当前步骤")
	note(r, id, "build", Str(row, "phase"), v.State)
	return nil
}
func endBuild(r *Request, row M, state, reason string) {
	id := Str(row, "id")
	r.Exec("UPDATE builds SET state=$2,reason=$3,ended_at=clock_timestamp(),next_check=now() WHERE id=$1", id, state, reason)
	r.Exec(`UPDATE build_steps SET state=CASE WHEN state='pending' THEN 'skipped' ELSE $1 END
 WHERE build_id=$2 AND state IN ('running','pending')`, state, id)
	note(r, id, "build", "finish", state)
	resultAudit(r, row, "build", state)
}
func resultAudit(r *Request, row M, kind, state string) {
	result := "failed"
	if state == "succeeded" {
		result = "allowed"
	} else if state == "denied" {
		result = "denied"
	}
	r.Emit("audit", kind+".result", Str(row, "id"), M{"action": kind + "." + state, "receipt": row["receipt"], "result": result,
		"resource": M{"type": kind, "id": row["id"]}, "diff": M{}})
}
func finish(r *Request) any {
	if r.Peer == "release-runner" {
		return releaseFinish(r)
	}
	var v Output
	input(r, &v)
	row, placement := verify(r, v.Claim, true)
	Check(OneOf(Str(row, "state"), "waiting", "running", "cancelling"), "构建已结束")
	Require(OneOf(v.State, "succeeded", "cancelled", "failed", "unknown", "timeout", "denied") && validCode(v.Code), "非法结果")
	id := v.Claim.Job
	if v.State != "unknown" && (row["state"] == "cancelling" || placement.State == "cancelling") {
		v.State = "cancelled"
		v.Code = "stopped"
	}
	if v.State == "succeeded" {
		profile, _ := checkBuild(r, row)
		Require(v.Code == "" && ELF(v.Binary), "未取得有效二进制输出")
		Check(r.Exists(`SELECT 1 FROM build_steps WHERE build_id=$1 AND kind='archive' AND evidence->>'digest'=$2
    AND NOT EXISTS(SELECT 1 FROM build_steps WHERE build_id=$1 AND state!='succeeded')`, id, Digest(v.Binary)), "步骤缺失或摘要不匹配")
		archive(r, Str(row, "project_id"), id, Str(row, "actor"), "app-"+Str(row, "commit_id")[:12], "binary", v.Binary, "")
		needsImage := slices.ContainsFunc(profile.Recipe.Steps, func(s Step) bool { return s.Kind == "image" })
		if needsImage {
			Check(OCI(v.OCI, v.Manifest) && r.Exists("SELECT 1 FROM build_steps WHERE build_id=$1 AND kind='image' AND evidence->>'digest'=$2", id, v.Manifest), "镜像摘要不一致")
			archive(r, Str(row, "project_id"), id, Str(row, "actor"), "image-"+Str(row, "commit_id")[:12]+".tar", "oci", v.OCI, v.Manifest)
		} else {
			Require(len(v.OCI) == 0, "存在未申请的镜像输出")
		}
	}
	endBuild(r, row, v.State, v.Code)
	return M{"state": v.State}
}
func syncBuild(r *Request, id string) {
	rows := r.Rows("SELECT * FROM builds WHERE id=$1 FOR UPDATE SKIP LOCKED", id)
	if len(rows) == 0 {
		return
	}
	row := rows[0]
	r.ID = Str(row, "request_id")
	r.Exec("UPDATE builds SET next_check=now()+interval '2 seconds' WHERE id=$1", id)
	state := Str(row, "state")
	switch state {
	case "queued":
		if time.Since(row["queued_at"].(time.Time)) > time.Hour {
			endBuild(r, row, "timeout", "timeout")
			return
		}
		failure := ""
		var placement p.Placement
		func() {
			defer func() {
				if v := recover(); v != nil {
					problem := ProblemFor(v)
					if problem.Status >= 500 {
						panic(v)
					}
					failure = "access"
					if problem.Status == 409 {
						failure = "unavailable"
					}
				}
			}()
			profile, a := checkBuild(r, row)
			cfg := profile.Recipe
			placement = r.Dispatch(a, []string{profile.Project}, cfg.Region, "build", cfg.Capability(), cfg.Node)
		}()
		if failure != "" {
			endBuild(r, row, "denied", failure)
			return
		}
		r.Exec("UPDATE builds SET node_id=$2,state='waiting' WHERE id=$1", id, placement.Node)
		note(r, id, "build", "dispatch", "waiting")
	case "waiting", "running", "cancelling":
		if state == "waiting" && time.Since(row["queued_at"].(time.Time)) > 10*time.Minute {
			if r.StatusOf(id, true).State == "cancelled" {
				endBuild(r, row, "timeout", "timeout")
				return
			}
		}
		out := r.StatusOf(id, false)
		switch out.State {
		case "waiting", "running", "cancelling":
			return
		case "cancelled", "denied":
			endBuild(r, row, out.State, "access")
		default:
			endBuild(r, row, "unknown", "unknown")
		}
	default:
		if row["notified"] == true {
			return
		}
		pipe := r.Fetch("pipeline", Str(row, "pipeline_id"), false)
		cfg := As[Profile](version(r, pipe, int(row["version"].(int32)))["content"])
		people := []string{cfg.Owner}
		if row["actor"] != cfg.Owner {
			people = append(people, Str(row, "actor"))
		}
		for _, user := range people {
			r.Notify(id, NewID(), p.Audience{Item: r.Item("pipeline", "read", pipe.ID), Group: pipe.Group, Subject: user}, cfg.Recipe.Channels, "BUILD-"+strconv.FormatInt(row["seq"].(int64), 10), state, "/delivery/builds?id="+id)
		}
		r.Exec("UPDATE builds SET notified=true WHERE id=$1", id)
	}
}
func reconcile(s *Server) {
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
			for _, row := range r.Rows("SELECT id FROM pipelines WHERE next_trigger<=now() ORDER BY next_trigger LIMIT 5") {
				id := Str(row, "id")
				Background(func() {
					done := false
					defer func() {
						if !done {
							r.Exec("UPDATE pipelines SET next_trigger=NULL,blocked_reason='reauthorize' WHERE id=$1 AND next_trigger<=now()", id)
						}
					}()
					req := s.Background()
					req.TX(func() any { scheduled(req, id); return nil })
					done = true
				})
			}
			for _, row := range r.Rows(`SELECT id,'build' kind,next_check FROM builds WHERE NOT notified AND next_check<=now()
    UNION ALL SELECT id,'release',next_check FROM releases WHERE NOT notified AND state!='draft' AND (state!='pending' OR requested_at<now()-interval '1 hour') AND next_check<=now()
    ORDER BY next_check LIMIT 12`) {
				Background(func() {
					req := s.Background()
					req.TX(func() any {
						if row["kind"] == "build" {
							syncBuild(req, Str(row, "id"))
						} else {
							syncRelease(req, Str(row, "id"))
						}
						return nil
					})
				})
			}
			sweepOTA(s)
		})
	}
}
