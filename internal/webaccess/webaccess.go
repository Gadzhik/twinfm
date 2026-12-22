// Package webaccess opens the shared folders to a phone's (or any)
// browser on the same network: browse, view photos and videos, download
// files and whole folders (zip), upload to the folders not read-only.
//
// The link holds a random key, new at each start, shown as a QR code;
// each new browser must then be allowed on the computer. Only the shared
// folders are served (the checks of package peer: nothing outside them,
// links out included). Files a browser would run (HTML, SVG…) are only
// downloaded, never shown in the page's origin.
package webaccess

import (
	"archive/zip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"math/big"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"twinfm/internal/peer"
)

// Device is a browser that came with the link.
type Device struct {
	ID      string // to allow or deny it (not its session)
	Addr    string
	Agent   string
	Allowed bool
	Denied  bool
	Seen    time.Time
}

type session struct {
	cookie, csrf string
	dev          Device
}

// Config says how to start.
type Config struct {
	Port   int           // 0: any free port
	Bind   string        // "" every network; "127.0.0.1" for tests
	HTTPS  bool          // a self-signed certificate (the browser warns once)
	Idle   time.Duration // stop after this long unused (0: never)
	Shares func() []peer.Share
	// Ask is told of each new browser (on its own goroutine); answer with
	// Allow or Deny.
	Ask func(Device)
}

// Server serves until Stop.
type Server struct {
	cfg      Config
	token    string
	ln       net.Listener
	srv      *http.Server
	certHash string

	mu       sync.Mutex
	sessions map[string]*session // by cookie
	lastUse  time.Time
	done     chan struct{}
	stopped  bool
	thumbs   map[string][]byte
}

const cookieName = "twinfm"

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Start listens on every network of the computer.
func Start(cfg Config) (*Server, error) {
	s := &Server{cfg: cfg, token: random(16), sessions: map[string]*session{}, lastUse: time.Now(),
		done: make(chan struct{}), thumbs: map[string][]byte{}}
	ln, err := net.Listen("tcp", net.JoinHostPort(cfg.Bind, fmt.Sprint(cfg.Port)))
	if err != nil {
		return nil, err
	}
	if cfg.HTTPS {
		cert, hash, err := selfSigned()
		if err != nil {
			ln.Close()
			return nil, err
		}
		s.certHash = hash
		ln = tls.NewListener(ln, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}})
	}
	s.ln = ln
	s.srv = &http.Server{Handler: s, ReadHeaderTimeout: 20 * time.Second, IdleTimeout: 2 * time.Minute}
	go s.srv.Serve(ln)
	if cfg.Idle > 0 {
		go s.watchIdle()
	}
	return s, nil
}

func selfSigned() (tls.Certificate, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "TwinFM"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(30 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, a := range addrs() {
		tmpl.IPAddresses = append(tmpl.IPAddresses, net.ParseIP(a))
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	h := sha256.Sum256(der)
	var parts []string
	for _, b := range h[:8] {
		parts = append(parts, fmt.Sprintf("%02X", b))
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, strings.Join(parts, ":"), nil
}

func addrs() []string {
	var out []string
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 {
			continue
		}
		as, _ := i.Addrs()
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLinkLocalUnicast() {
				out = append(out, n.IP.String())
			}
		}
	}
	return out
}

// Port is the port listened on.
func (s *Server) Port() int { return s.ln.Addr().(*net.TCPAddr).Port }

// URL is the link for a host (an address of this computer).
func (s *Server) URL(host string) string {
	scheme := "http"
	if s.cfg.HTTPS {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/t/%s", scheme, net.JoinHostPort(host, fmt.Sprint(s.Port())), s.token)
}

// CertHash is the beginning of the certificate's SHA-256 ("" without HTTPS),
// to compare with the one the browser shows.
func (s *Server) CertHash() string { return s.certHash }

// Done is closed when the server stops (Stop or idle).
func (s *Server) Done() <-chan struct{} { return s.done }

// Stop ends serving, and every browser's access with it.
func (s *Server) Stop() {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.stopped = true
	close(s.done)
	s.mu.Unlock()
	s.srv.Close()
}

func (s *Server) watchIdle() {
	t := time.NewTicker(min(time.Minute, max(s.cfg.Idle/2, time.Millisecond)))
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			s.mu.Lock()
			idle := time.Since(s.lastUse) > s.cfg.Idle
			s.mu.Unlock()
			if idle {
				s.Stop()
				return
			}
		}
	}
}

// Devices lists the browsers that came, newest last.
func (s *Server) Devices() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Device
	for _, se := range s.sessions {
		out = append(out, se.dev)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seen.Before(out[j].Seen) })
	return out
}

func (s *Server) set(id string, allow bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, se := range s.sessions {
		if se.dev.ID == id {
			se.dev.Allowed, se.dev.Denied = allow, !allow
		}
	}
}

// Allow lets a browser in.
func (s *Server) Allow(id string) { s.set(id, true) }

// Deny shuts a browser out (also one allowed before).
func (s *Server) Deny(id string) { s.set(id, false) }

func (s *Server) shares() []peer.Share {
	if s.cfg.Shares == nil {
		return nil
	}
	return s.cfg.Shares()
}

// ---------------------------------------------------------------- requests

func secureHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	secureHeaders(w)
	if strings.HasPrefix(r.URL.Path, "/t/") {
		s.enter(w, r)
		return
	}
	se := s.session(r)
	if se == nil {
		page(w, http.StatusForbidden, "TwinFM", "<p>"+t(r, "Open the link shown on the computer (its QR code) again.")+"</p>")
		return
	}
	s.mu.Lock()
	dev := se.dev
	s.lastUse = time.Now()
	s.mu.Unlock()
	switch {
	case dev.Denied:
		page(w, http.StatusForbidden, "TwinFM", "<p>"+t(r, "Not allowed on the computer.")+"</p>")
		return
	case !dev.Allowed:
		w.Header().Set("Refresh", "2")
		page(w, http.StatusOK, "TwinFM", "<p>"+t(r, "Waiting: allow this device on the computer.")+"</p><p class=dim>"+html.EscapeString(dev.ID)+"</p>")
		return
	}
	p, err := url.PathUnescape(r.URL.EscapedPath())
	if err != nil {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	switch {
	case r.Method == http.MethodPost && strings.HasPrefix(p, "/up/"):
		s.upload(w, r, se, strings.TrimPrefix(p, "/up"))
	case r.Method != http.MethodGet && r.Method != http.MethodHead:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case p == "/":
		s.root(w, r)
	case strings.HasPrefix(p, "/f/"):
		s.file(w, r, se, strings.TrimPrefix(p, "/f"))
	case strings.HasPrefix(p, "/zip/"):
		s.zip(w, strings.TrimPrefix(p, "/zip"))
	case strings.HasPrefix(p, "/thumb/"):
		s.thumb(w, strings.TrimPrefix(p, "/thumb"))
	default:
		http.NotFound(w, r)
	}
}

// enter takes the key of the link and gives the browser its session.
func (s *Server) enter(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimPrefix(r.URL.Path, "/t/")
	if subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) != 1 {
		http.NotFound(w, r)
		return
	}
	if se := s.session(r); se != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	agent := r.UserAgent()
	if len(agent) > 200 {
		agent = agent[:200]
	}
	se := &session{cookie: random(32), csrf: random(16),
		dev: Device{ID: strings.ToUpper(random(3)), Addr: host, Agent: agent, Seen: time.Now()}}
	s.mu.Lock()
	if len(s.sessions) >= 64 { // the link went far: no more
		s.mu.Unlock()
		page(w, http.StatusTooManyRequests, "TwinFM", "<p>"+t(r, "Too many devices: start the access again on the computer.")+"</p>")
		return
	}
	s.sessions[se.cookie] = se
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: se.cookie, Path: "/", HttpOnly: true,
		Secure: s.cfg.HTTPS, SameSite: http.SameSiteStrictMode})
	if s.cfg.Ask != nil {
		go s.cfg.Ask(se.dev)
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) session(r *http.Request) *session {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[c.Value]
}

// href makes a link of "/share/a b/c" under a route.
func href(route, p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i, x := range parts {
		parts[i] = url.PathEscape(x)
	}
	return route + "/" + strings.Join(parts, "/")
}

const style = `<style>
:root{color-scheme:light dark;--dim:#888;--line:#8883}
body{font:16px system-ui,sans-serif;margin:0;padding:0 0 4em}
header{position:sticky;top:0;background:Canvas;border-bottom:1px solid var(--line);padding:.6em .8em;overflow-wrap:anywhere}
header a{text-decoration:none}
ul{list-style:none;margin:0;padding:0}
li{display:flex;align-items:center;gap:.7em;padding:.45em .8em;border-bottom:1px solid var(--line)}
li a.n{flex:1;text-decoration:none;color:inherit;overflow-wrap:anywhere}
.dim{color:var(--dim);font-size:.85em;white-space:nowrap}
.ic{width:48px;height:48px;object-fit:cover;border-radius:6px;flex:none;display:flex;align-items:center;justify-content:center;font-size:1.6em}
.bar{padding:.6em .8em;display:flex;gap:.6em;flex-wrap:wrap;align-items:center}
.bar a,.bar button{padding:.45em .9em;border:1px solid var(--line);border-radius:8px;text-decoration:none;font:inherit}
</style>`

func page(w http.ResponseWriter, code int, title, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	fmt.Fprintf(w, `<!doctype html><html><head><meta charset=utf-8><meta name=viewport content="width=device-width,initial-scale=1"><title>%s</title>%s</head><body>%s</body></html>`,
		html.EscapeString(title), style, body)
}

func (s *Server) root(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	b.WriteString("<header><b>TwinFM</b></header><ul>")
	shares := s.shares()
	if len(shares) == 0 {
		b.WriteString("<li>" + t(r, "No folder is shared.") + "</li>")
	}
	for _, sh := range shares {
		mode := ""
		if sh.ReadOnly {
			mode = t(r, "read only")
		}
		fmt.Fprintf(&b, `<li><span class=ic>📁</span><a class=n href="%s">%s</a><span class=dim>%s</span></li>`,
			html.EscapeString(href("/f", sh.Name)), html.EscapeString(sh.Name), mode)
	}
	b.WriteString("</ul>")
	page(w, http.StatusOK, "TwinFM", b.String())
}

func errCode(err error) int {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return http.StatusNotFound
	case errors.Is(err, peer.ErrReadOnlyShare):
		return http.StatusForbidden
	}
	return http.StatusForbidden
}

// target finds a path in the shares and checks it stays inside.
func (s *Server) target(p string, follow bool) (*peer.Target, error) {
	t, err := peer.Locate(s.shares(), p)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, peer.ErrDenied
	}
	if err := peer.Inside(t, follow); err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Server) file(w http.ResponseWriter, r *http.Request, se *session, p string) {
	t, err := s.target(p, true)
	if err != nil {
		http.Error(w, "not there", errCode(err))
		return
	}
	fi, err := os.Stat(t.Full())
	if err != nil {
		http.Error(w, "not there", errCode(err))
		return
	}
	if fi.IsDir() {
		s.list(w, r, se, p, t)
		return
	}
	f, err := os.Open(t.Full())
	if err != nil {
		http.Error(w, "cannot read", errCode(err))
		return
	}
	defer f.Close()
	name := fi.Name()
	ctype, inline := kind(name)
	w.Header().Set("Content-Type", ctype)
	disp := "attachment"
	if inline && r.URL.Query().Get("dl") == "" {
		disp = "inline"
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": name}))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	if strings.HasPrefix(ctype, "application/pdf") {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; object-src 'self'")
	}
	http.ServeContent(w, r, name, fi.ModTime(), f) // ranges: videos seek
}

// kind gives a file's type, and whether a browser may show it: pictures,
// sound, video, PDF and text; never HTML, SVG or scripts (they would run
// in this page's origin).
func kind(name string) (string, bool) {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".png":
		return "image/png", true
	case ".gif":
		return "image/gif", true
	case ".webp":
		return "image/webp", true
	case ".avif":
		return "image/avif", true
	case ".bmp":
		return "image/bmp", true
	case ".mp4", ".m4v":
		return "video/mp4", true
	case ".webm":
		return "video/webm", true
	case ".mov":
		return "video/quicktime", true
	case ".mp3":
		return "audio/mpeg", true
	case ".m4a", ".aac":
		return "audio/mp4", true
	case ".ogg", ".oga", ".opus":
		return "audio/ogg", true
	case ".flac":
		return "audio/flac", true
	case ".wav":
		return "audio/wav", true
	case ".pdf":
		return "application/pdf", true
	case ".txt", ".md", ".log", ".csv", ".json", ".yaml", ".yml", ".toml", ".ini", ".conf", ".go", ".py", ".c", ".h", ".rs", ".java", ".sh", ".xml":
		return "text/plain; charset=utf-8", true
	}
	return "application/octet-stream", false
}

func isPicture(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

func icon(name string, dir bool) string {
	if dir {
		return "📁"
	}
	ct, _ := kind(name)
	switch {
	case strings.HasPrefix(ct, "video/"):
		return "🎬"
	case strings.HasPrefix(ct, "audio/"):
		return "🎵"
	case strings.HasPrefix(ct, "text/"), ct == "application/pdf":
		return "📄"
	}
	return "📦"
}

func human(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	d, e := int64(u), 0
	for m := n / u; m >= u; m /= u {
		d *= u
		e++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(d), "KMGTPE"[e])
}

func (s *Server) list(w http.ResponseWriter, r *http.Request, se *session, p string, tg *peer.Target) {
	des, err := os.ReadDir(tg.Full())
	if err != nil {
		http.Error(w, "cannot read", errCode(err))
		return
	}
	type row struct {
		name string
		dir  bool
		size int64
		mod  time.Time
	}
	var rows []row
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".") {
			continue // hidden files, and the part files of uploads
		}
		fi, err := os.Stat(filepath.Join(tg.Full(), de.Name()))
		if err != nil {
			continue
		}
		rows = append(rows, row{de.Name(), fi.IsDir(), fi.Size(), fi.ModTime()})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].dir != rows[j].dir {
			return rows[i].dir
		}
		return strings.ToLower(rows[i].name) < strings.ToLower(rows[j].name)
	})
	clean := "/" + strings.Trim(path.Clean("/"+p), "/")
	var b strings.Builder
	b.WriteString(`<header><a href="/">TwinFM</a>`)
	acc := ""
	for _, part := range strings.Split(strings.Trim(clean, "/"), "/") {
		acc += "/" + part
		fmt.Fprintf(&b, ` / <a href="%s">%s</a>`, html.EscapeString(href("/f", acc)), html.EscapeString(part))
	}
	b.WriteString("</header><div class=bar>")
	fmt.Fprintf(&b, `<a href="%s">⬇ %s</a>`, html.EscapeString(href("/zip", clean)), t(r, "Folder as zip"))
	if !tg.Share().ReadOnly {
		fmt.Fprintf(&b, `<form method=post enctype="multipart/form-data" action="%s"><input type=hidden name=csrf value="%s"><input type=file name=f multiple> <button>⬆ %s</button></form>`,
			html.EscapeString(href("/up", clean)), se.csrf, t(r, "Upload"))
	}
	b.WriteString("</div><ul>")
	if len(rows) == 0 {
		b.WriteString("<li class=dim>" + t(r, "Empty") + "</li>")
	}
	for _, row := range rows {
		child := clean + "/" + row.name
		ic := `<span class=ic>` + icon(row.name, row.dir) + `</span>`
		if !row.dir && isPicture(row.name) {
			ic = fmt.Sprintf(`<img class=ic loading=lazy alt="" src="%s">`, html.EscapeString(href("/thumb", child)))
		}
		info := ""
		if !row.dir {
			info = human(row.size) + " · "
		}
		info += row.mod.Format("2006-01-02")
		dl := ""
		if !row.dir {
			dl = fmt.Sprintf(` <a href="%s?dl=1" aria-label="download">⬇</a>`, html.EscapeString(href("/f", child)))
		}
		fmt.Fprintf(&b, `<li>%s<a class=n href="%s">%s</a><span class=dim>%s</span>%s</li>`,
			ic, html.EscapeString(href("/f", child)), html.EscapeString(row.name), info, dl)
	}
	b.WriteString("</ul>")
	page(w, http.StatusOK, path.Base(clean), b.String())
}

// zip streams a folder; what is outside the share (links out) is left out.
func (s *Server) zip(w http.ResponseWriter, p string) {
	t, err := s.target(p, true)
	if err != nil {
		http.Error(w, "not there", errCode(err))
		return
	}
	if fi, err := os.Stat(t.Full()); err != nil || !fi.IsDir() {
		http.Error(w, "not a folder", http.StatusBadRequest)
		return
	}
	name := filepath.Base(t.Full())
	if t.Rel() == "" {
		name = t.Share().Name
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
	zw := zip.NewWriter(w)
	defer zw.Close()
	base := "/" + strings.Trim(path.Clean("/"+p), "/")
	filepath.WalkDir(t.Full(), func(full string, d fs.DirEntry, err error) error {
		if err != nil || full == t.Full() {
			return nil
		}
		rel, _ := filepath.Rel(t.Full(), full)
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(d.Name(), ".") && strings.Contains(d.Name(), ".twinfm-part-") {
			return nil
		}
		ct, err := s.target(base+"/"+rel, true)
		if err != nil {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		fi, err := os.Stat(ct.Full())
		if err != nil {
			return nil
		}
		if fi.IsDir() {
			if d.Type()&fs.ModeSymlink != 0 {
				return nil // not walked into: a link to a folder in the share would repeat it
			}
			zw.CreateHeader(&zip.FileHeader{Name: rel + "/", Modified: fi.ModTime()})
			return nil
		}
		f, err := os.Open(ct.Full())
		if err != nil {
			return nil
		}
		defer f.Close()
		hw, err := zw.CreateHeader(&zip.FileHeader{Name: rel, Method: zip.Deflate, Modified: fi.ModTime()})
		if err != nil {
			return err
		}
		_, err = io.Copy(hw, f)
		return err
	})
}

// upload takes files into a folder not read-only: each into a part file
// put in place when whole, under a name not taken (nothing is written over).
func (s *Server) upload(w http.ResponseWriter, r *http.Request, se *session, p string) {
	t, err := s.target(p, true)
	if err == nil && t.Share().ReadOnly {
		err = peer.ErrReadOnlyShare
	}
	if err != nil {
		http.Error(w, "not allowed", errCode(err))
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "bad upload", http.StatusBadRequest)
		return
	}
	csrfOK := false
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			http.Error(w, "upload cut off", http.StatusBadRequest)
			return
		}
		if part.FormName() == "csrf" {
			b, _ := io.ReadAll(io.LimitReader(part, 100))
			csrfOK = subtle.ConstantTimeCompare(b, []byte(se.csrf)) == 1
			continue
		}
		if part.FormName() != "f" || part.FileName() == "" {
			continue
		}
		if !csrfOK { // the form sends it first
			http.Error(w, "not from this page", http.StatusForbidden)
			return
		}
		if err := saveUpload(t.Full(), part.FileName(), part); err != nil {
			http.Error(w, "not saved: "+scrub(err), http.StatusInternalServerError)
			return
		}
	}
	http.Redirect(w, r, href("/f", p), http.StatusSeeOther)
}

func scrub(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		return s[i+2:]
	}
	return s
}

// safeName is the last part of a name a browser sent, or "".
func safeName(n string) string {
	n = strings.ReplaceAll(n, `\`, "/")
	n = path.Base("/" + n)
	n = strings.TrimSpace(n)
	if n == "/" || n == "." || n == ".." || strings.HasPrefix(n, ".") || strings.ContainsAny(n, "\x00:*?\"<>|") {
		return ""
	}
	return n
}

func saveUpload(dir, name string, r io.Reader) error {
	name = safeName(name)
	if name == "" {
		return errors.New("a file name not allowed")
	}
	part := filepath.Join(dir, "."+name+".twinfm-part-"+random(6))
	f, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(part)
		return err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		dst := filepath.Join(dir, name)
		if i > 1 {
			dst = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		}
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		// a link would put it in place even if a file came meanwhile: rename does not
		if err := os.Link(part, dst); err == nil {
			os.Remove(part)
			return nil
		} else if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err := os.Rename(part, dst); err != nil { // no hard links here (FAT, some shares)
			os.Remove(part)
			return err
		}
		return nil
	}
	os.Remove(part)
	return errors.New("too many files of that name")
}

var ru = map[string]string{
	"Open the link shown on the computer (its QR code) again.":  "Откройте ссылку с компьютера (его QR-код) снова.",
	"Not allowed on the computer.":                              "На компьютере доступ не разрешён.",
	"Waiting: allow this device on the computer.":               "Ожидание: разрешите это устройство на компьютере.",
	"Too many devices: start the access again on the computer.": "Слишком много устройств: включите доступ на компьютере заново.",
	"No folder is shared.":                                      "Общих папок нет.",
	"read only":                                                 "только чтение",
	"Folder as zip":                                             "Папка в ZIP",
	"Upload":                                                    "Загрузить",
	"Empty":                                                     "Пусто",
}

// t gives the browser's language (Russian or English) of a page text.
func t(r *http.Request, s string) string {
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "ru") {
		if v, ok := ru[s]; ok {
			return v
		}
	}
	return s
}
