package automation

import (
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

const jobOccupancyTTL = 300

type jobOccupancy struct {
	ID     string   `json:"id"`
	State  string   `json:"state"`
	Scopes []string `json:"scopes"`
}

func acquireJobOccupancy(r *Request, plan Plan, id string, a Authority) jobOccupancy {
	scopes := make([]string, 0, len(plan.Targets))
	for _, host := range plan.hostIDs() {
		scopes = append(scopes, "server:"+host)
	}
	var out jobOccupancy
	r.System("occupancies/acquire", M{"group_id": plan.Group, "job_id": id, "delegation_id": a.Delegation,
		"mode": "read", "scopes": scopes, "ttl_seconds": jobOccupancyTTL}, &out)
	return out
}

func renewJobOccupancy(r *Request, id, occupancy string) (string, bool) {
	var out jobOccupancy
	ok := true
	func() {
		defer func() {
			if v := recover(); v != nil {
				ok = false
			}
		}()
		r.System("occupancies/renew", M{"occupancy_id": occupancy, "job_id": id, "ttl_seconds": jobOccupancyTTL}, &out)
	}()
	return out.State, ok
}

func settleJobOccupancy(r *Request, row M, state string) {
	id := Str(row, "occupancy_id")
	if id == "" {
		return
	}
	outcome := state
	if outcome == "partial" {
		outcome = "failed"
	}
	if !OneOf(outcome, "succeeded", "failed", "denied", "cancelled", "timeout", "unknown") {
		outcome = "unknown"
	}
	var out jobOccupancy
	r.System("occupancies/release", M{"occupancy_id": id, "job_id": Str(row, "id"), "outcome": outcome}, &out)
}
