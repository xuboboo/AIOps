// Package platformv1 describes the versioned, internal mTLS contract.
package platformv1

type Item struct {
	Permission string `json:"permission"`
	Type       string `json:"resource_type"`
	ID         string `json:"resource_id"`
}
type Decision struct {
	Allow   bool     `json:"allow"`
	Subject string   `json:"subject"`
	Request string   `json:"request_id"`
	Group   string   `json:"group_id,omitempty"`
	Groups  []string `json:"groups,omitempty"`
	Owner   string   `json:"owner_group_id,omitempty"`
}
type Resource struct {
	Type   string `json:"resource_type"`
	ID     string `json:"resource_id"`
	Group  string `json:"group_id"`
	Target string `json:"target_group_id,omitempty"`
}
type Manifest struct {
	Job      string `json:"job_id"`
	Version  string `json:"template_version"`
	Items    []Item `json:"items"`
	TTL      int    `json:"expires_seconds,omitempty"`
	Triggers bool   `json:"allows_triggers,omitempty"`
}
type Grant struct {
	Manifest
	Audience string `json:"audience,omitempty"`
	Target   Item   `json:"target,omitempty"`
}
type Delegation struct {
	Receipt string `json:"receipt,omitempty"`
	ID      string `json:"delegation_id"`
	Group   string `json:"group_id"`
	Subject string `json:"subject"`
	Service string `json:"service_id"`
	Allow   bool   `json:"allow"`
}
type Identity struct {
	Receipt string   `json:"receipt"`
	Subject string   `json:"subject"`
	Groups  []string `json:"groups"`
}
type Event struct {
	ID       string         `json:"event_id"`
	Type     string         `json:"type"`
	Occurred string         `json:"occurred_at"`
	Actor    string         `json:"actor"`
	Request  string         `json:"request_id"`
	Resource string         `json:"resource_id"`
	Data     map[string]any `json:"data"`
}
