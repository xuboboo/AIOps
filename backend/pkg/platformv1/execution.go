package platformv1

// Assignment describes placement, not executable input. Targets and capability
// are checked against both the immutable delegation and deployment policy.
type Assignment struct {
	Manifest
	Delegation string   `json:"delegation_id"`
	Pool       string   `json:"pool"`
	Region     string   `json:"region"`
	Capability string   `json:"capability"`
	Targets    []string `json:"targets"`
	Node       string   `json:"node_id,omitempty"`
}
type Offer struct {
	Module     string `json:"module"`
	Job        string `json:"job_id"`
	Request    string `json:"request_id"`
	Delegation string `json:"delegation_id"`
	Node       string `json:"node_id"`
}
type Claim struct {
	Offer
	Lease string `json:"lease"`
}
type LeaseProof struct {
	Claim
	Worker      string `json:"worker"`
	Fingerprint string `json:"fingerprint"`
	Result      bool   `json:"result"`
}
type Placement struct {
	State      string `json:"state"`
	Node       string `json:"node_id"`
	Pool       string `json:"pool"`
	Capability string `json:"capability"`
	Region     string `json:"region"`
}
type Completion struct {
	Claim
	State string `json:"state"`
}
