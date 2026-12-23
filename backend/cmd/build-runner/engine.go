package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	. "github.com/xuboboo/AIOps/backend/internal/delivery/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const socket = "/tmp/engine.sock"

var engine struct {
	sync.Mutex
	session net.Conn
	reader  *bufio.Reader
	active  atomic.Bool
}

func listen() {
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if engine.active.Load() && engine.TryLock() {
				probe := exchange("ping", nil, 3*time.Second)
				if probe.Code != "" {
					engine.active.Store(false)
				}
				engine.Unlock()
			}
		}
	}()
	_ = os.Remove(socket)
	ln, err := net.Listen("unix", socket)
	Must(err)
	Must(os.Chmod(socket, 0600))
	go func() {
		defer ln.Close()
		for {
			conn, e := ln.Accept()
			if e != nil {
				return
			}
			engine.Lock()
			if engine.session != nil {
				engine.session.Close()
			}
			engine.session = conn
			engine.reader = bufio.NewReaderSize(conn, 8<<20)
			engine.active.Store(true)
			engine.Unlock()
		}
	}()
}

// relay can be entered by the dedicated host administrator only through an
// authenticated local docker exec. There is no remote Docker endpoint.
func relay() {
	conn, err := net.Dial("unix", socket)
	Must(err)
	defer conn.Close()
	done := make(chan bool, 2)
	go func() { _, _ = io.Copy(conn, os.Stdin); done <- true }()
	go func() { _, _ = io.Copy(os.Stdout, conn); done <- true }()
	<-done
}
func bridge(ctx context.Context, op string, input []byte) EngineResult {
	engine.Lock()
	defer engine.Unlock()
	if ctx.Err() != nil {
		return EngineResult{Code: "stopped"}
	}
	return exchange(op, input, 170*time.Second)
}
func exchange(op string, input []byte, timeout time.Duration) EngineResult {
	conn := engine.session
	if conn == nil || !engine.active.Load() {
		return EngineResult{Code: "engine"}
	}
	_ = conn.SetDeadline(Now().Add(timeout))
	var res EngineResult
	if json.NewEncoder(conn).Encode(EngineRequest{Action: op, Input: input, Digest: Digest(input)}) == nil {
		line, e := engine.reader.ReadSlice('\n')
		if e == nil && json.Unmarshal(line, &res) == nil && res.Digest == Digest(res.Data) {
			return res
		}
	}
	engine.active.Store(false)
	_ = conn.Close()
	return EngineResult{Code: "unknown"}
}

const compiler = "/usr/local/go/bin/go"

func toolchain() bool {
	ctx, stop := context.WithTimeout(context.Background(), 4*time.Second)
	defer stop()
	data, e := exec.CommandContext(ctx, compiler, "version").Output()
	return e == nil && strings.TrimSpace(string(data)) == "go version "+Toolchain+" linux/amd64"
}
func native(source []byte) (res EngineResult) {
	if !toolchain() || !SafeSource(source) {
		return EngineResult{Code: "policy"}
	}
	dir, e := os.MkdirTemp("/tmp", "build-")
	if e != nil {
		return EngineResult{Code: "workspace"}
	}
	// The Go tool is trusted and runs no project code. On a user cancellation,
	// wait for the compiler and its children before releasing the isolated slot.
	defer func() {
		if res.Code != "unknown" && os.RemoveAll(dir) != nil {
			res = EngineResult{Code: "unknown"}
		}
	}()
	if os.WriteFile(filepath.Join(dir, "main.go"), source, 0600) != nil {
		return EngineResult{Code: "workspace"}
	}
	ctx, stop := context.WithTimeout(context.Background(), 150*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, compiler, "build", "-p=2", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", "app", "main.go")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/local/go/bin", "CGO_ENABLED=0", "GOMAXPROCS=2", "GOENV=off", "GOPROXY=off", "GOTOOLCHAIN=local", "GO111MODULE=off", "TMPDIR=" + dir, "GOCACHE=" + dir + "/cache", "HOME=" + dir}
	if e := cmd.Run(); e != nil {
		if ctx.Err() != nil {
			return EngineResult{Code: "unknown"}
		}
		return EngineResult{Code: "compile"}
	}
	data, e := os.ReadFile(filepath.Join(dir, "app"))
	if e != nil || !ELF(data) {
		return EngineResult{Code: "validation"}
	}
	return EngineResult{Data: data, Digest: Digest(data)}
}
func evaluate(binary []byte, expected string) bool {
	return ELF(binary) && (expected == "" || bytes.Contains(binary, []byte(expected)))
}
