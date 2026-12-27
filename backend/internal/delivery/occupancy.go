package delivery

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// A release writes only under its target server's artifacts tree. We therefore
// occupy the whole target server conservatively so that two applications or
// environments cannot write the same host concurrently. Unknown (not a guessed
// terminal state) keeps the occupancy and must be closed by two-person review.

const releaseOccupancyTTL = 300

type releaseOccupancy struct {
	ID     string   `json:"id"`
	State  string   `json:"state"`
	Scopes []string `json:"scopes"`
}

func acquireReleaseOccupancy(r *Request, cfg plan, id string, a Authority) releaseOccupancy {
	var out releaseOccupancy
	r.System("occupancies/acquire", M{
		"group_id": cfg.Group, "job_id": id, "delegation_id": a.Delegation,
		"mode": "write", "scopes": []string{"server:" + cfg.Target.Host.Server}, "ttl_seconds": releaseOccupancyTTL,
	}, &out)
	return out
}

func renewReleaseOccupancy(r *Request, id, occupancy string) (string, bool) {
	var out releaseOccupancy
	ok := true
	func() {
		defer func() {
			if v := recover(); v != nil {
				ok = false
			}
		}()
		r.System("occupancies/renew", M{"occupancy_id": occupancy, "job_id": id, "ttl_seconds": releaseOccupancyTTL}, &out)
	}()
	return out.State, ok
}

func settleReleaseOccupancy(r *Request, row M, state string) {
	id := Str(row, "occupancy_id")
	if id == "" {
		return
	}
	outcome := state
	if !OneOf(outcome, "succeeded", "failed", "denied", "cancelled", "timeout", "unknown") {
		outcome = "unknown"
	}
	var out releaseOccupancy
	r.System("occupancies/release", M{"occupancy_id": id, "job_id": Str(row, "id"), "outcome": outcome}, &out)
}
