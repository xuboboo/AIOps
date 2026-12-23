// Package infra wraps purpose-specific workload credentials. Secrets live only
// as long as a transport operation, never in module tables or client responses.
package infra

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	. "github.com/xuboboo/AIOps/backend/pkg/web"
)

type StorageConfig struct{ Endpoint, Bucket, Access, Secret string }
type Storage struct {
	client *minio.Client
	bucket string
}
type Object struct {
	Key    string `json:"key"`
	Digest string `json:"digest"`
	Bytes  int64  `json:"bytes"`
}

func NewStorage(v StorageConfig) Storage {
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: Roots(), MinVersion: tls.VersionTLS12}, DisableKeepAlives: true, TLSHandshakeTimeout: 4 * time.Second}
	client, err := minio.New(v.Endpoint, &minio.Options{Creds: credentials.NewStaticV4(v.Access, v.Secret, ""), Secure: true, Transport: transport, Region: "us-east-1", BucketLookup: minio.BucketLookupPath})
	Must(err)
	return Storage{client, v.Bucket}
}

var nameRE = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

func (s Storage) Put(ctx context.Context, kind, id string, data []byte) Object {
	Require(nameRE.MatchString(kind) && IsID(id) && len(data) > 0 && len(data) <= 6<<20, "对象类型、标识或大小不符合要求")
	digest := Digest(data)
	key := kind + "/" + id + "/" + digest
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err := s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{ContentType: "application/octet-stream", DisableMultipart: true, SendContentMd5: true})
	if err != nil {
		Fail(503, "storage.write", "原件写入不可用")
	}
	return Object{key, digest, int64(len(data))}
}
func (s Storage) Get(ctx context.Context, ref Object) []byte {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	obj, err := s.client.GetObject(ctx, s.bucket, ref.Key, minio.GetObjectOptions{})
	if err != nil {
		Fail(503, "storage.read", "原件读取不可用")
	}
	defer obj.Close()
	data, err := io.ReadAll(io.LimitReader(obj, 6<<20+1))
	if err != nil || int64(len(data)) != ref.Bytes || Digest(data) != ref.Digest {
		Fail(503, "storage.integrity", "原件不可用或内容校验不一致")
	}
	return data
}
func (s Storage) Ready(ctx context.Context) bool {
	ok, err := s.client.BucketExists(ctx, s.bucket)
	return ok && err == nil
}

// PurgeRecording accepts only the stored, immutable object for one expired session.
// Server-side bucket policy independently limits the only DeleteObject permission.
func (s Storage) PurgeRecording(ctx context.Context, id string, ref Object) {
	Permit(IsID(id) && regexp.MustCompile("^[0-9a-f]{64}$").MatchString(ref.Digest) && ref.Key == "casts/"+id+"/"+ref.Digest)
	limited, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	Must(s.client.RemoveObject(limited, s.bucket, ref.Key, minio.RemoveObjectOptions{}))
	_, err := s.client.StatObject(limited, s.bucket, ref.Key, minio.StatObjectOptions{})
	Check(err != nil && minio.ToErrorResponse(err).StatusCode == 404, "无法确认过期录像已清除")
}
