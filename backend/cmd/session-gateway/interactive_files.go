package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/pkg/sftp"
	. "github.com/xuboboo/AIOps/backend/internal/bastion/protocol"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
	"hash"
	"io"
	"log"
	"os"
	"path"
	"sort"
	"strings"
	"time"
)

type uploadTransfer struct {
	verdict string
	name    string
	path    string
	size    int64
	offset  int64
	hash    hash.Hash
	file    *sftp.File
}

func insidePath(root, p string) bool {
	if root == "/" {
		return strings.HasPrefix(p, "/")
	}
	return p == root || strings.HasPrefix(p, root+"/")
}

func (s *shellSession) sftpClient() (*sftp.Client, string) {
	if s.client != nil {
		return s.client, ""
	}
	client, err := s.link.SFTP()
	if err != nil {
		return nil, "connection"
	}
	s.client = client
	return client, ""
}

// resolve turns a session-relative path into a canonical remote path. The
// policy root is enforced lexically and again after following symlinks.
func (s *shellSession) resolve(name string, mustExist bool) (string, string, string) {
	lexical, ok := SafePath(s.root, name)
	if !ok {
		return "", "", "policy"
	}
	client, code := s.sftpClient()
	if code != "" {
		return "", "", code
	}
	root, err := client.RealPath(path.Clean(s.root))
	if err != nil || !strings.HasPrefix(root, "/") {
		return "", "", "file"
	}
	actual := lexical
	if mustExist {
		actual, err = client.RealPath(lexical)
		if err != nil {
			return "", "", "file"
		}
	} else if _, err := client.Lstat(lexical); err == nil {
		actual, err = client.RealPath(lexical)
		if err != nil {
			return "", "", "file"
		}
	} else {
		parent, err := client.RealPath(path.Dir(lexical))
		if err != nil {
			return "", "", "file"
		}
		if !insidePath(root, parent) {
			return "", "", "policy"
		}
		actual = path.Join(parent, path.Base(lexical))
	}
	if !insidePath(root, actual) {
		return "", "", "policy"
	}
	return actual, RelativePath(root, actual), ""
}

func (s *shellSession) beginFile(kind, name string) (Verdict, bool) {
	var v Verdict
	ctx, stop := context.WithTimeout(s.ctx, 5*time.Second)
	defer stop()
	if !s.c.tryCall(ctx, "before", Operation{Lease: s.c.work.Lease, Kind: kind, Name: name}, &v) {
		s.cancel(failure("revoked"))
		return v, false
	}
	return v, v.Allow
}

func (s *shellSession) finishFile(verdict, code string, bytes int64, digest string) (string, bool) {
	var out struct {
		Allow          bool
		Status, Output string
	}
	ctx, stop := context.WithTimeout(s.ctx, 5*time.Second)
	defer stop()
	report := Result{Lease: s.c.work.Lease, ID: verdict, Code: code, Bytes: int(bytes), Digest: digest}
	if !s.c.tryCall(ctx, "after", report, &out) || !out.Allow {
		s.cancel(failure("revoked"))
		return "", false
	}
	return out.Status, true
}

func (s *shellSession) fileError(id, op, message string) bool {
	return s.c.send(s.ctx, M{"type": "file.error", "id": id, "op": op, "status": "failed", "message": message})
}

func (s *shellSession) validName(name string) bool {
	return len(name) > 0 && len(name) <= 1024 && strings.IndexAny(name, "\x00\r\n") < 0
}

func (s *shellSession) list(f Frame) bool {
	name := f.Name
	if name == "" {
		name = "."
	}
	if !s.validName(name) {
		return s.fileError("", "list", "路径无效")
	}
	client, code := s.sftpClient()
	if code != "" {
		return s.fileError("", "list", "无法连接到文件服务")
	}
	verdict, allowed := s.beginFile("list", name)
	if !allowed {
		return s.fileError("", "list", "未授权读取目录")
	}
	abs, rel, code := s.resolve(name, true)
	if code != "" {
		if _, ok := s.finishFile(verdict.ID, code, 0, ""); !ok {
			return false
		}
		return s.fileError("", "list", "目录不存在或不可访问")
	}
	entries, err := client.ReadDir(abs)
	if err != nil {
		if _, ok := s.finishFile(verdict.ID, "file", 0, ""); !ok {
			return false
		}
		return s.fileError("", "list", "读取目录失败")
	}
	root, err := client.RealPath(path.Clean(s.root))
	if err != nil {
		_, _ = s.finishFile(verdict.ID, "file", 0, "")
		return s.fileError("", "list", "读取目录失败")
	}
	items := make([]M, 0, len(entries))
	for _, entry := range entries {
		child := path.Join(abs, entry.Name())
		if entry.Mode()&os.ModeSymlink != 0 {
			real, err := client.RealPath(child)
			if err != nil || !insidePath(root, real) {
				continue
			}
		}
		display := entry.Name()
		if rel != "." {
			display = path.Join(rel, entry.Name())
		}
		items = append(items, M{"name": entry.Name(), "path": display, "dir": entry.IsDir(), "size": entry.Size()})
	}
	sort.Slice(items, func(i, j int) bool {
		di, _ := items[i]["dir"].(bool)
		dj, _ := items[j]["dir"].(bool)
		if di != dj {
			return di
		}
		ni, _ := items[i]["name"].(string)
		nj, _ := items[j]["name"].(string)
		return strings.ToLower(ni) < strings.ToLower(nj)
	})
	if _, ok := s.finishFile(verdict.ID, "", 0, ""); !ok {
		return false
	}
	return s.c.send(s.ctx, M{"type": "file.list", "path": rel, "items": items})
}

func (s *shellSession) upload(f Frame) bool {
	switch f.Op {
	case "upload.start":
		if !IsID(f.TransferID) || !s.validName(f.Name) || f.Size < 0 || f.Size > MaxSSHFileBytes {
			return s.fileError(f.TransferID, "upload", "文件参数无效或超过单文件大小上限")
		}
		if _, exists := s.uploads[f.TransferID]; exists {
			return s.fileError(f.TransferID, "upload", "传输编号已在使用")
		}
		client, code := s.sftpClient()
		if code != "" {
			return s.fileError(f.TransferID, "upload", "无法连接到文件服务")
		}
		verdict, allowed := s.beginFile("upload", f.Name)
		if !allowed {
			return s.fileError(f.TransferID, "upload", "未授权上传文件")
		}
		abs, rel, code := s.resolve(f.Name, false)
		if code != "" {
			log.Printf("upload resolve failed code=%s name=%q", code, f.Name)
			if _, ok := s.finishFile(verdict.ID, code, 0, ""); !ok {
				return false
			}
			return s.fileError(f.TransferID, "upload", "目标路径不可写")
		}
		if info, err := client.Stat(abs); err == nil && info.IsDir() {
			if _, ok := s.finishFile(verdict.ID, "file", 0, ""); !ok {
				return false
			}
			return s.fileError(f.TransferID, "upload", "目标是一个目录")
		}
		file, err := client.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
		if err != nil {
			log.Printf("upload open failed path=%q err=%v", abs, err)
			if _, ok := s.finishFile(verdict.ID, "file", 0, ""); !ok {
				return false
			}
			return s.fileError(f.TransferID, "upload", "无法打开目标文件")
		}
		s.uploads[f.TransferID] = &uploadTransfer{verdict: verdict.ID, name: rel, path: abs, size: f.Size, hash: sha256.New(), file: file}
		return s.c.send(s.ctx, M{"type": "file.started", "id": f.TransferID, "op": "upload", "name": rel, "size": f.Size})
	case "upload.chunk":
		up, ok := s.uploads[f.TransferID]
		if !ok {
			return s.fileError(f.TransferID, "upload", "上传传输不存在或已结束")
		}
		if f.Offset != up.offset || len(f.Data) > 256<<10 || up.offset+int64(len(f.Data)) > up.size {
			return s.failUpload(up, "file", "上传分片偏移、长度或文件大小不一致")
		}
		n, err := up.file.Write(f.Data)
		if err != nil || n != len(f.Data) {
			log.Printf("upload write failed path=%q bytes=%d got=%d err=%v", up.path, len(f.Data), n, err)
			return s.failUpload(up, "file", "写入目标文件失败")
		}
		_, _ = up.hash.Write(f.Data)
		up.offset += int64(n)
		return true
	case "upload.end":
		up, ok := s.uploads[f.TransferID]
		if !ok {
			return s.fileError(f.TransferID, "upload", "上传传输不存在或已结束")
		}
		if up.offset != up.size {
			return s.failUpload(up, "file", "上传文件大小不完整")
		}
		digest := hex.EncodeToString(up.hash.Sum(nil))
		delete(s.uploads, f.TransferID)
		if err := up.file.Close(); err != nil {
			_, _ = s.finishFile(up.verdict, "file", up.offset, "")
			return s.fileError(f.TransferID, "upload", "关闭目标文件失败")
		}
		status, ok := s.finishFile(up.verdict, "", up.offset, digest)
		if !ok {
			return false
		}
		if status != "succeeded" {
			return s.fileError(f.TransferID, "upload", "上传未通过审计确认")
		}
		return s.c.send(s.ctx, M{"type": "file.done", "id": f.TransferID, "op": "upload", "status": status,
			"name": up.name, "bytes": up.offset, "sha256": digest})
	default:
		return true
	}
}

func (s *shellSession) failUpload(up *uploadTransfer, code, message string) bool {
	id := ""
	for k, v := range s.uploads {
		if v == up {
			id = k
			break
		}
	}
	delete(s.uploads, id)
	_ = up.file.Close()
	if _, ok := s.finishFile(up.verdict, code, up.offset, ""); !ok {
		return false
	}
	return s.fileError(id, "upload", message)
}

func (s *shellSession) download(f Frame) bool {
	if !IsID(f.TransferID) || !s.validName(f.Name) {
		return s.fileError(f.TransferID, "download", "下载参数无效")
	}
	client, code := s.sftpClient()
	if code != "" {
		return s.fileError(f.TransferID, "download", "无法连接到文件服务")
	}
	verdict, allowed := s.beginFile("download", f.Name)
	if !allowed {
		return s.fileError(f.TransferID, "download", "未授权下载文件")
	}
	abs, rel, code := s.resolve(f.Name, true)
	if code != "" {
		if _, ok := s.finishFile(verdict.ID, code, 0, ""); !ok {
			return false
		}
		return s.fileError(f.TransferID, "download", "文件不存在或不可访问")
	}
	info, err := client.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		if _, ok := s.finishFile(verdict.ID, "file", 0, ""); !ok {
			return false
		}
		return s.fileError(f.TransferID, "download", "目标不是普通文件")
	}
	if info.Size() > MaxSSHFileBytes {
		if _, ok := s.finishFile(verdict.ID, "file", 0, ""); !ok {
			return false
		}
		return s.fileError(f.TransferID, "download", "文件超过单文件大小上限")
	}
	file, err := client.Open(abs)
	if err != nil {
		if _, ok := s.finishFile(verdict.ID, "file", 0, ""); !ok {
			return false
		}
		return s.fileError(f.TransferID, "download", "无法读取目标文件")
	}
	defer file.Close()
	if !s.c.send(s.ctx, M{"type": "file.started", "id": f.TransferID, "op": "download", "name": rel, "size": info.Size()}) {
		_, _ = s.finishFile(verdict.ID, "file", 0, "")
		return false
	}
	h := sha256.New()
	buf := make([]byte, 256<<10)
	var offset int64
	for {
		n, readErr := file.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			_, _ = h.Write(chunk)
			offset += int64(n)
			if !s.c.send(s.ctx, M{"type": "file.chunk", "id": f.TransferID, "offset": offset - int64(n), "data": chunk}) {
				_, _ = s.finishFile(verdict.ID, "file", offset, "")
				return false
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			if _, ok := s.finishFile(verdict.ID, "file", offset, ""); !ok {
				return false
			}
			return s.fileError(f.TransferID, "download", "读取目标文件失败")
		}
	}
	digest := hex.EncodeToString(h.Sum(nil))
	status, ok := s.finishFile(verdict.ID, "", offset, digest)
	if !ok {
		return false
	}
	if status != "succeeded" {
		return s.fileError(f.TransferID, "download", "下载未通过审计确认")
	}
	return s.c.send(s.ctx, M{"type": "file.done", "id": f.TransferID, "op": "download", "status": status,
		"name": rel, "bytes": offset, "sha256": digest})
}
