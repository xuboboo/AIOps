// Package web is the wire boundary for the platform's versioned JSON APIs.
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type M = map[string]any
type Problem struct {
	Status    int    `json:"-"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func (p Problem) Error() string         { return p.Code }
func Fail(status int, code, msg string) { panic(Problem{status, code, msg, ""}) }
func Require(ok bool, msg string) {
	if !ok {
		Fail(400, "invalid", msg)
	}
}
func Permit(ok bool) {
	if !ok {
		Fail(403, "forbidden", "当前身份没有此操作权限")
	}
}
func Visible(ok bool) {
	if !ok {
		Fail(404, "not_found", "记录不存在或不可见")
	}
}
func Check(ok bool, msg string) {
	if !ok {
		Fail(409, "conflict", msg)
	}
}
func Must(err error) {
	if err != nil {
		panic(err)
	}
}
func NewID() string      { return uuid.NewString() }
func IsID(s string) bool { return len(s) == 36 && uuid.Validate(s) == nil }
func Secret() string {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	Must(err)
	return base64.RawURLEncoding.EncodeToString(b)
}
func Digest(b []byte) string { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
func Hash(v string) string   { return Digest([]byte(v)) }
func JSON(v any) []byte      { b, err := json.Marshal(v); Must(err); return b }
func Paragraph(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	Require(s != "" && utf8.RuneCountInString(s) <= max && !strings.ContainsRune(s, 0), "请检查多行文本及长度")
	return s
}
func Text(s string, max int) string {
	s = strings.TrimSpace(s)
	Require(s != "" && utf8.RuneCountInString(s) <= max && !strings.ContainsAny(s, "\x00\r\n"), "请检查必填字段及长度")
	return s
}
func OneOf(s string, values ...string) bool {
	for _, v := range values {
		if s == v {
			return true
		}
	}
	return false
}

type DB interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// C lives for one request only. Database errors never escape the HTTP boundary.
type C struct {
	context.Context
	W                                                                       http.ResponseWriter
	R                                                                       *http.Request
	ID, Subject, Session, Peer, FP, Service, Action, Resource, Kind, Module string
	Admin                                                                   bool
	Status                                                                  int
	DB                                                                      DB
	Pool                                                                    *pgxpool.Pool
	Body                                                                    []byte
	Stream                                                                  bool
}
type Handler func(*C) any

func (c *C) Query(k string) string { return c.R.URL.Query().Get(k) }
func (c *C) Param(k string) string { return c.R.PathValue(k) }
func (c *C) Bearer() string {
	v := c.R.Header.Get("Authorization")
	if !strings.HasPrefix(v, "Bearer ") {
		return ""
	}
	return strings.TrimPrefix(v, "Bearer ")
}
func (c *C) Raw() []byte {
	if c.Body == nil {
		data, err := io.ReadAll(http.MaxBytesReader(c.W, c.R.Body, 8<<20))
		if err != nil {
			Fail(413, "too_large", "请求体过大或无法读取")
		}
		c.Body = data
	}
	return c.Body
}
func Decode(b []byte, out any) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	Require(utf8.Valid(b) && !bytes.Equal(bytes.TrimSpace(b), []byte("null")) && dec.Decode(out) == nil && dec.Decode(new(any)) == io.EOF, "请求字段或 JSON 格式不正确")
}
func (c *C) Bind(out any) { Decode(c.Raw(), out) }
func (c *C) Int(k string, def, min, max int) int {
	v := c.Query(k)
	if v == "" {
		return def
	}
	i, err := strconv.Atoi(v)
	Require(err == nil && i >= min && i <= max, "分页参数或数值越界")
	return i
}
func (c *C) Page() (int, int) { return c.Int("page", 1, 1, 1000000), c.Int("page_size", 20, 1, 100) }
func (c *C) List(items []M) M {
	p, n := c.Page()
	a := min(len(items), (p-1)*n)
	return M{"items": items[a:min(a+n, len(items))], "page": p, "page_size": n, "total": len(items)}
}
func (c *C) Row(q string, args ...any) pgx.Row { return c.DB.QueryRow(c, q, args...) }
func (c *C) Rows(q string, args ...any) []M {
	rows, err := c.DB.Query(c, q, args...)
	Must(err)
	defer rows.Close()
	result := []M{}
	for rows.Next() {
		v, err := pgx.RowToMap(rows)
		Must(err)
		result = append(result, v)
	}
	Must(rows.Err())
	return result
}
func (c *C) One(q string, args ...any) M { r := c.Rows(q, args...); Visible(len(r) > 0); return r[0] }
func (c *C) Exec(q string, args ...any) int64 {
	tag, err := c.DB.Exec(c, q, args...)
	Must(err)
	return tag.RowsAffected()
}
func (c *C) Exists(q string, args ...any) bool {
	var ok bool
	Must(c.Row("SELECT EXISTS("+q+")", args...).Scan(&ok))
	return ok
}
func (c *C) TX(f func() any) any {
	tx, err := c.Pool.Begin(c)
	Must(err)
	prev := c.DB
	c.DB = tx
	defer func() { c.DB = prev; _ = tx.Rollback(context.Background()) }()
	result := f()
	Must(tx.Commit(c))
	return result
}

var validID = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,96}$`)

func RequestID(r *http.Request) string {
	v := r.Header.Get("X-Request-ID")
	if validID.MatchString(v) {
		return v
	}
	return NewID()
}
func ProblemFor(v any) Problem {
	if p, ok := v.(Problem); ok {
		return p
	}
	if err, ok := v.(error); ok {
		if errors.Is(err, pgx.ErrNoRows) {
			return Problem{404, "not_found", "记录不存在或不可见", ""}
		}
		var pe *pgconn.PgError
		if errors.As(err, &pe) {
			switch pe.Code {
			case "23505", "23503", "40001", "40P01":
				return Problem{409, "conflict", "记录已存在、被引用或版本冲突", ""}
			case "23514", "23502", "22P02", "22001", "22007", "22008", "22003":
				return Problem{400, "invalid", "字段格式或取值不符合要求", ""}
			}
			log.Printf("database operation failed sqlstate=%s", pe.Code)
		} else {
			log.Printf("operation failed type=%T", err)
		}
	} else {
		log.Printf("unexpected failure type=%T", v)
	}
	return Problem{503, "unavailable", "服务暂不可用，请凭请求编号排查", ""}
}
func Write(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if code != 204 && v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}
func (c *C) Respond(h Handler, onError func(*C, Problem)) {
	defer func() {
		if v := recover(); v != nil {
			p := ProblemFor(v)
			p.RequestID = c.ID
			if !strings.Contains(p.Code, ".") {
				p.Code = c.Module + ".request." + p.Code
			}
			if p.Status >= 500 {
				log.Printf("request_id=%s code=%s", c.ID, p.Code)
				if p.Status == 503 && p.Code == c.Module+".request.unavailable" {
					log.Printf("location: %s", safeStack())
				}
			}
			if onError != nil {
				func() {
					defer func() {
						if recover() != nil {
							log.Printf("audit failed request_id=%s", c.ID)
						}
					}()
					onError(c, p)
				}()
			}
			if !c.Stream {
				Write(c.W, p.Status, p)
			}
		}
	}()
	c.W.Header().Set("X-Request-ID", c.ID)
	out := h(c)
	if !c.Stream {
		if out == nil && c.Status == 200 {
			c.Status = 204
		}
		Write(c.W, c.Status, out)
	}
}

// Only source paths/line numbers, never function arguments.
func safeStack() string {
	var lines []string
	for _, s := range strings.Split(string(debug.Stack()), "\n") {
		if strings.HasPrefix(s, "\t") && strings.Contains(s, "/backend/") {
			lines = append(lines, strings.TrimSpace(s))
		}
	}
	return strings.Join(lines, " ")
}
func Background(f func()) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("background: %s %s", ProblemFor(v).Code, safeStack())
		}
	}()
	f()
}

func (c *C) Do(client *http.Client, method, endpoint string, body, out any, bearer string) int {
	var src io.Reader
	if body != nil {
		src = bytes.NewReader(JSON(body))
	}
	req, err := http.NewRequestWithContext(c, method, endpoint, src)
	Must(err)
	req.Header.Set("X-Request-ID", c.ID)
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := client.Do(req)
	if err != nil {
		Fail(503, "dependency", "依赖服务无法连接")
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var p Problem
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&p) == nil && p.Code != "" {
			p.Status = resp.StatusCode
			panic(p)
		}
		Fail(503, "dependency", "依赖服务未就绪")
	}
	if out != nil && resp.StatusCode != 204 {
		Must(json.NewDecoder(io.LimitReader(resp.Body, 12<<20)).Decode(out))
	}
	return resp.StatusCode
}
func (c *C) Platform(client *http.Client, route string, body, out any, bearer string) int {
	return c.Do(client, "POST", "https://platform:8443/internal/platform/v1/"+route, body, out, bearer)
}
func (c *C) Remote(client *http.Client, module, path string, out any) {
	Require(validID.MatchString(module) && strings.HasPrefix(path, "/") && !strings.Contains(path, ".."), "服务路径非法")
	c.Do(client, "GET", fmt.Sprintf("https://%s:8080/api/%s/v1%s", module, module, path), nil, out, c.Bearer())
}
func (c *C) Fork(ctx context.Context) *C { cp := *c; cp.Context = ctx; cp.DB = c.Pool; return &cp }
func NewRequest(w http.ResponseWriter, r *http.Request, p *pgxpool.Pool, mod string) *C {
	return &C{Context: r.Context(), W: w, R: r, DB: p, Pool: p, ID: RequestID(r), Status: 200, Module: mod}
}
func Esc(v string) string { return url.QueryEscape(v) }
func Now() time.Time      { return time.Now().UTC() }
