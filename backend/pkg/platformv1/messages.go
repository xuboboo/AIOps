package platformv1

import "time"

type Audience struct {
	Item    Item   `json:"item"`
	Group   string `json:"group_id"`
	Subject string `json:"subject,omitempty"`
}
type Recipient struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Notice struct {
	Audience
	Event     string    `json:"event_id"`
	Channel   string    `json:"channel"`
	Reference string    `json:"reference"`
	State     string    `json:"state"`
	Path      string    `json:"path"`
	Occurred  time.Time `json:"occurred_at"`
}
