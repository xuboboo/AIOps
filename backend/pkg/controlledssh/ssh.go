// Package controlledssh deliberately exposes a finite command vocabulary.
// It cannot start an interactive shell, allocate a PTY, forward a port, set an
// environment variable, or pass user-provided arguments to a server.
package controlledssh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	p "github.com/xuboboo/AIOps/backend/pkg/platformv1"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Link struct{ c *ssh.Client }

func (l *Link) Close() { _ = l.c.Close() }

func Open(c *C, client *http.Client, req p.SSHCertRequest) (link *Link, reason string) {
	reason = "authorization"
	defer func() {
		if v := recover(); v != nil {
			_ = ProblemFor(v)
			link = nil
		}
	}()
	host := req.Endpoint
	ip, e := netip.ParseAddr(host.Address)
	if e != nil || !ip.IsPrivate() || host.Port <= 0 || host.Port > 65535 || host.User == "" {
		return nil, "destination"
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	Must(err)
	defer clear(key)
	signer, err := ssh.NewSignerFromKey(key)
	Must(err)
	req.Public = signer.PublicKey().Marshal()
	var issued struct{ Certificate []byte }
	c.Platform(client, "ssh/certificate", req, &issued, "")
	pub, err := ssh.ParsePublicKey(issued.Certificate)
	Must(err)
	cert, ok := pub.(*ssh.Certificate)
	if !ok || cert.CertType != ssh.UserCert || cert.KeyId != req.Job || len(cert.ValidPrincipals) != 1 || cert.ValidPrincipals[0] != host.Principal {
		return nil, "certificate"
	}
	user, err := ssh.NewCertSigner(cert, signer)
	Must(err)
	reason = "connection"
	dial := net.Dialer{Timeout: 4 * time.Second}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(host.Port))
	raw, err := dial.DialContext(c, "tcp", addr)
	if err != nil {
		return nil, reason
	}
	defer func() {
		if link == nil {
			_ = raw.Close()
		}
	}()
	stop := context.AfterFunc(c, func() { _ = raw.Close() })
	defer stop()
	Must(raw.SetDeadline(Now().Add(5 * time.Second)))
	cfg := &ssh.ClientConfig{
		User: host.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(user)},
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			if subtle.ConstantTimeCompare([]byte(ssh.FingerprintSHA256(k)), []byte(host.HostKey)) != 1 {
				reason = "host_identity"
				return errors.New("ssh host identity mismatch")
			}
			reason = "account"
			return nil
		},
	}
	conn, chans, requests, err := ssh.NewClientConn(raw, addr, cfg)
	if err != nil {
		return nil, reason
	}
	Must(raw.SetDeadline(time.Time{}))
	return &Link{ssh.NewClient(conn, chans, requests)}, ""
}

type Reading struct {
	Check string `json:"check"`
	Value int64  `json:"value"`
	Unit  string `json:"unit"`
}

func IsCheck(name string) bool { return name == "health" || name == "uptime" || name == "space" }

// Action is the finite remediation vocabulary. It deliberately has no free
// command field: an approved template may only select one of these kinds and
// validated parameters. Adding a kind is a security review event.
type Action struct {
	Kind    string `json:"kind"`
	Service string `json:"service,omitempty"`
}

var actionServiceRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,63}$`)

func (a Action) Valid() bool {
	switch a.Kind {
	case "restart-service":
		return actionServiceRE.MatchString(a.Service)
	default:
		return false
	}
}

// Command returns the only SSH command the helper may receive for this action.
// The helper installed on a target is expected to enforce the same finite
// allowlist/parameter checks; this function never builds a shell string.
func (a Action) Command() (string, bool) {
	if !a.Valid() {
		return "", false
	}
	return "remediate-" + a.Kind + ":" + a.Service, true
}

// Remediate executes one validated action helper and expects the same strict
// scalar acknowledgement as a check (1/ok). Any other result is not proof of
// success; callers keep the uncertain state instead of guessing.
func (l *Link) Remediate(ctx context.Context, a Action) (Reading, string) {
	command, ok := a.Command()
	if !ok {
		return Reading{}, "policy"
	}
	if ctx.Err() != nil {
		return Reading{}, "stopped"
	}
	stop := context.AfterFunc(ctx, l.Close)
	defer stop()
	s, err := l.c.NewSession()
	if err != nil {
		return Reading{}, "connection"
	}
	defer s.Close()
	var out bounded
	s.Stdout = &out
	s.Stderr = io.Discard
	if ctx.Err() != nil {
		return Reading{}, "stopped"
	}
	if err := s.Start(command); err != nil {
		return Reading{}, "unknown"
	}
	if err := s.Wait(); err != nil {
		var exit *ssh.ExitError
		if errors.As(err, &exit) {
			return Reading{}, "check_failed"
		}
		return Reading{}, "unknown"
	}
	if strings.TrimSuffix(out.buf.String(), "\n") != "1" {
		return Reading{}, "invalid_result"
	}
	return Reading{Check: a.Kind, Value: 1, Unit: "ok"}, ""
}

type bounded struct{ buf bytes.Buffer }

func (w *bounded) Write(p []byte) (int, error) {
	if len(p)+w.buf.Len() > 64 {
		return 0, io.ErrShortBuffer
	}
	return w.buf.Write(p)
}
func parse(name string, raw []byte) (Reading, bool) {
	value := strings.TrimSuffix(string(raw), "\n")
	if len(value) == 0 || len(value) > 16 {
		return Reading{}, false
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 0 || strconv.FormatInt(n, 10) != value {
		return Reading{}, false
	}
	unit := ""
	switch name {
	case "health":
		if n != 1 {
			return Reading{}, false
		}
		unit = "ok"
	case "uptime":
		if n > 3155760000 {
			return Reading{}, false
		}
		unit = "s"
	case "space":
		if n > 100 {
			return Reading{}, false
		}
		unit = "%"
	default:
		return Reading{}, false
	}
	return Reading{Check: name, Value: n, Unit: unit}, true
}

// Check returns a normalized scalar only. On transport failure after Start,
// the caller must record uncertainty rather than infer remote cancellation.
func (l *Link) Check(ctx context.Context, name string) (Reading, string) {
	if !IsCheck(name) {
		return Reading{}, "policy"
	}
	if ctx.Err() != nil {
		return Reading{}, "stopped"
	}
	stop := context.AfterFunc(ctx, l.Close)
	defer stop()
	s, err := l.c.NewSession()
	if err != nil {
		return Reading{}, "connection"
	}
	defer s.Close()
	var out bounded
	s.Stdout = &out
	s.Stderr = io.Discard
	if ctx.Err() != nil {
		return Reading{}, "stopped"
	}
	if err := s.Start("inspect-" + name); err != nil {
		return Reading{}, "unknown"
	}
	if err := s.Wait(); err != nil {
		var exit *ssh.ExitError
		if errors.As(err, &exit) {
			return Reading{}, "check_failed"
		}
		return Reading{}, "unknown"
	}
	v, ok := parse(name, out.buf.Bytes())
	if !ok {
		return Reading{}, "invalid_result"
	}
	return v, ""
}
