package delivery

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

var settingKey = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_-]{0,63}$")
var sensitiveKey = regexp.MustCompile("(?i)password|passwd|secret|token|private.?key|api.?key|authorization|cookie|credential")

// Keep configuration profiles flat, deterministic and free of ambiguous
// duplicate fields. They are data only and never evaluated as commands.
func settings(raw []byte) M {
	Require(len(raw) > 0 && len(raw) <= 65536 && utf8.Valid(raw), "配置必须为 64 KiB 以内的 UTF-8 JSON")
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	start, e := d.Token()
	Require(e == nil && start == json.Delim('{'), "配置必须为 JSON 对象")
	out := M{}
	for d.More() {
		k, e := d.Token()
		key, ok := k.(string)
		Require(e == nil && ok && settingKey.MatchString(key) && !sensitiveKey.MatchString(key), "键名无效，禁止凭据字段")
		_, duplicate := out[key]
		Require(!duplicate && len(out) < 128, "配置存在重复键或超过 128 项")
		v, e := d.Token()
		Require(e == nil, "配置项解析失败")
		switch x := v.(type) {
		case bool:
		case json.Number:
			n, err := x.Int64()
			Require(err == nil && n >= -9007199254740991 && n <= 9007199254740991, "数值超出浏览器可精确显示的整数范围")
		case string:
			Require(len(x) <= 512 && !strings.ContainsAny(x, "\r\n\x00"), "字符串过长或包含控制字符")
		default:
			Require(false, "仅支持字符串、整数和布尔值")
		}
		out[key] = v
	}
	end, e := d.Token()
	Require(e == nil && end == json.Delim('}') && len(out) > 0, "配置为空或不完整")
	_, e = d.Token()
	Require(e == io.EOF, "配置后存在额外内容")
	return out
}

func saveSettings(r *Request) any {
	var in struct {
		Project       string `json:"project_id"`
		Name, Content string
	}
	input(r, &in)
	project := r.Get("project", in.Project, "upload")
	same(r, project.Group, r.Item("project", "artifacts", project.ID), r.Item("project", "upload", project.ID))
	Require(settingKey.MatchString(in.Name), "名称须以英文字母开头，仅允许字母、数字、下划线和短横线")
	body := JSON(settings([]byte(in.Content)))
	Require(len(body) <= 65536, "规范化后的配置超过 64 KiB")
	out := archive(r, project.ID, "", r.Subject, in.Name+".config.json", "file", body, "")
	r.Resource = Str(out, "id")
	r.Status = 201
	return out
}

func settingDiff(r *Request) any {
	row := release(r).(M)
	project := Str(row, "project_id")
	p := r.Get("project", project, "read")
	same(r, p.Group, r.Item("project", "artifacts", project), r.Item("project", "download", project))
	read := func(id, digest string) M {
		file := artifact(r, id, false)
		Permit(file["project_id"] == project && file["digest"] == digest)
		Require(strings.HasSuffix(Str(file, "name"), ".config.json") && file["bytes"].(int64) <= 65536, "当前或前一版本不是标准配置制品")
		return settings(verifyArtifact(r, file))
	}
	current := read(Str(row, "artifact_id"), Str(row, "after"))
	before := M{}
	if prior := Str(row, "previous_id"); prior != "" {
		old := snapshot(releaseRow(r, prior, false))
		Permit(old.Project == project && old.Env == row["environment_id"] && old.App == row["application_id"])
		same(r, p.Group, r.Item("release", "read", prior))
		before = read(old.Artifact, Str(row, "before"))
	}
	keys := []string{}
	for k := range current {
		keys = append(keys, k)
	}
	for k := range before {
		if _, ok := current[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	changes := []M{}
	for _, k := range keys {
		a, was := before[k]
		b, is := current[k]
		if reflect.DeepEqual(a, b) {
			continue
		}
		op := "changed"
		if !was {
			op = "added"
		} else if !is {
			op = "removed"
		}
		changes = append(changes, M{"field": k, "operation": op, "before": a, "after": b})
	}
	return M{"changes": changes, "digest": row["after"]}
}
