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
	Toolchain = "go1.26.11"
	Image     = "golang@sha256:dc40a13b61304647ed7e5d581d246b86413dfc29d63c6d018310feb93cd98fc0"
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
	Commit string `json:"commit"`
	Main   []byte `json:"main"`
}
type Step struct {
	Kind     string `json:"kind"`
	Seconds  int    `json:"seconds,omitempty"`
	Expected string `json:"expected,omitempty"`
}
type Recipe struct {
	Mode          string   `json:"mode"`
	Node          string   `json:"node_id"`
	Region        string   `json:"region"`
	Steps         []Step   `json:"steps"`
	Timeout       int      `json:"timeout_seconds"`
	Parameters    []string `json:"parameters"`
	Manual        bool     `json:"manual"`
	Events        []string `json:"events"`
	Reference     string   `json:"ref"`
	Path          string   `json:"path"`
	Interval      int      `json:"interval_minutes"`
	SkipUnchanged bool     `json:"skip_unchanged"`
	Channels      []string `json:"channels"`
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

type BuildInput struct {
	Recipe    Recipe `json:"recipe"`
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Source    []byte `json:"source"`
	Digest    string `json:"digest"`
	Parameter string `json:"parameter"`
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
