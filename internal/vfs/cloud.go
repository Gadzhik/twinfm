package vfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/hirochachacha/go-smb2"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/studio-b12/gowebdav"
)

// splitTop splits "/top/rest/of/path" into ("top", "rest/of/path").
func splitTop(p string) (string, string) {
	p = strings.Trim(p, "/")
	top, rest, _ := strings.Cut(p, "/")
	return top, rest
}

// ---------------------------------------------------------------- WebDAV

// WebDAV is a file system on a WebDAV server (Nextcloud, ownCloud, NAS…).
type WebDAV struct {
	params ConnParams
	c      *gowebdav.Client
	base   string
}

// DialWebDAV connects to a WebDAV server. Dir may contain the server path,
// e.g. /remote.php/dav/files/user for Nextcloud.
func DialWebDAV(p ConnParams) (*WebDAV, error) {
	scheme := "http"
	if p.TLS || p.Proto == "webdavs" || p.Proto == "davs" || p.Proto == "https" {
		scheme = "https"
	}
	host := p.Host
	if p.Port != 0 {
		host = net.JoinHostPort(p.Host, fmt.Sprint(p.Port))
	}
	url := scheme + "://" + host + "/" + strings.TrimPrefix(p.Share, "/")
	c := gowebdav.NewClient(url, p.User, p.Password)
	c.SetTimeout(30 * time.Second)
	if err := c.Connect(); err != nil {
		return nil, err
	}
	return &WebDAV{params: p, c: c, base: url}, nil
}

func (w *WebDAV) Scheme() string { return "webdav" }
func (w *WebDAV) ID() string     { return strings.TrimSuffix(w.base, "/") }
func (w *WebDAV) Label() string  { return w.params.Host }
func (w *WebDAV) ReadOnly() bool { return false }
func (w *WebDAV) Close() error   { return nil }
func (w *WebDAV) Home() string   { return "/" }

func (w *WebDAV) List(dir string) ([]Entry, error) {
	fis, err := w.c.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(fis))
	for _, fi := range fis {
		out = append(out, entryFromInfo(fi.Name(), fi))
	}
	return out, nil
}

func (w *WebDAV) Stat(p string) (Entry, error) {
	fi, err := w.c.Stat(p)
	if err != nil {
		return Entry{}, err
	}
	return entryFromInfo(Base(p), fi), nil
}

func (w *WebDAV) Open(p string) (io.ReadCloser, error) { return w.c.ReadStream(p) }

func (w *WebDAV) Create(p string) (io.WriteCloser, error) {
	pr, pw := io.Pipe()
	wr := &pipeWriter{pw: pw, done: make(chan error, 1)}
	go func() {
		err := w.c.WriteStream(p, pr, 0o644)
		pr.CloseWithError(err)
		wr.done <- err
	}()
	return wr, nil
}

func (w *WebDAV) Mkdir(p string) error  { return w.c.Mkdir(p, 0o755) }
func (w *WebDAV) Remove(p string) error { return w.c.Remove(p) }
func (w *WebDAV) Rename(from, to string) error {
	return w.c.Rename(from, to, false)
}
func (w *WebDAV) Join(elem ...string) string { return SlashJoin(elem...) }
func (w *WebDAV) Parent(p string) string     { return SlashParent(p) }
func (w *WebDAV) Root(string) string         { return "/" }

// pipeWriter turns an upload function that consumes a reader into a WriteCloser.
type pipeWriter struct {
	pw   *io.PipeWriter
	done chan error
}

func (w *pipeWriter) Write(b []byte) (int, error) { return w.pw.Write(b) }
func (w *pipeWriter) Close() error {
	w.pw.Close()
	return <-w.done
}

// ---------------------------------------------------------------- SMB

// SMB is a Windows/Samba share file system. The root lists the shares;
// "/share/dir/file" addresses files inside a share.
type SMB struct {
	params  ConnParams
	conn    net.Conn
	sess    *smb2.Session
	mu      sync.Mutex
	mounted map[string]*smb2.Share
}

// DialSMB connects to an SMB2/3 server (port 445). Domain may be given as
// DOMAIN\user in the user field.
func DialSMB(p ConnParams) (*SMB, error) {
	port := p.Port
	if port == 0 {
		port = 445
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(p.Host, fmt.Sprint(port)), 15*time.Second)
	if err != nil {
		return nil, err
	}
	user, domain := p.User, ""
	if d, u, ok := strings.Cut(p.User, `\`); ok {
		domain, user = d, u
	}
	if user == "" {
		user = "guest"
	}
	d := &smb2.Dialer{Initiator: &smb2.NTLMInitiator{User: user, Password: p.Password, Domain: domain}}
	s, err := d.Dial(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &SMB{params: p, conn: conn, sess: s, mounted: map[string]*smb2.Share{}}, nil
}

func (s *SMB) Scheme() string { return "smb" }
func (s *SMB) ID() string     { return "smb://" + s.params.User + "@" + s.params.Host }
func (s *SMB) Label() string  { return s.params.Host }
func (s *SMB) ReadOnly() bool { return false }
func (s *SMB) Home() string {
	if s.params.Share != "" {
		return "/" + strings.Trim(s.params.Share, "/")
	}
	return "/"
}

func (s *SMB) Close() error {
	s.mu.Lock()
	for _, sh := range s.mounted {
		sh.Umount()
	}
	s.mu.Unlock()
	s.sess.Logoff()
	return s.conn.Close()
}

func (s *SMB) share(name string) (*smb2.Share, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sh, ok := s.mounted[name]; ok {
		return sh, nil
	}
	sh, err := s.sess.Mount(name)
	if err != nil {
		return nil, err
	}
	s.mounted[name] = sh
	return sh, nil
}

// resolve returns the mounted share and the path inside it ("" = share root).
func (s *SMB) resolve(p string) (*smb2.Share, string, error) {
	top, rest := splitTop(p)
	if top == "" {
		return nil, "", errors.New("not inside a share")
	}
	sh, err := s.share(top)
	return sh, rest, err
}

func (s *SMB) List(dir string) ([]Entry, error) {
	if top, _ := splitTop(dir); top == "" {
		names, err := s.sess.ListSharenames()
		if err != nil {
			return nil, err
		}
		out := []Entry{}
		for _, n := range names {
			if strings.HasSuffix(n, "$") { // hidden admin shares (IPC$, C$)
				continue
			}
			out = append(out, Entry{Name: n, IsDir: true, Mode: fs.ModeDir | 0o755})
		}
		return out, nil
	}
	sh, rest, err := s.resolve(dir)
	if err != nil {
		return nil, err
	}
	if rest == "" {
		rest = "."
	}
	fis, err := sh.ReadDir(rest)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(fis))
	for _, fi := range fis {
		out = append(out, entryFromInfo(fi.Name(), fi))
	}
	return out, nil
}

func (s *SMB) Stat(p string) (Entry, error) {
	top, rest := splitTop(p)
	if top == "" || rest == "" {
		return Entry{Name: Base(p), IsDir: true, Mode: fs.ModeDir | 0o755}, nil
	}
	sh, rest, err := s.resolve(p)
	if err != nil {
		return Entry{}, err
	}
	fi, err := sh.Stat(rest)
	if err != nil {
		return Entry{}, err
	}
	return entryFromInfo(Base(p), fi), nil
}

func (s *SMB) Open(p string) (io.ReadCloser, error) {
	sh, rest, err := s.resolve(p)
	if err != nil {
		return nil, err
	}
	return sh.Open(rest)
}

func (s *SMB) Create(p string) (io.WriteCloser, error) {
	sh, rest, err := s.resolve(p)
	if err != nil {
		return nil, err
	}
	return sh.OpenFile(rest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
}

func (s *SMB) Mkdir(p string) error {
	sh, rest, err := s.resolve(p)
	if err != nil {
		return err
	}
	return sh.Mkdir(rest, 0o755)
}

func (s *SMB) Remove(p string) error {
	sh, rest, err := s.resolve(p)
	if err != nil {
		return err
	}
	return sh.Remove(rest)
}

func (s *SMB) Rename(from, to string) error {
	sh, a, err := s.resolve(from)
	if err != nil {
		return err
	}
	top1, _ := splitTop(from)
	top2, b := splitTop(to)
	if top1 != top2 {
		return errors.New("cannot rename across shares")
	}
	return sh.Rename(a, b)
}

func (s *SMB) Join(elem ...string) string { return SlashJoin(elem...) }
func (s *SMB) Parent(p string) string     { return SlashParent(p) }
func (s *SMB) Root(string) string         { return "/" }

// ---------------------------------------------------------------- S3

// S3 is an S3-compatible object store (AWS, MinIO, Backblaze, Wasabi, R2…).
// The root lists buckets; folders are key prefixes.
type S3 struct {
	params ConnParams
	c      *minio.Client
}

// DialS3 connects to an S3 endpoint. Host is the endpoint (s3.amazonaws.com),
// User the access key, Password the secret key, Share an optional bucket.
func DialS3(p ConnParams) (*S3, error) {
	endpoint := p.Host
	if p.Port != 0 {
		endpoint = net.JoinHostPort(p.Host, fmt.Sprint(p.Port))
	}
	secure := true
	if p.Proto == "s3+http" {
		secure = false
	}
	c, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(p.User, p.Password, ""),
		Secure: secure,
		Region: p.Region,
	})
	if err != nil {
		return nil, err
	}
	s := &S3{params: p, c: c}
	// verify credentials early
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if p.Share != "" {
		if _, err := c.BucketExists(ctx, p.Share); err != nil {
			return nil, err
		}
	} else if _, err := c.ListBuckets(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *S3) Scheme() string { return "s3" }
func (s *S3) ID() string     { return "s3://" + s.params.User + "@" + s.params.Host }
func (s *S3) Label() string  { return s.params.Host }
func (s *S3) ReadOnly() bool { return false }
func (s *S3) Close() error   { return nil }
func (s *S3) Home() string {
	if s.params.Share != "" {
		return "/" + s.params.Share
	}
	return "/"
}

func ctx30() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 60*time.Second)
}

func (s *S3) List(dir string) ([]Entry, error) {
	ctx, cancel := ctx30()
	defer cancel()
	bucket, prefix := splitTop(dir)
	if bucket == "" {
		bs, err := s.c.ListBuckets(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]Entry, 0, len(bs))
		for _, b := range bs {
			out = append(out, Entry{Name: b.Name, IsDir: true, ModTime: b.CreationDate, Mode: fs.ModeDir | 0o755})
		}
		return out, nil
	}
	if prefix != "" {
		prefix += "/"
	}
	var out []Entry
	seen := map[string]bool{} // some servers return a folder both as prefix and marker
	for o := range s.c.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: prefix}) {
		if o.Err != nil {
			return nil, o.Err
		}
		name := strings.TrimPrefix(o.Key, prefix)
		if name == "" {
			continue // the folder marker itself
		}
		if strings.HasSuffix(name, "/") {
			n := strings.TrimSuffix(name, "/")
			if !seen[n+"/"] {
				seen[n+"/"] = true
				out = append(out, Entry{Name: n, IsDir: true, Mode: fs.ModeDir | 0o755})
			}
			continue
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, Entry{Name: name, Size: o.Size, ModTime: o.LastModified, Mode: 0o644})
		}
	}
	return out, nil
}

func (s *S3) Stat(p string) (Entry, error) {
	bucket, key := splitTop(p)
	if bucket == "" || key == "" {
		return Entry{Name: Base(p), IsDir: true, Mode: fs.ModeDir | 0o755}, nil
	}
	ctx, cancel := ctx30()
	defer cancel()
	if o, err := s.c.StatObject(ctx, bucket, key, minio.StatObjectOptions{}); err == nil {
		return Entry{Name: Base(p), Size: o.Size, ModTime: o.LastModified, Mode: 0o644}, nil
	}
	// a "directory" exists if any object has this prefix
	for o := range s.c.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: key + "/", MaxKeys: 1}) {
		if o.Err == nil {
			return Entry{Name: Base(p), IsDir: true, Mode: fs.ModeDir | 0o755}, nil
		}
	}
	return Entry{}, fs.ErrNotExist
}

func (s *S3) Open(p string) (io.ReadCloser, error) {
	bucket, key := splitTop(p)
	obj, err := s.c.GetObject(context.Background(), bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	return obj, nil
}

func (s *S3) Create(p string) (io.WriteCloser, error) {
	bucket, key := splitTop(p)
	if bucket == "" || key == "" {
		return nil, errors.New("choose a bucket first")
	}
	pr, pw := io.Pipe()
	wr := &pipeWriter{pw: pw, done: make(chan error, 1)}
	go func() {
		_, err := s.c.PutObject(context.Background(), bucket, key, pr, -1, minio.PutObjectOptions{PartSize: 16 << 20})
		pr.CloseWithError(err)
		wr.done <- err
	}()
	return wr, nil
}

func (s *S3) Mkdir(p string) error {
	bucket, key := splitTop(p)
	ctx, cancel := ctx30()
	defer cancel()
	if key == "" {
		return s.c.MakeBucket(ctx, bucket, minio.MakeBucketOptions{Region: s.params.Region})
	}
	_, err := s.c.PutObject(ctx, bucket, key+"/", strings.NewReader(""), 0, minio.PutObjectOptions{})
	return err
}

func (s *S3) Remove(p string) error {
	bucket, key := splitTop(p)
	ctx, cancel := ctx30()
	defer cancel()
	if key == "" {
		return s.c.RemoveBucket(ctx, bucket)
	}
	if e, err := s.Stat(p); err == nil && e.IsDir {
		key += "/" // remove the folder marker (contents were removed before)
	}
	return s.c.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{})
}

func (s *S3) Rename(from, to string) error {
	b1, k1 := splitTop(from)
	b2, k2 := splitTop(to)
	ctx, cancel := ctx30()
	defer cancel()
	if e, err := s.Stat(from); err == nil && e.IsDir {
		return errors.New("renaming folders is not supported on S3; copy and delete instead")
	}
	if _, err := s.c.CopyObject(ctx, minio.CopyDestOptions{Bucket: b2, Object: k2}, minio.CopySrcOptions{Bucket: b1, Object: k1}); err != nil {
		return err
	}
	return s.c.RemoveObject(ctx, b1, k1, minio.RemoveObjectOptions{})
}

func (s *S3) Join(elem ...string) string { return SlashJoin(elem...) }
func (s *S3) Parent(p string) string     { return SlashParent(p) }
func (s *S3) Root(string) string         { return "/" }
