package platform

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type Server struct {
	pool   *pgxpool.Pool
	mux    *http.ServeMux
	config *Config
	client *http.Client
	key    []byte
}

func New(ctx context.Context, pool *pgxpool.Pool, key []byte) *Server {
	s := &Server{pool: pool, mux: http.NewServeMux(), config: Watch(ctx, pool, "platform"), client: Client(), key: key}
	s.config.Probes(s.mux, nil)
	s.identityRoutes()
	s.inferenceRoutes()
	s.modelCallRoutes()
	s.adminRoutes()
	s.accessRoutes()
	s.messageRoutes()
	s.hookRoutes()
	s.exchangeRoutes()
	s.internalRoutes()
	s.credentialRoutes()
	s.systemRoutes()
	s.deliveryRoutes()
	s.sshRoutes()
	s.dispatchRoutes(ctx)
	s.occupancyRoutes()
	go s.sweep(ctx)
	go s.occupancySweep(ctx)
	return s
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

const (
	public          = 0
	loginRequired   = 1
	adminRequired   = 2
	serviceRequired = 3
	serviceUser     = 4
)

func (s *Server) route(pattern string, mode int, action string, h Handler) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		c := NewRequest(w, r, s.pool, "platform")
		c.Action = action
		c.Resource = c.Param("id")
		c.Kind = strings.Split(action, ".")[0]
		c.Respond(func(c *C) any {
			c.Peer, c.FP = Peer(r)
			if c.Peer == "" {
				Fail(401, "identity", "未验证的调用方")
			}
			if !s.config.Ready(c) {
				Fail(503, "settings", "配置版本尚未就绪")
			}
			if mode >= serviceRequired {
				serviceAuth(c)
			} else {
				Permit(c.Peer == "gateway")
				serviceAuth(c)
			}
			if mode == loginRequired || mode == adminRequired || mode == serviceUser {
				userAuth(c)
				if mode == adminRequired {
					Permit(c.Admin)
				}
			}
			if mode >= serviceRequired || r.Method == "GET" || mode == public {
				return h(c)
			}
			return c.TX(func() any {
				out := h(c)
				audit(c, "allowed")
				return out
			})
		}, func(c *C, p Problem) {
			if p.Status >= 500 {
				audit(c, "failed")
			} else {
				audit(c, "denied")
			}
		})
	})
}
func (s *Server) api(method, path string, mode int, action string, h Handler) {
	s.route(method+" /api/v1/"+path, mode, action, h)
}
func (s *Server) internal(path string, mode int, action string, h Handler) {
	s.route("POST /internal/platform/v1/"+path, mode, action, h)
}
func audit(c *C, result string) {
	actor := c.Subject
	if actor == "" {
		actor = c.Peer
	}
	if actor == "" {
		actor = "unknown"
	}
	resource := c.Resource
	if len(resource) > 96 || !safeName.MatchString(resource) {
		resource = ""
	}
	c.Exec(`INSERT INTO platform_business_audit(request_id,module,service_id,actor,action,resource_type,resource_id,result)
 VALUES($1,'platform',$2,$3,$4,$5,$6,$7)`, c.ID, c.Service, actor, c.Action, c.Kind, resource, result)
}

var safeName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,96}$`)
var permissionRE = regexp.MustCompile(`^[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*$`)

func serviceAuth(c *C) {
	err := c.Row(`SELECT s.id FROM services s JOIN service_identities i ON s.id=i.service_id
 WHERE s.enabled AND s.name=$1 AND i.cert_fingerprint=$2 AND i.revoked_at IS NULL
 AND now() BETWEEN i.not_before AND i.expires_at AND
 (s.purpose<>'api' OR EXISTS(SELECT 1 FROM available_modules WHERE id=s.name AND enabled))`, c.Peer, c.FP).Scan(&c.Service)
	if err != nil {
		unauthOnMissing(err)
	}
}
func userAuth(c *C) {
	err := c.Row(`SELECT u.id,u.admin,s.id FROM users u JOIN sessions s ON s.user_id=u.id
 WHERE s.access_hash=$1 AND s.revoked_at IS NULL AND s.access_until>now() AND u.enabled`, Hash(c.Bearer())).Scan(&c.Subject, &c.Admin, &c.Session)
	if err != nil {
		unauthOnMissing(err)
	}
	checkMaintenance(c)
	if !passwordChangeAllowed(c.Action) && c.Exists("SELECT 1 FROM users WHERE id=$1 AND must_change_password", c.Subject) {
		Fail(403, "password_change_required", "首次登录须先修改初始密码")
	}
}
func checkMaintenance(c *C) {
	if !c.Admin && c.Exists("SELECT 1 FROM (SELECT body FROM platform_settings ORDER BY version DESC LIMIT 1) s WHERE (body->>'maintenance')::boolean") {
		Fail(503, "maintenance", "平台处于维护模式")
	}
}
func (s *Server) sweep(ctx context.Context) {
	for ctx.Err() == nil {
		delay := time.Second
		Background(func() {
			delay = time.Duration(s.config.Current().Cleanup) * time.Second
			_, err := s.pool.Exec(ctx, `WITH retired AS (UPDATE resources SET state='retired' WHERE id IN
    (SELECT id FROM resources WHERE state='pending' AND created_at<now()-interval '15 minutes' LIMIT 100 FOR UPDATE SKIP LOCKED)
    RETURNING id,module,creator,resource_type)
   INSERT INTO platform_business_audit(request_id,module,actor,action,resource_type,resource_id,result)
    SELECT gen_random_uuid()::text,module,creator,'resource.expire',resource_type,id,'allowed' FROM retired`)
			if ctx.Err() == nil {
				Must(err)
			}
		})
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return
		}
	}
}
