package platformv1

// Access contains an optional collection token scope plus the remaining
// resources required by the requested operation. All use the same group.
type Access struct {
	Group string `json:"group_id"`
	Token *Item  `json:"token,omitempty"`
	Items []Item `json:"items"`
}
type Exchange struct {
	Access
	Connection string `json:"connection_id"`
	Consumer   string `json:"consumer"`
	Operation  string `json:"operation"`
	Payload    []byte `json:"payload,omitempty"`
}
type Response struct {
	Body        []byte `json:"body,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Storage     string `json:"storage_id"`
	Version     int    `json:"credential_version"`
	Provider    string `json:"provider"`
}
