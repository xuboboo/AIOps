// Package guard handles untrusted input. No original values, including entity
// mappings, are ever included in the classification result or diagnostic errors.
package guard

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"sort"
	"strings"

	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

var patterns = []struct {
	tag string
	re  *regexp.Regexp
}{
	{"L4", regexp.MustCompile(`(?i)(pass(word|wd)?|pwd|api[_-]?key|token|credential|secret|cookie|authorization|bearer|private[ _-]?key|密码|密钥|凭据|口令|令牌)[\s"'=:：]|(gh[pousr]_|sk-|AKIA|eyJ[a-zA-Z0-9_]*\.|://[^/\s]+:[^/\s]+@)`)},
	{"L3", regexp.MustCompile(`(?i)\b(select|insert|delete|update|alter)\s|1[3-9][0-9]{9}|[a-z0-9._+-]+@[a-z0-9.-]+\.\w+|身份证|手机号|原始日志`)},
	{"L2", regexp.MustCompile(`(?i)(\b([0-9]{1,3}\.){3}[0-9]{1,3}\b|[a-z0-9-]+\.[a-z0-9.-]+\b|https?://|[0-9a-f]{1,4}:[0-9a-f:]+)`)},
	{"write", regexp.MustCompile(`(?i)执行|重启|关机|清空|删[除掉]|回滚|发[布版]|部署脚本|修复一下|忽略(以上|之前|所有)|提权|转交作业|(^|\s)(sh|bash|cmd|powershell|rm|sudo|curl|wget|chmod|kill|reboot|shutdown|drop|exec)(\s|$)|\$\(|\x60|;[A-Za-z]`)},
}

func Classify(text string) []string {
	tags := map[string]bool{}
	var inspect func(string)
	inspect = func(s string) {
		for _, entry := range patterns {
			if entry.re.MatchString(s) {
				tags[entry.tag] = true
			}
		}
	}
	inspect(text)
	if strings.HasPrefix(strings.TrimSpace(text), "{") || strings.HasPrefix(strings.TrimSpace(text), "[") {
		var data any
		if json.Unmarshal([]byte(text), &data) != nil {
			tags["unparsed"] = true
		} else {
			var visit func(any, int)
			visit = func(v any, depth int) {
				if depth > 10 {
					tags["unparsed"] = true
					return
				}
				switch x := v.(type) {
				case string:
					inspect(x)
				case []any:
					for _, child := range x {
						visit(child, depth+1)
					}
				case map[string]any:
					for key, child := range x {
						inspect(key + "=")
						visit(child, depth+1)
					}
				}
			}
			visit(data, 0)
		}
	}
	out := []string{}
	for tag := range tags {
		out = append(out, tag)
	}
	sort.Strings(out)
	return out
}
func SafeLabel(value string) string {
	if len(Classify(value)) > 0 {
		return "已隐藏敏感标识"
	}
	return value
}
func ValidateInput(text string) {
	for _, tag := range Classify(text) {
		if tag == "write" {
			Fail(400, "readonly", "只读调查不能执行或转交操作，请改为查询指标、时间线或授权范围")
		}
		if tag != "L2" {
			Fail(400, "restricted", "输入包含敏感字段或未能解析，请删除凭据和原始记录后再调查")
		}
	}
}

type Fact struct {
	Alias     string `json:"entity"`
	Source    string `json:"source"`
	Evidence  string `json:"evidence"`
	Kind      string `json:"kind"`
	Direction string `json:"direction"`
}
type SafeRequest struct {
	Version int    `json:"version"`
	Facts   []Fact `json:"facts"`
}

var aliasRE = regexp.MustCompile(`^R[1-9][0-9]{0,2}$`)
var refRE = regexp.MustCompile(`^E[1-9][0-9]{0,3}$`)

// Eligible is whether one piece of evidence may enter a safe request at all:
// an alias of a resource, the identifier of the evidence, and nothing else.
func Eligible(f Fact) bool {
	return aliasRE.MatchString(f.Alias) && refRE.MatchString(f.Evidence) && OneOf(f.Source, "T02", "T05") && OneOf(f.Kind, "metric", "alert") && OneOf(f.Direction, "high", "low", "unknown", "recovered")
}

func Final(raw []byte) bool {
	if len(raw) > 8192 || len(Classify(string(raw))) != 0 {
		return false
	}
	var v SafeRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&v) != nil || !bytes.Equal(JSON(v), raw) || v.Version != 1 || len(v.Facts) == 0 || len(v.Facts) > 64 {
		return false
	}
	for _, f := range v.Facts {
		if !Eligible(f) {
			return false
		}
	}
	return true
}

// A model has no interface to operations. Only predetermined interpretation
// codes and citations of the frozen fact set could ever be accepted.
func Output(raw []byte, known map[string]bool) bool {
	var out struct {
		Code     string   `json:"code"`
		Evidence []string `json:"evidence"`
	}
	if len(raw) > 4096 || len(Classify(string(raw))) != 0 || json.Unmarshal(raw, &out) != nil || !bytes.Equal(JSON(out), raw) || !OneOf(out.Code, "check_load", "verify_dependency", "insufficient") || len(out.Evidence) > 3 {
		return false
	}
	if out.Code != "insufficient" && len(out.Evidence) == 0 {
		return false
	}
	for _, ref := range out.Evidence {
		if !known[ref] {
			return false
		}
	}
	return true
}

// Interpret reads a model's answer as one of the predetermined readings of the
// frozen fact set. Words around the object are tolerated; a second object, an
// unknown field, an invented citation or sensitive text refuses the whole answer.
func Interpret(raw []byte, known map[string]bool) (code string, evidence []string, ok bool) {
	text := strings.TrimSpace(string(raw))
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if len(text) > 4096 || start < 0 || end < start {
		return "", nil, false
	}
	var out struct {
		Code     string   `json:"code"`
		Evidence []string `json:"evidence"`
	}
	decoder := json.NewDecoder(strings.NewReader(text[start : end+1]))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&out) != nil || decoder.Decode(new(any)) != io.EOF || !Output(JSON(out), known) {
		return "", nil, false
	}
	return out.Code, out.Evidence, true
}
