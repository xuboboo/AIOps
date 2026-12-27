package main

import (
	"context"
	"errors"
	"github.com/coder/websocket"
	"github.com/pkg/sftp"
	"github.com/xuboboo/AIOps/backend/internal/bastion/protocol"
	"github.com/xuboboo/AIOps/backend/pkg/controlledssh"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"golang.org/x/crypto/ssh"
	"io"
	"log"
	"sync/atomic"
	"time"
)

const maxInputFrame = 256 << 10

type shellSession struct {
	c       *channel
	link    *controlledssh.Link
	session *ssh.Session
	stdin   io.WriteCloser
	ctx     context.Context
	cancel  context.CancelCauseFunc
	line    lineTracker
	started time.Time
	seq     atomic.Int64
	out     chan []byte
	wait    chan error
	cols    int
	rows    int
	root    string
	client  *sftp.Client
	uploads map[string]*uploadTransfer
}

type chunkWriter struct {
	ch  chan []byte
	ctx context.Context
}

func (w chunkWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b := append([]byte(nil), p...)
	select {
	case w.ch <- b:
		return len(p), nil
	case <-w.ctx.Done():
		return 0, io.ErrClosedPipe
	}
}

func terminalSize(t protocol.Ticket) (int, int) {
	cols, rows := t.Cols, t.Rows
	if cols < 20 || cols > 500 {
		cols = 92
	}
	if rows < 5 || rows > 200 {
		rows = 20
	}
	return cols, rows
}

func (c *channel) tryCall(ctx context.Context, op string, body, out any) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	c.call(ctx, op, body, out)
	return true
}

func (c *channel) serveInteractive(ctx context.Context, cancel context.CancelCauseFunc, link *controlledssh.Link, ticket protocol.Ticket) {
	cols, rows := terminalSize(ticket)
	sess, err := link.NewShell(cols, rows)
	if err != nil {
		log.Printf("interactive PTY: %v", err)
		c.reason = "connection"
		return
	}
	s := &shellSession{c: c, link: link, session: sess, ctx: ctx, cancel: cancel,
		started: time.Now(), cols: cols, rows: rows, root: c.work.FileRoot,
		out: make(chan []byte, 256), wait: make(chan error, 1), uploads: map[string]*uploadTransfer{}}
	if s.root == "" {
		s.root = "/"
	}
	defer func() {
		for _, up := range s.uploads {
			_ = up.file.Close()
		}
		_ = sess.Close()
		if s.client != nil {
			_ = s.client.Close()
		}
		cancel(nil)
	}()
	stdin, err := sess.StdinPipe()
	if err != nil {
		log.Printf("interactive stdin: %v", err)
		c.reason = "connection"
		return
	}
	s.stdin = stdin
	s.session.Stdout = chunkWriter{ch: s.out, ctx: ctx}
	s.session.Stderr = chunkWriter{ch: s.out, ctx: ctx}
	if err := sess.Shell(); err != nil {
		log.Printf("interactive shell: %v", err)
		c.reason = "connection"
		return
	}
	if !c.send(ctx, M{"type": "ready", "mode": c.work.Mode, "operations": c.work.Operations, "file_root": s.root}) {
		return
	}
	go func() {
		err := sess.Wait()
		s.wait <- err
		close(s.out)
	}()
	go s.outputLoop()
	for ctx.Err() == nil {
		typ, data, err := c.ws.Read(ctx)
		if err != nil {
			break
		}
		if typ != websocket.MessageText || len(data) > maxInputFrame {
			if !s.notice("请求无效或过大\r\n") {
				return
			}
			continue
		}
		if !s.frame(data) {
			return
		}
	}
}

func decodeFrame(data []byte) (f protocol.Frame, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	Decode(data, &f)
	return f, true
}

func (s *shellSession) outputLoop() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case data, open := <-s.out:
			if !open {
				if s.ctx.Err() == nil {
					reason := "exit"
					if err := <-s.wait; err != nil {
						var exit *ssh.ExitError
						if !errors.As(err, &exit) {
							reason = "disconnected"
						}
					}
					s.cancel(failure(reason))
				}
				return
			}
			if !s.record("o", data) {
				return
			}
			if !s.c.send(s.ctx, M{"type": "output", "data": data}) {
				s.cancel(failure("disconnected"))
				return
			}
		}
	}
}

func (s *shellSession) record(direction string, data []byte) bool {
	if len(data) == 0 {
		return true
	}
	event := protocol.TerminalEvent{
		Seq: s.seq.Add(1), OffsetMS: time.Since(s.started).Milliseconds(),
		Direction: direction, Data: data,
	}
	body := protocol.EventBatch{Lease: s.c.work.Lease, Events: []protocol.TerminalEvent{event}}
	for attempt := 0; attempt < 2; attempt++ {
		if s.ctx.Err() != nil {
			return false
		}
		limit, stop := context.WithTimeout(s.ctx, 4*time.Second)
		ok := s.c.tryCall(limit, "events", body, nil)
		stop()
		if ok {
			return true
		}
	}
	s.cancel(failure("storage"))
	return false
}

func (s *shellSession) write(data []byte) bool {
	for len(data) > 0 {
		n, err := s.stdin.Write(data)
		if err != nil {
			s.cancel(failure("disconnected"))
			return false
		}
		data = data[n:]
	}
	return true
}

func (s *shellSession) notice(text string) bool {
	data := []byte(text)
	if !s.record("o", data) {
		return false
	}
	if !s.c.send(s.ctx, M{"type": "output", "data": data}) {
		s.cancel(failure("disconnected"))
		return false
	}
	return true
}

func (s *shellSession) frame(data []byte) bool {
	f, ok := decodeFrame(data)
	if !ok {
		log.Printf("interactive frame decode failed len=%d", len(data))
		return s.notice("无法识别的请求\r\n")
	}
	switch f.Op {
	case "input":
		if len(f.Data) == 0 {
			return true
		}
		if len(f.Data) > maxInputFrame {
			return s.notice("输入内容过大\r\n")
		}
		return s.input(f.Data)
	case "resize":
		if f.Cols < 20 || f.Cols > 500 || f.Rows < 5 || f.Rows > 200 {
			return true
		}
		s.cols, s.rows = f.Cols, f.Rows
		if err := s.session.WindowChange(f.Rows, f.Cols); err != nil {
			s.cancel(failure("disconnected"))
			return false
		}
		limit, stop := context.WithTimeout(s.ctx, 3*time.Second)
		s.c.tryCall(limit, "size", protocol.SizeInput{Lease: s.c.work.Lease, Cols: f.Cols, Rows: f.Rows}, nil)
		stop()
		return true
	case "exit":
		s.cancel(failure("exit"))
		return false
	case "list":
		return s.list(f)
	case "upload.start", "upload.chunk", "upload.end":
		return s.upload(f)
	case "download":
		return s.download(f)
	default:
		return s.notice("不支持的操作\r\n")
	}
}

func (s *shellSession) input(data []byte) bool {
	if !s.record("i", data) {
		return false
	}
	start := 0
	for i := 0; i < len(data); i++ {
		if data[i] != '\r' && data[i] != '\n' {
			continue
		}
		if i > start {
			part := data[start:i]
			s.line.Feed(part)
			if !s.write(part) {
				return false
			}
		}
		enter := data[i]
		if !s.submit(enter) {
			return false
		}
		if enter == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			i++
		}
		start = i + 1
	}
	if start < len(data) {
		part := data[start:]
		s.line.Feed(part)
		if !s.write(part) {
			return false
		}
	}
	return true
}

func (s *shellSession) submit(enter byte) bool {
	command, tooLong := s.line.Value(), s.line.TooLong()
	s.line.Reset()
	if tooLong {
		if !s.notice("命令过长，已阻断本次输入\r\n") {
			return false
		}
		return s.write([]byte{0x03})
	}
	if command == "" {
		return s.write([]byte{enter})
	}
	var v protocol.CommandVerdict
	limit, stop := context.WithTimeout(s.ctx, 5*time.Second)
	ok := s.c.tryCall(limit, "command", protocol.CommandInput{Lease: s.c.work.Lease, Command: command}, &v)
	stop()
	if !ok {
		s.cancel(failure("revoked"))
		return false
	}
	if !v.Allow {
		reason := v.Reason
		if reason == "" {
			reason = "违反访问策略"
		}
		if !s.notice("已阻断：" + reason + "\r\n") {
			return false
		}
		return s.write([]byte{0x03})
	}
	return s.write([]byte{enter})
}
