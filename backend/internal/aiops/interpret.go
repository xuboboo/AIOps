package aiops

import (
	"net/http"
	"strings"
	"time"

	"github.com/xuboboo/AIOps/backend/internal/aiops/guard"
	. "github.com/xuboboo/AIOps/backend/pkg/module"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// What is asked of the model, and the only shape an answer may have.
const reading = "下面是一次只读调查中已确认的事实清单（JSON）。请只输出一个 JSON 对象，不要解释，不要使用 Markdown。" +
	"格式：{\"code\":\"check_load\",\"evidence\":[\"E1\"]}。code 只能是三者之一：" +
	"check_load 表示应优先检查该资源自身的负载；verify_dependency 表示应优先核查它依赖的资源；" +
	"insufficient 表示事实不足以判断，此时 evidence 为空数组。" +
	"evidence 最多 3 项，只能引用清单中出现的 evidence 值。\n事实清单：\n"

var readings = map[string]string{
	"check_load":        "优先检查该资源自身的负载",
	"verify_dependency": "优先核查它依赖的资源是否正常",
	"insufficient":      "现有事实不足以判断，建议补充指标或告警范围",
}

// Why a reading did not come back, in order of where it stopped.
var stopped = map[string]string{
	"filtered":    "事实清单未通过外发检查，没有发送",
	"policy":      "策略引用的模型不是本机推理服务，没有发送",
	"denied":      "当前身份无权使用策略引用的模型，没有发送",
	"unreachable": "模型出口暂不可用",
	"network":     "本机模型没有在时限内返回",
	"provider":    "本机模型拒绝了请求或暂不可用",
	"auth":        "本机模型拒绝了凭据",
	"format":      "模型返回的内容不符合约定的格式，没有采用",
}

// sent is whether an outcome used one of the investigation's model calls. A
// reading that was stopped before it left did not.
func sent(outcome string) bool {
	return outcome != "filtered" && outcome != "policy" && outcome != "denied"
}

// safeFacts is what may be said to a model about one investigation: a line per
// abnormal metric or alert, naming the resource by its alias and the evidence
// by its identifier. Normal readings, documents, jobs and builds never leave.
func safeFacts(seq []M) ([]guard.Fact, map[string]bool) {
	facts, known := []guard.Fact{}, map[string]bool{}
	for _, e := range seq {
		f := guard.Fact{Alias: Str(e, "alias"), Source: Str(e, "source"), Evidence: Str(e, "evidence_id"), Kind: Str(e, "kind"), Direction: Str(e, "direction")}
		if guard.Eligible(f) {
			facts = append(facts, f)
			known[f.Evidence] = true
		}
	}
	return facts, known
}

// assist tells the record page whether the caller may ask for a reading of this
// investigation, exactly what would be sent, and what earlier asks came to.
func assist(r *Request, row M) M {
	out := M{"allowed": false, "remaining": 0, "facts": []guard.Fact{}, "attempts": []M{}}
	cfg, _ := policy(r, Str(row, "group_id"))
	if cfg.Model == "" || cfg.Version < 1 || cfg.MaxModels < 1 {
		return out
	}
	out["model"] = M{"model_id": cfg.Model, "version": cfg.Version}
	facts, _ := safeFacts(row["evidence"].([]M))
	out["facts"] = facts
	attempts := r.Rows("SELECT attempt,outcome,in_tokens,out_tokens,duration_ms,started_at FROM model_attempts WHERE analysis_id=$1 ORDER BY attempt", row["id"])
	out["attempts"] = attempts
	used := 0
	for _, a := range attempts {
		if sent(Str(a, "outcome")) {
			used++
		}
	}
	out["remaining"] = max(cfg.MaxModels-used, 0)
	out["allowed"] = out["remaining"].(int) > 0 && len(facts) > 0 && row["expires_at"].(time.Time).After(Now())
	if latest := r.Rows("SELECT code,evidence,at FROM model_interpretations WHERE analysis_id=$1 ORDER BY at DESC LIMIT 1", row["id"]); len(latest) > 0 {
		latest[0]["text"] = readings[Str(latest[0], "code")]
		out["reading"] = latest[0]
	}
	return out
}

// askModel passes the facts to the platform's one model exit and reports where
// the answer stopped, if it did. Only a usable answer carries its text back.
func askModel(r *Request, cfg Policy, group string, facts []guard.Fact) (outcome, answer string, in, out, elapsed int) {
	var result struct {
		Answer       string `json:"answer"`
		InputTokens  int    `json:"input_tokens"`
		OutputTokens int    `json:"output_tokens"`
		ElapsedMs    int    `json:"elapsed_ms"`
	}
	started := time.Now()
	problem := func() (p Problem) {
		defer func() {
			if v := recover(); v != nil {
				p = ProblemFor(v)
			}
		}()
		// A model may take as long as the policy allows, past the nine seconds
		// that bound every other call a module makes to the platform.
		client := &http.Client{Transport: r.S.Client.Transport, Timeout: time.Duration(cfg.Timeout+3) * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		prompt := reading + string(JSON(guard.SafeRequest{Version: 1, Facts: facts}))
		r.C.Platform(client, "models/call", M{"group_id": group, "consumer": group, "model_id": cfg.Model, "version": cfg.Version, "prompt": prompt}, &result, r.Bearer())
		return
	}()
	if problem.Code == "" {
		return "ok", result.Answer, result.InputTokens, result.OutputTokens, result.ElapsedMs
	}
	// The platform names its own refusals platform.request.<code>.
	code := strings.TrimPrefix(problem.Code, "platform.request.")
	outcome = map[string]string{"forbidden": "denied", "not_found": "denied", "dependency": "unreachable"}[code]
	if outcome == "" {
		outcome = code
	}
	if stopped[outcome] == "" {
		outcome = "unreachable"
	}
	return outcome, "", result.InputTokens, result.OutputTokens, int(time.Since(started).Milliseconds())
}

// interpret asks for one reading of a finished investigation. The facts are
// rebuilt here from the stored evidence and checked once more, each ask is
// recorded, and only a registered reading that cites this investigation's own
// evidence is kept.
func interpret(r *Request) any {
	row := fetchRun(r, r.Resource)
	g := Str(row, "group_id")
	cfg, rev := policy(r, g)
	Check(cfg.Model != "" && cfg.Version > 0 && cfg.MaxModels > 0, "当前策略未启用本机模型解读")
	Permit(cfg.Trust == "M3")
	row["evidence"] = evidenceOf(r, r.Resource)
	facts, known := safeFacts(row["evidence"].([]M))
	Check(len(facts) > 0, "没有可交给模型的异常指标或告警")
	Check(guard.Final(JSON(guard.SafeRequest{Version: 1, Facts: facts})), "事实清单未通过外发检查，没有发送")
	// One ask at a time per investigation, so the budget cannot be raced past.
	r.Exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "interpret-"+r.Resource)
	state := assist(r, row)
	Check(state["remaining"].(int) > 0, "本次调查的模型调用额度已用完")
	_, latest := policy(r, g)
	Check(latest == rev, "策略已更新，请刷新后重试")
	started := time.Now()
	outcome, answer, in, out, elapsed := askModel(r, cfg, g, facts)
	if elapsed == 0 {
		elapsed = int(time.Since(started).Milliseconds())
	}
	result := M{"attempt": len(state["attempts"].([]M)) + 1, "outcome": outcome}
	if outcome == "ok" {
		if code, cited, ok := guard.Interpret([]byte(answer), known); ok {
			result["code"], result["evidence"], result["reading"] = code, cited, readings[code]
		} else {
			outcome = "format"
		}
	}
	// The unit of a model's price is not defined anywhere, so no cost is claimed.
	call := NewID()
	r.Exec(`INSERT INTO model_attempts(call_id,analysis_id,attempt,model_id,model_version,price_version,in_tokens,out_tokens,cost,started_at,duration_ms,outcome)
 VALUES($1,$2,$3,$4,$5,$5,$6,$7,NULL,$8,$9,$10)`, call, r.Resource, result["attempt"], cfg.Model, cfg.Version, in, out, started, elapsed, outcome)
	result["outcome"] = outcome
	if outcome == "ok" {
		r.Exec("INSERT INTO model_interpretations(call_id,analysis_id,code,evidence) VALUES($1,$2,$3,$4)", call, r.Resource, result["code"], result["evidence"])
	} else {
		result["reason"] = stopped[outcome]
	}
	r.Status = 201
	return result
}

func evidenceOf(r *Request, id string) []M {
	seq := []M{}
	for _, entry := range r.Rows("SELECT body FROM evidence_ref WHERE analysis_id=$1 ORDER BY position", id) {
		seq = append(seq, entry["body"].(M))
	}
	return seq
}
