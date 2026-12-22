package webaccess

import (
	"archive/zip"
	"bytes"
	"crypto/tls"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"twinfm/internal/peer"
)

type phone struct {
	t *testing.T
	c *http.Client
	s *Server
}

func (p *phone) get(path string) (int, string, http.Header) {
	p.t.Helper()
	r, err := p.c.Get(p.base() + path)
	if err != nil {
		p.t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b), r.Header
}

func (p *phone) base() string {
	u := p.s.URL("127.0.0.1")
	return u[:strings.Index(u, "/t/")]
}

func newPhone(t *testing.T, s *Server) *phone {
	jar, _ := cookiejar.New(nil)
	return &phone{t: t, s: s, c: &http.Client{Jar: jar, Timeout: 10 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}}
}

func setup(t *testing.T, https bool) (*Server, string, string, chan Device) {
	dir, ro := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "note.txt"), []byte("hello phone"), 0o644)
	os.WriteFile(filepath.Join(dir, "page.html"), []byte("<script>alert(1)</script>"), 0o644)
	os.WriteFile(filepath.Join(dir, "video.mp4"), bytes.Repeat([]byte{7}, 5000), 0o644)
	os.WriteFile(filepath.Join(ro, "keep.txt"), []byte("keep"), 0o644)
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	var pb bytes.Buffer
	png.Encode(&pb, img)
	os.WriteFile(filepath.Join(dir, "pic.png"), pb.Bytes(), 0o644)
	asked := make(chan Device, 8)
	s, err := Start(Config{Bind: "127.0.0.1", HTTPS: https,
		Shares: func() []peer.Share {
			return []peer.Share{{Name: "docs", Path: dir}, {Name: "photos", Path: ro, ReadOnly: true}}
		},
		Ask: func(d Device) { asked <- d }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s, dir, ro, asked
}

func TestAccess(t *testing.T) {
	s, dir, ro, asked := setup(t, false)
	p := newPhone(t, s)

	// no link: nothing
	if code, _, _ := p.get("/f/docs/sub/note.txt"); code != http.StatusForbidden {
		t.Fatal(code)
	}
	if code, _, _ := p.get("/t/" + strings.Repeat("0", 32)); code != http.StatusNotFound {
		t.Fatal("a wrong key let in", code)
	}
	// the link: waiting to be allowed
	code, body, _ := p.get(s.URL("127.0.0.1")[len(p.base()):])
	d := <-asked
	if code != 200 || !strings.Contains(body, "Waiting") || !strings.Contains(body, d.ID) || d.Addr != "127.0.0.1" {
		t.Fatal(code, body, d)
	}
	if _, body, _ := p.get("/f/docs/sub/note.txt"); strings.Contains(body, "hello phone") {
		t.Fatal("served before allowed")
	}
	s.Allow(d.ID)
	if _, body, _ := p.get("/"); !strings.Contains(body, "docs") || !strings.Contains(body, "read only") {
		t.Fatal(body)
	}
	if _, body, h := p.get("/f/docs/sub/note.txt"); body != "hello phone" || !strings.Contains(h.Get("Content-Type"), "text/plain") {
		t.Fatal(body, h)
	}
	// a page that would run: downloaded, never shown
	_, body, h := p.get("/f/docs/page.html")
	if !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") || strings.Contains(h.Get("Content-Type"), "html") {
		t.Fatal(h)
	}
	_ = body
	// video seeks
	req, _ := http.NewRequest("GET", p.base()+"/f/docs/video.mp4", nil)
	req.Header.Set("Range", "bytes=100-199")
	r, err := p.c.Do(req)
	if err != nil || r.StatusCode != http.StatusPartialContent {
		t.Fatal(err, r.StatusCode)
	}
	r.Body.Close()
	// listing, thumbnail
	_, body, _ = p.get("/f/docs")
	for _, w := range []string{"sub", "pic.png", "/thumb/docs/pic.png", "Upload"} {
		if !strings.Contains(body, w) {
			t.Fatalf("listing has no %q", w)
		}
	}
	if _, body, _ := p.get("/f/photos"); strings.Contains(body, "Upload") {
		t.Fatal("upload offered in a read-only folder")
	}
	if code, body, h := p.get("/thumb/docs/pic.png"); code != 200 || h.Get("Content-Type") != "image/jpeg" || len(body) < 100 {
		t.Fatal(code, h)
	}

	// nothing outside
	secret := filepath.Join(filepath.Dir(dir), "secret.txt")
	os.WriteFile(secret, []byte("outside"), 0o644)
	defer os.Remove(secret)
	for _, u := range []string{"/f/docs/../secret.txt", "/f/docs/%2e%2e/secret.txt", "/f/nope/x", "/f/docs/..%2f..%2fsecret.txt"} {
		if _, body, _ := p.get(u); strings.Contains(body, "outside") {
			t.Fatalf("%s served a file outside", u)
		}
	}
	if runtime.GOOS != "windows" {
		os.Symlink(secret, filepath.Join(dir, "link.txt"))
		if _, body, _ := p.get("/f/docs/link.txt"); strings.Contains(body, "outside") {
			t.Fatal("followed a link out")
		}
	}

	// zip of a folder
	_, body, _ = p.get("/zip/docs")
	zr, err := zip.NewReader(bytes.NewReader([]byte(body)), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	got := strings.Join(names, ",")
	if !strings.Contains(got, "sub/note.txt") || strings.Contains(got, "link.txt") {
		t.Fatal(got)
	}

	// upload, with the page's token; the same name again gets " (2)"
	up := func(folder, csrf, name, data string) int {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		mw.WriteField("csrf", csrf)
		fw, _ := mw.CreateFormFile("f", name)
		fw.Write([]byte(data))
		mw.Close()
		r, err := p.c.Post(p.base()+"/up/"+folder, mw.FormDataContentType(), &b)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	var csrf string
	s.mu.Lock()
	for _, se := range s.sessions {
		csrf = se.csrf
	}
	s.mu.Unlock()
	if c := up("docs", csrf, "photo.jpg", "one"); c != 200 {
		t.Fatal(c)
	}
	if c := up("docs", csrf, "photo.jpg", "two"); c != 200 {
		t.Fatal(c)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "photo.jpg")); string(b) != "one" {
		t.Fatal("written over")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "photo (2).jpg")); string(b) != "two" {
		t.Fatal("no second copy")
	}
	if c := up("docs", "forged", "x.txt", "x"); c != http.StatusForbidden {
		t.Fatal("upload without the page's token", c)
	}
	if c := up("photos", csrf, "x.txt", "x"); c != http.StatusForbidden {
		t.Fatal("upload to a read-only folder", c)
	}
	if c := up("docs", csrf, "../../evil.txt", "x"); c != 200 {
		t.Fatal(c)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(dir)), "evil.txt")); err == nil {
		t.Fatal("upload went outside")
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err != nil {
		t.Fatal("the name was not cut to its last part")
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), "twinfm-part") {
			t.Fatal("part file left:", e.Name())
		}
	}
	if es, _ := os.ReadDir(ro); len(es) != 1 {
		t.Fatal("read-only folder changed")
	}

	// a second phone with the same link must be allowed on its own; denied, it stays out
	p2 := newPhone(t, s)
	p2.get(s.URL("127.0.0.1")[len(p.base()):])
	d2 := <-asked
	s.Deny(d2.ID)
	if code, body, _ := p2.get("/f/docs/sub/note.txt"); code != http.StatusForbidden || strings.Contains(body, "hello") {
		t.Fatal(code)
	}
	// the first one denied later: out at once
	s.Deny(d.ID)
	if code, _, _ := p.get("/"); code != http.StatusForbidden {
		t.Fatal(code)
	}
	if len(s.Devices()) != 2 {
		t.Fatal(s.Devices())
	}
	s.Stop()
	if _, err := p.c.Get(p.base() + "/"); err == nil {
		t.Fatal("still serving after Stop")
	}
}

func TestHTTPSAndIdle(t *testing.T) {
	s, _, _, asked := setup(t, true)
	if !strings.HasPrefix(s.URL("127.0.0.1"), "https://") || len(s.CertHash()) != 23 {
		t.Fatal(s.URL("127.0.0.1"), s.CertHash())
	}
	p := newPhone(t, s)
	p.get(s.URL("127.0.0.1")[len(p.base()):])
	s.Allow((<-asked).ID)
	if _, body, _ := p.get("/f/docs/sub/note.txt"); body != "hello phone" {
		t.Fatal(body)
	}
	// idle: stops by itself
	s2, err := Start(Config{Bind: "127.0.0.1", Idle: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-s2.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("did not stop when unused")
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{"a.jpg": "a.jpg", "../../x": "x", `C:\Users\x.txt`: "x.txt", ".bashrc": "", "..": "", "a:b": "", " IMG 1.jpg ": "IMG 1.jpg"} {
		if got := safeName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestRussianPages(t *testing.T) {
	s, _, _, asked := setup(t, false)
	p := newPhone(t, s)
	p.get(s.URL("127.0.0.1")[len(p.base()):])
	s.Allow((<-asked).ID)
	req, _ := http.NewRequest("GET", p.base()+"/f/docs", nil)
	req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en;q=0.8")
	r, err := p.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.Contains(string(b), "Загрузить") || !strings.Contains(string(b), "Папка в ZIP") {
		t.Fatal(string(b))
	}
	if _, body, _ := p.get("/f/docs"); !strings.Contains(body, "Upload") {
		t.Fatal("English by default")
	}
}
