package vfs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Cloud storage through rclone: every remote set up with `rclone config`
// (Google Drive, OneDrive, Dropbox, S3, Mega, pCloud…) opens as a folder.
// TwinFM starts one `rclone rcd` in the background, listening on
// 127.0.0.1 with a random password, and talks to its HTTP API; file
// contents are read through --rc-serve and written with
// operations/uploadfile.

// RclonePath is the rclone program to run; empty: "rclone" from PATH.
var RclonePath string

// ErrNoRclone is returned when the rclone program cannot be found.
var ErrNoRclone = errors.New("rclone is not installed (https://rclone.org/downloads/)")

// rcClient calls a running rclone remote-control server.
type rcClient struct {
	base       string // http://127.0.0.1:port
	user, pass string
	http       *http.Client
}

// rcError is an error answer of the rc API.
type rcError struct {
	Error  string `json:"error"`
	Status int    `json:"status"`
}

func (c *rcClient) call(ctx context.Context, method string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(c.user, c.pass)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return decodeRC(resp, out)
}

func decodeRC(resp *http.Response, out any) error {
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e rcError
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return rcErr(e.Error)
		}
		return fmt.Errorf("rclone: %s", resp.Status)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// rcErr turns rclone's messages into the errors the rest of TwinFM checks.
func rcErr(msg string) error {
	l := strings.ToLower(msg)
	if strings.Contains(l, "not found") || strings.Contains(l, "doesn't exist") {
		return fmt.Errorf("%s: %w", msg, fs.ErrNotExist)
	}
	return errors.New("rclone: " + msg)
}

func (c *rcClient) remotes(ctx context.Context) ([]string, error) {
	var out struct {
		Remotes []string `json:"remotes"`
	}
	if err := c.call(ctx, "config/listremotes", map[string]any{}, &out); err != nil {
		return nil, err
	}
	return out.Remotes, nil
}

// ---------------------------------------------------------------- server

var rcloneSrv struct {
	mu  sync.Mutex
	c   *rcClient
	cmd *exec.Cmd
}

// rcloneServer returns the client of the background rclone, starting it on
// first use.
func rcloneServer() (*rcClient, error) {
	rcloneSrv.mu.Lock()
	defer rcloneSrv.mu.Unlock()
	if rcloneSrv.c != nil && rcloneSrv.cmd != nil && rcloneSrv.cmd.ProcessState == nil {
		return rcloneSrv.c, nil
	}
	bin := RclonePath
	if bin == "" {
		bin = "rclone"
	}
	bin, err := exec.LookPath(bin)
	if err != nil {
		return nil, ErrNoRclone
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	addr := l.Addr().String()
	l.Close()
	key := make([]byte, 16)
	rand.Read(key)
	c := &rcClient{base: "http://" + addr, user: "twinfm", pass: hex.EncodeToString(key), http: &http.Client{}}
	cmd := exec.Command(bin, "rcd", "--rc-addr="+addr, "--rc-user="+c.user, "--rc-pass="+c.pass,
		"--rc-serve", "--ask-password=false", "--log-level=ERROR")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	rcloneProcAttr(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting rclone: %w", err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	deadline := time.Now().Add(15 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := c.call(ctx, "rc/noop", map[string]any{}, nil)
		cancel()
		if err == nil {
			break
		}
		select {
		case <-exited:
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = "it exited at start"
			}
			return nil, fmt.Errorf("rclone: %s", msg)
		default:
		}
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			return nil, errors.New("rclone did not start in 15 seconds")
		}
		time.Sleep(100 * time.Millisecond)
	}
	rcloneSrv.c, rcloneSrv.cmd = c, cmd
	return c, nil
}

// StopRclone ends the background rclone, if one was started.
func StopRclone() {
	rcloneSrv.mu.Lock()
	defer rcloneSrv.mu.Unlock()
	if rcloneSrv.cmd != nil && rcloneSrv.cmd.Process != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if rcloneSrv.c.call(ctx, "core/quit", map[string]any{}, nil) != nil {
			rcloneSrv.cmd.Process.Kill()
		}
		cancel()
	}
	rcloneSrv.c, rcloneSrv.cmd = nil, nil
}

// RcloneRemotes lists the remotes of the rclone config ("gdrive", …).
func RcloneRemotes() ([]string, error) {
	c, err := rcloneServer()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.remotes(ctx)
}

// RcloneAvailable reports whether the rclone program can be found.
func RcloneAvailable() bool {
	bin := RclonePath
	if bin == "" {
		bin = "rclone"
	}
	_, err := exec.LookPath(bin)
	return err == nil
}

// ---------------------------------------------------------------- file system

// Rclone is one rclone remote ("gdrive:") as a file system.
type Rclone struct {
	c      *rcClient
	remote string // remote name without the colon
	base   string // folder inside the remote the FS starts at ("" = top)
}

// DialRclone opens remote (the name in rclone config, with or without
// the colon) through the background rclone. p.Host is the remote, p.Share
// an optional folder inside it.
func DialRclone(p ConnParams) (*Rclone, error) {
	c, err := rcloneServer()
	if err != nil {
		return nil, err
	}
	return dialRclone(c, p)
}

func dialRclone(c *rcClient, p ConnParams) (*Rclone, error) {
	r := &Rclone{c: c, remote: strings.TrimSuffix(p.Host, ":"), base: strings.Trim(p.Share, "/")}
	if r.remote == "" {
		return nil, errors.New("no rclone remote given")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// a cheap check that the remote exists and answers
	var out struct{}
	if err := c.call(ctx, "operations/list", map[string]any{"fs": r.fs(), "remote": "", "opt": map[string]any{"dirsOnly": true, "noModTime": true, "noMimeType": true}}, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", r.remote, err)
	}
	return r, nil
}

func (r *Rclone) fs() string {
	return r.remote + ":" + r.base
}

// rel turns a TwinFM path ("/a/b") into a path inside the remote ("a/b").
func (r *Rclone) rel(p string) string { return strings.Trim(p, "/") }

func (r *Rclone) Scheme() string { return "rclone" }
func (r *Rclone) ID() string {
	id := "rclone:" + r.remote + ":"
	if r.base != "" {
		id += r.base
	}
	return id
}
func (r *Rclone) Label() string  { return r.remote + ":" }
func (r *Rclone) ReadOnly() bool { return false }
func (r *Rclone) Close() error   { return nil }
func (r *Rclone) Home() string   { return "/" }

func (r *Rclone) Join(elem ...string) string { return SlashJoin(elem...) }
func (r *Rclone) Parent(p string) string     { return SlashParent(p) }
func (r *Rclone) Root(string) string         { return "/" }

func ctxLong() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Minute)
}

type rcItem struct {
	Name    string `json:"Name"`
	Size    int64  `json:"Size"`
	ModTime string `json:"ModTime"`
	IsDir   bool   `json:"IsDir"`
}

func (it rcItem) entry() Entry {
	e := Entry{Name: it.Name, Size: it.Size, IsDir: it.IsDir, Mode: 0o644}
	if e.Size < 0 { // unknown, e.g. Google Docs
		e.Size = 0
	}
	if it.IsDir {
		e.Mode = fs.ModeDir | 0o755
		e.Size = 0
	}
	if t, err := time.Parse(time.RFC3339Nano, it.ModTime); err == nil && t.Year() > 1971 {
		e.ModTime = t
	}
	return e
}

func (r *Rclone) List(dir string) ([]Entry, error) {
	ctx, cancel := ctxLong()
	defer cancel()
	var out struct {
		List []rcItem `json:"list"`
	}
	if err := r.c.call(ctx, "operations/list", map[string]any{"fs": r.fs(), "remote": r.rel(dir), "opt": map[string]any{"noMimeType": true}}, &out); err != nil {
		return nil, err
	}
	es := make([]Entry, 0, len(out.List))
	for _, it := range out.List {
		es = append(es, it.entry())
	}
	return es, nil
}

func (r *Rclone) Stat(p string) (Entry, error) {
	if r.rel(p) == "" {
		return Entry{Name: "/", IsDir: true, Mode: fs.ModeDir | 0o755}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var out struct {
		Item *rcItem `json:"item"`
	}
	if err := r.c.call(ctx, "operations/stat", map[string]any{"fs": r.fs(), "remote": r.rel(p), "opt": map[string]any{"noMimeType": true}}, &out); err != nil {
		return Entry{}, err
	}
	if out.Item == nil {
		return Entry{}, &fs.PathError{Op: "stat", Path: p, Err: fs.ErrNotExist}
	}
	return out.Item.entry(), nil
}

// objectURL is where --rc-serve serves the file p.
func (r *Rclone) objectURL(p string) string {
	u := url.URL{Path: "/[" + r.fs() + "]/" + r.rel(p)}
	return r.c.base + u.EscapedPath()
}

func (r *Rclone) Open(p string) (io.ReadCloser, error) {
	req, err := http.NewRequest(http.MethodGet, r.objectURL(p), nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(r.c.user, r.c.pass)
	resp, err := r.c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
		}
		return nil, decodeRC(resp, nil)
	}
	return resp.Body, nil
}

func (r *Rclone) Create(p string) (io.WriteCloser, error) {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	w := &rcUpload{pw: pw, mw: mw, done: make(chan error, 1)}
	q := url.Values{"fs": {r.fs()}, "remote": {r.rel(SlashParent(p))}}
	go func() {
		req, err := http.NewRequest(http.MethodPost, r.c.base+"/operations/uploadfile?"+q.Encode(), pr)
		if err == nil {
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.SetBasicAuth(r.c.user, r.c.pass)
			var resp *http.Response
			resp, err = r.c.http.Do(req)
			if err == nil {
				err = decodeRC(resp, nil)
				resp.Body.Close()
			}
		}
		pr.CloseWithError(err)
		w.done <- err
	}()
	// the part header goes into the pipe: only once the request reads it
	part, err := mw.CreateFormFile("file0", Base(p))
	if err != nil {
		pw.CloseWithError(err)
		<-w.done
		return nil, err
	}
	w.part = part
	return w, nil
}

// rcUpload streams a file into a multipart upload.
type rcUpload struct {
	pw   *io.PipeWriter
	mw   *multipart.Writer
	part io.Writer
	done chan error
}

func (w *rcUpload) Write(b []byte) (int, error) { return w.part.Write(b) }
func (w *rcUpload) Close() error {
	err := w.mw.Close()
	w.pw.CloseWithError(err)
	if uerr := <-w.done; uerr != nil {
		return uerr
	}
	return err
}

func (r *Rclone) Mkdir(p string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return r.c.call(ctx, "operations/mkdir", map[string]any{"fs": r.fs(), "remote": r.rel(p)}, nil)
}

func (r *Rclone) Remove(p string) error {
	e, err := r.Stat(p)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	method := "operations/deletefile"
	if e.IsDir {
		method = "operations/rmdir"
	}
	return r.c.call(ctx, method, map[string]any{"fs": r.fs(), "remote": r.rel(p)}, nil)
}

func (r *Rclone) Rename(from, to string) error {
	e, err := r.Stat(from)
	if err != nil {
		return err
	}
	ctx, cancel := ctxLong()
	defer cancel()
	if !e.IsDir {
		return r.c.call(ctx, "operations/movefile", map[string]any{
			"srcFs": r.fs(), "srcRemote": r.rel(from), "dstFs": r.fs(), "dstRemote": r.rel(to)}, nil)
	}
	// folders: move what is inside, then drop the empty source
	sub := func(p string) string { return strings.TrimSuffix(r.fs(), "/") + "/" + r.rel(p) }
	if r.base == "" {
		sub = func(p string) string { return r.remote + ":" + r.rel(p) }
	}
	if err := r.c.call(ctx, "sync/move", map[string]any{"srcFs": sub(from), "dstFs": sub(to), "deleteEmptySrcDirs": true}, nil); err != nil {
		return err
	}
	_ = r.c.call(ctx, "operations/rmdir", map[string]any{"fs": r.fs(), "remote": r.rel(from)}, nil)
	return nil
}

// FreeSpace asks the remote for its quota (not every backend knows it).
func (r *Rclone) FreeSpace() (free, total uint64, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out struct {
		Total *int64 `json:"total"`
		Free  *int64 `json:"free"`
	}
	if r.c.call(ctx, "operations/about", map[string]any{"fs": r.remote + ":"}, &out) != nil || out.Total == nil || out.Free == nil {
		return 0, 0, false
	}
	return uint64(*out.Free), uint64(*out.Total), true
}
