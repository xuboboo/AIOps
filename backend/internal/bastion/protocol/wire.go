// Package protocol deliberately has no general-purpose terminal byte-stream type.
// A frame must describe one complete vetted operation before any SSH I/O.
package protocol

import (
	"bytes"
	"encoding/json"
	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"regexp"
	"slices"
	"unicode/utf8"
)

// MaxSSHFileBytes is the per-transfer ceiling for interactive SFTP. It is a
// protocol bound, not a quota: sessions may transfer multiple files.
const MaxSSHFileBytes = 64 << 20

type Ticket struct {
	Session string `json:"session_id"`
	Ticket  string `json:"ticket"`
	Cols    int    `json:"cols,omitempty"`
	Rows    int    `json:"rows,omitempty"`
}
type Lease struct {
	Session string `json:"session_id"`
	Secret  string `json:"lease"`
}
type Work struct {
	Lease
	Delegation string        `json:"delegation_id"`
	Endpoint   p.SSHEndpoint `json:"endpoint"`
	Mode       string        `json:"mode"`
	Operations []string      `json:"operations"`
	FileRoot   string        `json:"file_root,omitempty"`
}
type Frame struct {
	Op         string `json:"op"`
	Name       string `json:"name,omitempty"`
	Data       []byte `json:"data,omitempty"`
	Cols       int    `json:"cols,omitempty"`
	Rows       int    `json:"rows,omitempty"`
	TransferID string `json:"transfer_id,omitempty"`
	Offset     int64  `json:"offset,omitempty"`
	Size       int64  `json:"size,omitempty"`
}
type Operation struct {
	Lease
	Kind string `json:"kind"`
	Name string `json:"name"`
}
type Verdict struct {
	ID    string `json:"id"`
	Allow bool   `json:"allow"`
}
type Result struct {
	Lease
	ID      string                 `json:"id"`
	Code    string                 `json:"code"`
	Reading *controlledssh.Reading `json:"reading,omitempty"`
	Bytes   int                    `json:"bytes"`
	Digest  string                 `json:"sha256"`
}
type Close struct {
	Lease
	Reason string `json:"reason"`
}

type CommandInput struct {
	Lease
	Command string `json:"command"`
}
type CommandVerdict struct {
	ID     string `json:"id"`
	Allow  bool   `json:"allow"`
	Reason string `json:"reason,omitempty"`
}
type TerminalEvent struct {
	Seq       int64  `json:"seq"`
	OffsetMS  int64  `json:"offset_ms"`
	Direction string `json:"direction"`
	Data      []byte `json:"data"`
}
type EventBatch struct {
	Lease
	Events []TerminalEvent `json:"events"`
}
type SizeInput struct {
	Lease
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// Only non-executable numeric test reports may cross the independent file channel.
type Report struct {
	Health int   `json:"health"`
	Space  int   `json:"space"`
	Uptime int64 `json:"uptime"`
}

var ReportName = regexp.MustCompile(`^report-[0-9]{1,16}\.json$`)
var Sum = regexp.MustCompile(`^[a-f0-9]{64}$`)

func ReportBody(src []byte) bool {
	if len(src) > 256 || !utf8.Valid(src) {
		return false
	}
	var v Report
	if json.Unmarshal(src, &v) != nil || v.Health != 1 || v.Space < 0 || v.Space > 100 || v.Uptime < 0 || v.Uptime > 3155760000 {
		return false
	}
	return bytes.Equal(src, JSON(v))
}
func Allowed(mode, op, name string, ops []string) bool {
	if !slices.Contains(ops, op) {
		return false
	}
	switch mode {
	case "readonly":
		return op == "command" && controlledssh.IsCheck(name)
	case "files":
		switch op {
		case "list":
			return name == ""
		case "upload", "download":
			return ReportName.MatchString(name)
		}
	case "ssh":
		return op == "list" || op == "upload" || op == "download"
	}
	return false
}
func SafeFrame(src []byte) (out Frame) {
	deny := Frame{Op: "blocked"}
	defer func() {
		if recover() != nil {
			out = deny
		}
	}()
	if len(src) > 1024 {
		return deny
	}
	Decode(src, &out)
	// Reject duplicate keys and alternate encodings. Clients send the documented canonical shape.
	if !bytes.Equal(src, JSON(out)) {
		return deny
	}
	if out.Op == "upload" {
		if !ReportBody(out.Data) {
			return deny
		}
	} else if len(out.Data) > 0 {
		return deny
	}
	return out
}
func IsReason(code string) bool {
	return OneOf(code, "exit", "disconnected", "revoked", "authorization", "host_identity", "account", "destination", "certificate", "connection", "timeout", "policy", "unknown", "idle", "expired", "interrupt", "storage")
}
