package controlledssh

import (
	"bytes"
	"context"
	"errors"
	"github.com/pkg/sftp"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"io"
	"os"
	"regexp"
)

const root = "/artifacts/"

var digestPattern = regexp.MustCompile("^[a-f0-9]{64}$")

func readObject(c *sftp.Client, path string, max int) ([]byte, error) {
	info, e := c.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || info.Size() > int64(max) {
		return nil, errors.New("invalid object")
	}
	f, e := c.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, int64(max)+1))
}
func putNew(c *sftp.Client, path string, body []byte) bool {
	f, e := c.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if e != nil {
		return false
	}
	n, e := f.Write(body)
	return f.Close() == nil && e == nil && len(body) == n
}
func matches(c *sftp.Client, path, expected string) bool {
	b, e := readObject(c, path, 64)
	if expected == "" {
		return os.IsNotExist(e)
	}
	return e == nil && string(b) == expected
}

// Publish addresses just two names in the publisher's dedicated chroot.
// Blobs are immutable, the only replaceable object is a per-environment
// pointer. The release service serializes updates for the same destination.
func (l *Link) Publish(ctx context.Context, app, env, prior, digest string, body []byte, authorize func() bool) (reason string) {
	if !IsID(app) || !IsID(env) || !digestPattern.MatchString(digest) || prior != "" && !digestPattern.MatchString(prior) ||
		len(body) == 0 || len(body) > 6<<20 || Digest(body) != digest {
		return "policy"
	}
	stop := context.AfterFunc(ctx, l.Close)
	defer stop()
	c, e := sftp.NewClient(l.c)
	if e != nil {
		return "connection"
	}
	defer c.Close()
	dir, e := c.Getwd()
	if e != nil || dir != "/artifacts" {
		return "destination"
	}
	pointer := root + app + "-" + env
	if !matches(c, pointer, prior) {
		return "drift"
	}
	blob := root + digest
	if !authorize() {
		return "authorization"
	}
	if _, e = c.Lstat(blob); os.IsNotExist(e) {
		// A concurrent deployment may create the identical content first.
		_ = putNew(c, blob, body)
	}
	read, e := readObject(c, blob, len(body))
	if e != nil || !bytes.Equal(body, read) {
		return "digest"
	}
	temp := root + "next-" + NewID()
	if !putNew(c, temp, []byte(digest)) || !matches(c, temp, digest) {
		return "upload"
	}
	if !matches(c, pointer, prior) {
		return "drift"
	}
	if ctx.Err() != nil || !authorize() {
		return "authorization"
	}
	if c.PosixRename(temp, pointer) != nil || !matches(c, pointer, digest) {
		return "unknown"
	}
	return ""
}
