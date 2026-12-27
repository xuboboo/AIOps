package delivery

import (
	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"strings"
	"time"
)

func releaseLease(r *Request, cl p.Claim, result bool) (M, plan, p.Placement) {
	Permit(r.Peer == "release-runner")
	place := r.VerifyWorker(cl, "release", result)
	row := releaseRow(r, cl.Job, true)
	cfg := snapshot(row)
	Permit(row["node_id"] == cl.Node && place.Region == cfg.Target.Host.Region && place.Capability == "release-package" &&
		row["request_id"] == cl.Request && As[Authority](row["authority"]).Delegation == cl.Delegation)
	r.Resource = cl.Job
	return row, cfg, place
}
func releaseStart(r *Request, cl p.Claim) any {
	row, v, _ := releaseLease(r, cl, false)
	Check(row["state"] == "waiting", "申请不可重复执行")
	checkActor(r, row, v, true)
	content := verifyArtifact(r, v.current(r))
	r.Exec("UPDATE releases SET state='running',started_at=clock_timestamp() WHERE id=$1", r.Resource)
	note(r, r.Resource, "release", "verify", "running")
	return ReleaseInput{Endpoint: v.Target.Host, Application: v.App, Environment: v.Env, Directory: v.Directory, Previous: v.Before, Digest: v.Digest, Content: content}
}
func recheck(r *Request) any {
	var cl p.Claim
	input(r, &cl)
	row, v, _ := releaseLease(r, cl, false)
	Check(row["state"] == "running", "发布已停止")
	checkActor(r, row, v, true)
	v.current(r)
	note(r, r.Resource, "release", "authorize", "running")
	return M{"allow": true}
}
func endRelease(r *Request, row M, state, code string, proof M) {
	id := Str(row, "id")
	r.Exec("UPDATE releases SET state=$2,ended_at=clock_timestamp(),reason=$3,proof=$4,next_check=now() WHERE id=$1", id, state, code, proof)
	note(r, id, "release", "finish", state)
	if row["receipt"] != nil {
		resultAudit(r, row, "release", state)
	}
	settleReleaseOccupancy(r, row, state)
}
func releaseFinish(r *Request) any {
	var result ReleaseOutput
	input(r, &result)
	row, cfg, place := releaseLease(r, result.Claim, true)
	Check(OneOf(Str(row, "state"), "waiting", "running", "cancelling"), "不可覆盖已结束的发布")
	Require(OneOf(result.Code, "", "authorization", "certificate", "host_identity", "account", "destination", "connection", "policy", "drift", "digest", "upload", "unknown"), "无效发布结果")
	proof := M{"server_id": cfg.Target.Host.Server, "changed": false}
	state := "failed"
	switch result.Code {
	case "":
		Require(result.Digest == cfg.Digest && row["started_at"] != nil, "未收到完整校验回执")
		if place.State == "cancelling" || row["state"] == "cancelling" {
			state = "unknown"
			result.Code = "unknown"
			break
		}
		cfg.current(r)
		state = "succeeded"
		proof = M{"server_id": cfg.Target.Host.Server, "changed": true, "before": cfg.Before, "after": cfg.Digest, "readback": true}
		r.Exec(`INSERT INTO live_releases(application_id,environment_id,release_id) VALUES($1,$2,$3)
    ON CONFLICT(application_id,environment_id) DO UPDATE SET release_id=excluded.release_id`, cfg.App, cfg.Env, r.Resource)
	case "unknown":
		state = "unknown"
	case "authorization", "policy":
		state = "denied"
	}
	if state == "unknown" {
		delete(proof, "changed")
	} else if place.State == "cancelling" {
		state = "cancelled"
	}
	endRelease(r, row, state, result.Code, proof)
	return M{"state": state}
}
func cancelRelease(r *Request) any {
	var v struct{ Reason string }
	input(r, &v)
	row := releaseRow(r, r.Resource, true)
	cfg := snapshot(row)
	same(r, cfg.Group, cfg.items(r, r.Resource, "cancel")...)
	reason := Text(v.Reason, 160)
	switch row["state"] {
	case "draft", "pending", "queued":
		endRelease(r, row, "cancelled", "cancelled", M{})
	case "waiting", "running":
		out := r.StatusOf(r.Resource, true)
		if out.State == "cancelled" {
			endRelease(r, row, "cancelled", "cancelled", M{})
		} else {
			Check(out.State == "cancelling", "当前执行需现场核验")
			r.Exec("UPDATE releases SET state='cancelling' WHERE id=$1", r.Resource)
		}
	default:
		Fail(409, "state", "不可取消")
	}
	r.Exec("UPDATE releases SET cancel_reason=$1,cancelled_by=$2,cancelled_at=clock_timestamp() WHERE id=$3", reason, r.Subject, r.Resource)
	note(r, r.Resource, "release", "cancel", "requested")
	return M{"accepted": true}
}
func syncRelease(r *Request, id string) {
	rows := r.Rows("SELECT * FROM releases WHERE id=$1 FOR UPDATE SKIP LOCKED", id)
	if len(rows) == 0 {
		return
	}
	row := rows[0]
	cfg := snapshot(row)
	if row["request_id"] != nil {
		r.ID = Str(row, "request_id")
	}
	r.Exec("UPDATE releases SET next_check=now()+interval '2 seconds' WHERE id=$1", id)
	state := Str(row, "state")
	if OneOf(state, "waiting", "running", "cancelling") && Str(row, "occupancy_id") != "" {
		occState, ok := renewReleaseOccupancy(r, id, Str(row, "occupancy_id"))
		if ok && (occState == "unknown" || occState == "released") {
			endRelease(r, row, "unknown", "occupancy_"+occState, M{})
			return
		}
	}
	switch state {
	case "draft":
		return
	case "pending":
		if time.Since(row["requested_at"].(time.Time)) >= time.Hour {
			endRelease(r, row, "timeout", "approval", M{})
		}
	case "queued":
		var place p.Placement
		code := ""
		func() {
			defer func() {
				if v := recover(); v != nil {
					problem := ProblemFor(v)
					if problem.Status >= 500 {
						panic(v)
					}
					code = "authorization"
					switch {
					case problem.Status == 409 && strings.HasSuffix(problem.Code, "occupancy_conflict"),
						problem.Status == 409 && strings.HasSuffix(problem.Code, "occupancy_finished"):
						code = "occupancy"
					case problem.Status == 409 && strings.HasSuffix(problem.Code, "occupancy_unknown"):
						code = "unknown"
					case problem.Status == 409:
						code = "precondition"
					}
				}
			}()
			a := checkActor(r, row, cfg, true)
			cfg.current(r)
			occ := acquireReleaseOccupancy(r, cfg, id, a)
			if occ.ID != "" {
				r.Exec("UPDATE releases SET occupancy_id=$1 WHERE id=$2", occ.ID, id)
				row["occupancy_id"] = occ.ID
			}
			if occ.State == "unknown" {
				code = "unknown"
				return
			}
			place = r.Dispatch(a, []string{cfg.Target.Host.Server}, cfg.Target.Host.Region, "release", "release-package", "")
		}()
		if code == "unknown" {
			endRelease(r, row, "unknown", "occupancy_unknown", M{})
			return
		}
		if code != "" {
			endRelease(r, row, "denied", code, M{})
			return
		}
		r.Exec("UPDATE releases SET state='waiting',node_id=$1 WHERE id=$2", place.Node, id)
		note(r, id, "release", "dispatch", "waiting")
	case "waiting", "running", "cancelling":
		cancel := state == "waiting" && time.Since(row["reviewed_at"].(time.Time)) > 10*time.Minute
		place := r.StatusOf(id, cancel)
		switch place.State {
		case "waiting", "running", "cancelling":
			return
		case "cancelled", "denied":
			endRelease(r, row, place.State, "stopped", M{})
		default:
			endRelease(r, row, "unknown", "unknown", M{})
		}
	default:
		if row["notified"] == true {
			return
		}
		r.Notify(id, NewID(), p.Audience{Item: r.Item("release", "read", id), Group: cfg.Group, Subject: Str(row, "actor")}, []string{"inbox"}, "RELEASE-"+id[:8], state, "/delivery/releases?id="+id)
		r.Exec("UPDATE releases SET notified=true WHERE id=$1", id)
	}
}
