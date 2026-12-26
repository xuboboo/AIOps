package platform

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"time"

	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

// localModel is whether a model target is the deployment's own inference
// server. It is the only kind of target a business investigation may send
// facts to, and the only one that is reached over plain HTTP.
func localModel(host string, port int) bool {
	return localInference("http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/v1")
}

// probeLocalModel checks the deployment's own inference server. It listens
// without TLS on an isolated network, and modelClient admits no other address.
func probeLocalModel(ctx context.Context, t target, key string) (bool, int64) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+net.JoinHostPort(t.Host, strconv.Itoa(t.Port))+t.Health, nil)
	if err != nil {
		return false, 0
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := modelClient(5).Do(req)
	if err != nil {
		return false, 0
	}
	defer res.Body.Close()
	return res.StatusCode >= 200 && res.StatusCode < 300, 0
}

func (s *Server) modelCallRoutes() {
	// A business investigation reaches a model only through here: the caller's
	// own right to use the connection is checked, the target must be the
	// deployment's own inference server, and every call is audited.
	s.internal("models/call", serviceUser, "model.call", func(c *C) any {
		var v struct {
			Group    string `json:"group_id"`
			Consumer string
			Prompt   string
			Model    string `json:"model_id"`
			Version  int
		}
		c.Bind(&v)
		Permit(c.Peer == "aiops" && IsID(v.Group) && safeName.MatchString(v.Consumer) && safeName.MatchString(v.Model) && v.Version > 0)
		c.Resource = v.Model
		Require(len(v.Prompt) > 0 && len(v.Prompt) <= 8192, "发送内容为空或过长")
		if privateText.MatchString(v.Prompt) {
			Fail(400, "filtered", "发送内容含敏感字段，未发送")
		}
		var p profile
		var connection, host string
		var port int
		Must(c.Row(`SELECT co.id,m.name,m.max_output,t.host,t.port FROM model_versions m
   JOIN connections co ON co.id=m.connection_id JOIN connection_target t ON t.id=co.target_id
   JOIN credentials k ON k.id=t.credential_id JOIN connection_refs x ON x.connection_id=co.id
   JOIN effective_access a ON a.resource_id=co.id AND a.resource_type='connection'
   WHERE m.model_id=$1 AND m.version=$2 AND m.enabled AND co.category='model' AND co.enabled AND t.enabled AND t.provider='model'
     AND k.group_id=$3 AND k.revoked_at IS NULL AND k.expires_at>now() AND x.consumer=$4
     AND a.group_id=$3 AND a.user_id=$5 AND a.permission=$6`,
			v.Model, v.Version, v.Group, c.Peer+"/"+v.Consumer, c.Subject, c.Peer+".connection.use").
			Scan(&connection, &p.Name, &p.Tokens, &host, &port))
		if !localModel(host, port) {
			Fail(403, "policy", "该模型不是本机推理服务，未发送任何内容")
		}
		t := lookup(c, connection)
		Permit(t.Group == v.Group && t.Healthy != nil && *t.Healthy)
		// A reading is a few dozen tokens long, however much the model may output.
		p.Endpoint, p.Model, p.Exact, p.Timeout, p.Tokens = "http://"+net.JoinHostPort(host, strconv.Itoa(port))+"/v1", v.Model, true, 25, min(p.Tokens, 128)
		key := s.open(t.Credential, t.Cipher)
		defer clear(key)
		p.Key = string(key)
		started := time.Now()
		out := complete(c, modelClient(p.Timeout), p, v.Prompt)
		if out.Reason != "" {
			Fail(502, out.Reason, "本机模型未返回可用结果")
		}
		audit(c, "allowed")
		return M{"answer": out.Answer, "input_tokens": out.In, "output_tokens": out.Out, "elapsed_ms": time.Since(started).Milliseconds()}
	})
}
