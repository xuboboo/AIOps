package controlledssh

import (
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// NewShell allocates a PTY on the already-attested SSH connection. It does
// not start a shell: callers set output writers and call Shell so that no
// remote output can race the session-ready frame.
func (l *Link) NewShell(cols, rows int) (*ssh.Session, error) {
	s, err := l.c.NewSession()
	if err != nil {
		return nil, err
	}
	modes := ssh.TerminalModes{
		ssh.ECHO: 1, ssh.ECHOCTL: 1, ssh.ECHOE: 1, ssh.ECHOK: 1, ssh.ECHOKE: 1,
		ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400,
	}
	if err := s.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// SFTP opens a channel on the same attested connection. It is only used by
// interactive sessions; the legacy files mode has its own fixed report
// exchange in files.go.
func (l *Link) SFTP() (*sftp.Client, error) {
	return sftp.NewClient(l.c)
}
