package controlledssh

import (
	"bytes"
	"context"
	"regexp"
	"slices"

	"github.com/pkg/sftp"
)

var reportFile = regexp.MustCompile(`^report-[0-9]{1,16}\.json$`)

const folder = "/files/"

// Exchange supports numeric diagnostic reports in a dedicated, no-exec
// SFTP chroot. There is no caller-controlled directory or overwrite path.
func (l *Link) Exchange(ctx context.Context, op, name string, body []byte, valid func([]byte) bool) ([]string, []byte, string) {
	if op == "list" && name != "" || op != "list" && !reportFile.MatchString(name) ||
		op == "upload" && (len(body) > 256 || !valid(body)) || op != "upload" && len(body) != 0 {
		return nil, nil, "policy"
	}
	stop := context.AfterFunc(ctx, l.Close)
	defer stop()
	c, e := sftp.NewClient(l.c)
	if e != nil {
		return nil, nil, "connection"
	}
	defer c.Close()
	dir, e := c.Getwd()
	if e != nil || dir != "/files" {
		return nil, nil, "policy"
	}
	path := folder + name
	switch op {
	case "list":
		entries, e := c.ReadDir("/files")
		if e != nil {
			return nil, nil, "file"
		}
		names := []string{}
		for _, f := range entries {
			if reportFile.MatchString(f.Name()) && f.Mode().IsRegular() && f.Size() > 0 && f.Size() <= 256 {
				names = append(names, f.Name())
			}
			if len(names) > 512 {
				return nil, nil, "policy"
			}
		}
		slices.Sort(names)
		return names, nil, ""
	case "upload":
		if ctx.Err() != nil {
			return nil, nil, "stopped"
		}
		if _, err := c.Lstat(path); err == nil {
			return nil, nil, "policy"
		}
		if !putNew(c, path, body) {
			return nil, nil, "unknown"
		}
		data, e := readObject(c, path, 256)
		if e != nil || !bytes.Equal(data, body) {
			return nil, nil, "unknown"
		}
		return nil, data, ""
	case "download":
		data, e := readObject(c, path, 256)
		if e != nil {
			return nil, nil, "file"
		}
		if !valid(data) {
			return nil, nil, "policy"
		}
		return nil, data, ""
	}
	return nil, nil, "policy"
}
