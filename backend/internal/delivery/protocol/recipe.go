// Package protocol defines the complete language accepted at the build boundary.
// Both the controller and the runner reject extra and unrecognized input.
package protocol

import (
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"regexp"
	"slices"
	"strings"
)

const (
	Native    = "native-package"
	Container = "container-package"
	Release   = "release-package"
	Toolchain = "go1.26.12"
	Image     = "golang@sha256:a446c5af8caa4baa7ca94c57ed5c790ad749df3e5795c2fbf429c54c6488655a"
)

var Label = regexp.MustCompile(`^[A-Za-z0-9][a-zA-Z0-9_.-]{0,63}$`)
var SHA = regexp.MustCompile(`^[0-9a-f]{40}$`)
var HashRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
var refRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./-]{0,128}$`)

func ValidRef(s string) bool {
	return refRE.MatchString(s) && !strings.Contains(s, "..") && !strings.Contains(s, "//") && !strings.HasSuffix(s, "/") && !strings.HasSuffix(s, ".lock")
}

// The first attested source profile is a single, dependency-free Go binary.
// This grammar excludes directives, paths, arguments and data-dependent code.
var safeGo = regexp.MustCompile(`\Apackage main\n\nfunc main\(\) \{ println\("[a-zA-Z0-9_. -]{1,72}"\) \}\n\z`)

func SafeSource(data []byte) bool { return len(data) < 180 && safeGo.Match(data) }

type Source struct {
	Commit  string `json:"commit"`
	Main    []byte `json:"main,omitempty"`
	Archive []byte `json:"archive,omitempty"`
}

// Parameter is one pipeline input shown on the manual build form. The first
// release supports the Jenkins-style String, Text, Boolean and Choice inputs.
// Secret values are intentionally not accepted here: they use the platform
// credential vault and a credential reference.
type Parameter struct {
	Name     string   `json:"name"`
	Label    string   `json:"label,omitempty"`
	Type     string   `json:"type"`
	Default  string   `json:"default,omitempty"`
	Required bool     `json:"required,omitempty"`
	Choices  []string `json:"choices,omitempty"`
	Help     string   `json:"help,omitempty"`
}
type Step struct {
	Kind     string `json:"kind"`
	Seconds  int    `json:"seconds,omitempty"`
	Expected string `json:"expected,omitempty"`
}
type Recipe struct {
	Mode          string      `json:"mode"`
	Node          string      `json:"node_id"`
	Region        string      `json:"region"`
	Steps         []Step      `json:"steps"`
	Timeout       int         `json:"timeout_seconds"`
	Parameters    []string    `json:"parameters"`
	Manual        bool        `json:"manual"`
	Events        []string    `json:"events"`
	Reference     string      `json:"ref"`
	Path          string      `json:"path"`
	Target        string      `json:"target,omitempty"`
	Params        []Parameter `json:"params,omitempty"`
	Interval      int         `json:"interval_minutes"`
	SkipUnchanged bool        `json:"skip_unchanged"`
	Channels      []string    `json:"channels"`
}

func Default() Recipe {
	return Recipe{Mode: "container", Steps: []Step{{Kind: "pull"}, {Kind: "validate"}, {Kind: "compile"}, {Kind: "test"}, {Kind: "archive"}},
		Timeout: 120, Parameters: []string{"default"}, Manual: true, Channels: []string{"inbox"}, Events: []string{}}
}
func (r Recipe) Capability() string {
	if r.Mode == "container" || slices.ContainsFunc(r.Steps, func(s Step) bool { return s.Kind == "image" }) {
		return Container
	}
	return Native
}
func (r Recipe) Valid() bool {
	if !OneOf(r.Mode, "native", "container") || r.Mode == "native" && !IsID(r.Node) || r.Node != "" && !IsID(r.Node) || len(r.Region) > 80 ||
		r.Timeout < 5 || r.Timeout > 600 || len(r.Steps) < 3 || len(r.Steps) > 24 || len(r.Parameters) == 0 || len(r.Parameters) > 16 ||
		(r.Reference != "" && !ValidRef(r.Reference)) || !OneOf(r.Path, "", "main.go", "README.md") || r.Interval < 0 || r.Interval > 1440 ||
		len(r.Events) > 3 || len(r.Channels) > 5 {
		return false
	}
	for _, v := range r.Events {
		if !OneOf(v, "push", "tag", "merge") {
			return false
		}
	}
	for _, v := range r.Channels {
		if v != "inbox" && !IsID(v) {
			return false
		}
	}
	for _, v := range r.Parameters {
		if !Label.MatchString(v) {
			return false
		}
	}
	if r.Target != "" && !validBuildTarget(r.Target) {
		return false
	}
	names, total := map[string]bool{}, 0
	for _, p := range r.Params {
		if len(r.Params) > 16 || !paramName.MatchString(p.Name) || names[p.Name] ||
			len([]rune(p.Label)) > 80 || len([]rune(p.Help)) > 240 || !OneOf(p.Type, "string", "text", "boolean", "choice") {
			return false
		}
		names[p.Name] = true
		switch p.Type {
		case "string":
			if len(p.Choices) != 0 || len(p.Default) > 1024 || strings.ContainsAny(p.Default, "\x00\r\n") {
				return false
			}
		case "text":
			if len(p.Choices) != 0 || len(p.Default) > 8192 || strings.ContainsRune(p.Default, 0) {
				return false
			}
		case "boolean":
			if len(p.Choices) != 0 || p.Default != "" && p.Default != "true" && p.Default != "false" {
				return false
			}
		case "choice":
			if len(p.Choices) == 0 || len(p.Choices) > 64 {
				return false
			}
			seen := map[string]bool{}
			for _, v := range p.Choices {
				if v == "" || len(v) > 128 || strings.ContainsAny(v, "\x00\r\n") || seen[v] {
					return false
				}
				seen[v] = true
			}
			if p.Default != "" && !seen[p.Default] {
				return false
			}
		}
		total += len(p.Default)
		for _, v := range p.Choices {
			total += len(v)
		}
	}
	if total > 64<<10 {
		return false
	}
	compiled, archive, image := false, false, false
	for i, step := range r.Steps {
		if i == 0 && step.Kind != "pull" || step.Kind != "wait" && step.Seconds != 0 || step.Kind != "test" && step.Expected != "" {
			return false
		}
		switch step.Kind {
		case "pull":
			if i != 0 {
				return false
			}
		case "validate", "dependencies":
		case "compile":
			if compiled {
				return false
			}
			compiled = true
		case "test":
			if !compiled || step.Expected != "" && !Label.MatchString(step.Expected) {
				return false
			}
		case "wait":
			if step.Seconds < 1 || step.Seconds > 60 {
				return false
			}
		case "archive":
			if !compiled || archive {
				return false
			}
			archive = true
		case "image":
			if !compiled || image {
				return false
			}
			image = true
		default:
			return false
		}
	}
	return compiled && archive
}

var paramName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,31}$`)

// validBuildTarget limits the Go package directory to one relative path below
// the repository root. It is passed to go build as one argument, never to a
// shell, and cannot address a parent directory.
func validBuildTarget(s string) bool {
	if s == "" || s == "." {
		return true
	}
	if len(s) > 200 || strings.HasPrefix(s, "/") || strings.ContainsAny(s, "\\ \t\r\n\x00") || strings.Contains(s, "...") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part == "." || part == ".." || !Label.MatchString(part) {
			return false
		}
	}
	return true
}

// Resolve applies defaults and validates the submitted values. Unknown names
// are rejected rather than ignored so a caller can never smuggle extra input
// into the build boundary.
func (r Recipe) Resolve(values map[string]string) (map[string]string, bool) {
	known := make(map[string]bool, len(r.Params))
	for _, p := range r.Params {
		known[p.Name] = true
	}
	for name := range values {
		if !known[name] {
			return nil, false
		}
	}
	out := make(map[string]string, len(r.Params))
	total := 0
	for _, p := range r.Params {
		v, ok := values[p.Name]
		if !ok {
			v = p.Default
		}
		switch p.Type {
		case "choice":
			if v == "" {
				v = p.Choices[0]
			}
			if !slices.Contains(p.Choices, v) {
				return nil, false
			}
		case "boolean":
			if v == "" {
				v = "false"
			}
			if v != "true" && v != "false" {
				return nil, false
			}
		case "string":
			if len(v) > 1024 || strings.ContainsAny(v, "\x00\r\n") || p.Required && strings.TrimSpace(v) == "" {
				return nil, false
			}
		case "text":
			if len(v) > 8192 || strings.ContainsRune(v, 0) || p.Required && strings.TrimSpace(v) == "" {
				return nil, false
			}
		}
		total += len(v)
		out[p.Name] = v
	}
	if total > 64<<10 {
		return nil, false
	}
	return out, true
}

type BuildInput struct {
	Recipe     Recipe            `json:"recipe"`
	Version    string            `json:"version"`
	Commit     string            `json:"commit"`
	Source     []byte            `json:"source"`
	Digest     string            `json:"digest"`
	Parameter  string            `json:"parameter"`
	SourceKind string            `json:"source_kind,omitempty"`
	Params     map[string]string `json:"params,omitempty"`
}
type Progress struct {
	Tool   string  `json:"tool"`
	Claim  p.Claim `json:"claim"`
	Step   int     `json:"step"`
	State  string  `json:"state"`
	Code   string  `json:"code"`
	Digest string  `json:"digest"`
}
type Output struct {
	Manifest string  `json:"manifest"`
	Claim    p.Claim `json:"claim"`
	State    string  `json:"state"`
	Code     string  `json:"code"`
	Binary   []byte  `json:"binary,omitempty"`
	OCI      []byte  `json:"oci,omitempty"`
}
