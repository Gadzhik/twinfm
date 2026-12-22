package localsend

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Device is another device found.
type Device struct {
	Info
	IP   string
	Seen time.Time
}

// Model and Type, readable.
func (d Device) Model() string {
	if d.DeviceModel != nil {
		return *d.DeviceModel
	}
	return ""
}

func (d Device) Type() string {
	if d.DeviceType != nil {
		return *d.DeviceType
	}
	return "desktop"
}

// Offer is what a sender asks to send.
type Offer struct {
	From  Device
	Files []FileMeta
}

// Size of all the files.
func (o Offer) Size() int64 {
	var n int64
	for _, f := range o.Files {
		n += f.Size
	}
	return n
}

// Config of a node.
type Config struct {
	Alias    string
	Port     int    // 0: DefaultPort, or a free one when it is taken
	HTTP     bool   // without encryption (LocalSend's "encryption off")
	CertFile string // where the certificate is kept ("": a new one each start)
	Bind     string // address to listen on ("": all)
	// NoMulticast: only the HTTP way (tests)
	NoMulticast   bool
	MulticastPort int // 0: DefaultPort
	// Ask decides about an offer: the folder to save into, or false. It
	// may block (the user is asked); nil declines everything.
	Ask func(Offer) (string, bool)
	// Received tells what was saved (or why it stopped).
	Received func(o Offer, saved []string, err error)
	// Changed: the list of devices changed.
	Changed func()
}

// Node is TwinFM on the LocalSend network.
type Node struct {
	cfg    Config
	info   Info
	fp     string
	cert   tls.Certificate
	ln     net.Listener
	srv    *http.Server
	mc     *net.UDPConn
	mcPort int

	mu      sync.Mutex
	devices map[string]Device // by fingerprint
	sess    *session
	asking  bool // an offer is being decided
	closed  bool
}

type rfile struct {
	meta  FileMeta
	token string
	done  bool
	saved string
}

type session struct {
	id    string
	ip    string
	offer Offer
	dir   string
	files map[string]*rfile
	taken map[string]bool
	saved []string
	last  time.Time
}

func token() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Start starts serving and, unless told not to, announces itself.
func Start(cfg Config) (*Node, error) {
	n := &Node{cfg: cfg, devices: map[string]Device{}}
	proto := "https"
	if cfg.HTTP {
		proto = "http"
		n.fp = randomFingerprint()
	} else {
		c, err := loadCert(cfg.CertFile)
		if err != nil {
			return nil, err
		}
		n.cert, n.fp = c, Fingerprint(c.Certificate[0])
	}
	port := cfg.Port
	if port == 0 {
		port = DefaultPort
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(cfg.Bind, strconv.Itoa(port)))
	if err != nil && cfg.Port == 0 { // taken (the LocalSend app itself?): another port
		ln, err = net.Listen("tcp", net.JoinHostPort(cfg.Bind, "0"))
	}
	if err != nil {
		return nil, err
	}
	n.ln = ln
	model, typ := deviceModel, deviceTypeDT
	n.info = Info{Alias: cfg.Alias, Version: Version, DeviceModel: &model, DeviceType: &typ, Fingerprint: n.fp,
		Port: ln.Addr().(*net.TCPAddr).Port, Protocol: proto}
	mux := http.NewServeMux()
	mux.HandleFunc(apiBase+"/register", n.register)
	mux.HandleFunc(apiBase+"/info", n.infoH)
	mux.HandleFunc(apiBase+"/prepare-upload", n.prepare)
	mux.HandleFunc(apiBase+"/upload", n.upload)
	mux.HandleFunc(apiBase+"/cancel", n.cancel)
	n.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	var sl net.Listener = ln
	if !cfg.HTTP {
		// a client's own certificate, if it shows one, tells its fingerprint
		sl = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{n.cert}, MinVersion: tls.VersionTLS12, ClientAuth: tls.RequestClientCert})
	}
	go n.srv.Serve(sl)
	n.mcPort = cfg.MulticastPort
	if n.mcPort == 0 {
		n.mcPort = DefaultPort
	}
	if !cfg.NoMulticast {
		if c, err := net.ListenMulticastUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP(group), Port: n.mcPort}); err == nil {
			n.mc = c
			go n.listen()
		}
		n.Announce()
	}
	go n.expire()
	return n, nil
}

// Port it serves on; Fingerprint of this device; Info as announced.
func (n *Node) Port() int           { return n.info.Port }
func (n *Node) Fingerprint() string { return n.fp }
func (n *Node) Info() Info          { return n.info }

// Multicast tells whether finding by multicast works here.
func (n *Node) Multicast() bool { return n.mc != nil }

// Close stops it; a transfer coming in is dropped.
func (n *Node) Close() {
	n.mu.Lock()
	n.closed = true
	s := n.sess
	n.sess = nil
	n.mu.Unlock()
	if s != nil {
		s.clean()
	}
	n.srv.Close()
	if n.mc != nil {
		n.mc.Close()
	}
}

// Devices found, by name.
func (n *Node) Devices() []Device {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []Device
	for _, d := range n.devices {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Alias) < strings.ToLower(out[j].Alias) })
	return out
}

func (n *Node) seen(in Info, ip string) {
	if in.Fingerprint == n.fp || in.Fingerprint == "" {
		return
	}
	if in.Port == 0 {
		in.Port = DefaultPort
	}
	if in.Protocol != "http" {
		in.Protocol = "https"
	}
	in.Announce = nil
	n.mu.Lock()
	old, had := n.devices[in.Fingerprint]
	n.devices[in.Fingerprint] = Device{Info: in, IP: ip, Seen: time.Now()}
	n.mu.Unlock()
	if (!had || old.IP != ip || old.Alias != in.Alias) && n.cfg.Changed != nil {
		n.cfg.Changed()
	}
}

// expire forgets devices not heard of for long, and stale transfers.
func (n *Node) expire() {
	for {
		time.Sleep(time.Minute)
		n.mu.Lock()
		if n.closed {
			n.mu.Unlock()
			return
		}
		for k, d := range n.devices {
			if time.Since(d.Seen) > 30*time.Minute {
				delete(n.devices, k)
			}
		}
		s := n.sess
		if s != nil && time.Since(s.last) > 5*time.Minute {
			n.sess = nil
		} else {
			s = nil
		}
		n.mu.Unlock()
		if s != nil {
			s.clean()
			n.report(s, errors.New("the transfer stopped (nothing came for 5 minutes)"))
		}
	}
}

// ---------------------------------------------------------------- multicast

func (n *Node) listen() {
	buf := make([]byte, 64<<10)
	for {
		k, from, err := n.mc.ReadFromUDP(buf)
		if err != nil {
			return
		}
		var in Info
		if json.Unmarshal(buf[:k], &in) != nil || in.Fingerprint == n.fp {
			continue
		}
		ip := from.IP.String()
		n.seen(in, ip)
		if in.Announce != nil && *in.Announce {
			go n.answer(in, ip)
		}
	}
}

// answer an announcement: by registering over HTTP, else by multicast.
func (n *Node) answer(in Info, ip string) {
	d := Device{Info: in, IP: ip}
	if d.Port == 0 {
		d.Port = DefaultPort
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := n.registerAt(ctx, ip, d.Port, d.Protocol); err == nil {
		return
	}
	n.multicast(false)
}

func (n *Node) multicast(announce bool) {
	in := n.info
	in.Announce = &announce
	b, _ := json.Marshal(in)
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP(group), Port: n.mcPort})
	if err != nil {
		return
	}
	defer c.Close()
	c.Write(b)
}

// Announce tells the network this device is here (three times, as
// LocalSend does: after 0.1, 0.6 and 2.6 s).
func (n *Node) Announce() {
	if n.cfg.NoMulticast {
		return
	}
	go func() {
		for _, d := range []time.Duration{100, 500, 2000} {
			time.Sleep(d * time.Millisecond)
			n.mu.Lock()
			closed := n.closed
			n.mu.Unlock()
			if closed {
				return
			}
			n.multicast(true)
		}
	}()
}

// ---------------------------------------------------------------- client

// client makes an HTTP client for a device; with pin, the device's
// certificate must have that fingerprint.
func (n *Node) client(pin string, timeout time.Duration, got *string) *http.Client {
	tc := &tls.Config{InsecureSkipVerify: true, // self-signed: checked below
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return ErrWrongKey
			}
			fp := Fingerprint(raw[0])
			if got != nil {
				*got = fp
			}
			if pin != "" && !strings.EqualFold(fp, pin) {
				return ErrWrongKey
			}
			return nil
		}}
	if !n.cfg.HTTP {
		// LocalSend asks the client for its certificate (its fingerprint
		// is the device's): give it whatever the server says it accepts
		c := n.cert
		tc.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &c, nil }
	}
	return &http.Client{Timeout: timeout, Transport: &http.Transport{TLSClientConfig: tc, DisableKeepAlives: true}}
}

func url(proto, ip string, port int, path string) string {
	if proto != "http" {
		proto = "https"
	}
	return proto + "://" + net.JoinHostPort(ip, strconv.Itoa(port)) + apiBase + path
}

// registerAt tells a device about this one and learns about it.
func (n *Node) registerAt(ctx context.Context, ip string, port int, proto string) (Device, error) {
	body, _ := json.Marshal(n.info)
	req, _ := http.NewRequestWithContext(ctx, "POST", url(proto, ip, port, "/register"), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	var fp string
	res, err := n.client("", 5*time.Second, &fp).Do(req)
	if err != nil {
		return Device{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return Device{}, fmt.Errorf("register: %s", res.Status)
	}
	var in Info
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&in); err != nil {
		return Device{}, err
	}
	if proto != "http" && fp != "" {
		in.Fingerprint = fp // over HTTPS the certificate tells it
	}
	if in.Port == 0 {
		in.Port = port
	}
	if in.Protocol == "" {
		in.Protocol = proto
	}
	n.seen(in, ip)
	return Device{Info: in, IP: ip}, nil
}

// Scan asks each address directly (when multicast does not get
// through): it is a scan of the network, done only when asked.
func (n *Node) Scan(ctx context.Context, ips []string, port int) int {
	if port == 0 {
		port = DefaultPort
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 48)
	found := 0
	var mu sync.Mutex
	for _, ip := range ips {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(ip string) {
			defer wg.Done()
			defer func() { <-sem }()
			for _, proto := range []string{"https", "http"} {
				c, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				_, err := n.registerAt(c, ip, port, proto)
				cancel()
				if err == nil {
					mu.Lock()
					found++
					mu.Unlock()
					return
				}
			}
		}(ip)
	}
	wg.Wait()
	return found
}

// Neighbours are the addresses of the /24 networks of these addresses.
func Neighbours(own []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, a := range own {
		ip := net.ParseIP(a).To4()
		if ip == nil {
			continue
		}
		for i := 1; i < 255; i++ {
			q := net.IPv4(ip[0], ip[1], ip[2], byte(i)).String()
			if q != a && !seen[q] {
				seen[q] = true
				out = append(out, q)
			}
		}
	}
	return out
}

// Progress of a sending.
type Progress func(done, total int64)

type countReader struct {
	r    io.Reader
	n    *int64
	tot  int64
	tell Progress
}

func (c *countReader) Read(b []byte) (int, error) {
	k, err := c.r.Read(b)
	*c.n += int64(k)
	if c.tell != nil {
		c.tell(*c.n, c.tot)
	}
	return k, err
}

// Item is a file to send and the name it is sent with ("folder/a.jpg"
// for a file in a folder sent).
type Item struct {
	Path string
	Name string
}

// Items lists the files to send for these paths: a folder gives all its
// files (links are not followed), named inside the folder.
func Items(paths []string) ([]Item, error) {
	var out []Item
	for _, p := range paths {
		fi, err := os.Lstat(p)
		if err != nil {
			return nil, err
		}
		if fi.Mode().IsRegular() {
			out = append(out, Item{p, filepath.Base(p)})
			continue
		}
		if !fi.IsDir() {
			continue
		}
		parent := filepath.Dir(p)
		err = filepath.WalkDir(p, func(q string, e os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.Type().IsRegular() {
				rel, _ := filepath.Rel(parent, q)
				out = append(out, Item{q, filepath.ToSlash(rel)})
				if len(out) > MaxFiles {
					return fmt.Errorf("more than %d files", MaxFiles)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Send sends files to a device; pin is its PIN, if it asks for one. It
// returns when they are all sent, or at the first error.
func (n *Node) Send(ctx context.Context, d Device, items []Item, pin string, tell Progress) error {
	metas := map[string]FileMeta{}
	paths := map[string]string{}
	var total int64
	for _, it := range items {
		p := it.Path
		fi, err := os.Stat(p)
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			continue
		}
		id := token()[:12]
		typ := mime.TypeByExtension(strings.ToLower(filepath.Ext(p)))
		if typ == "" {
			typ = "application/octet-stream"
		}
		if i := strings.Index(typ, ";"); i > 0 {
			typ = typ[:i]
		}
		mod := fi.ModTime().UTC().Format(time.RFC3339)
		metas[id] = FileMeta{ID: id, FileName: it.Name, Size: fi.Size(), FileType: typ, Metadata: &Meta{Modified: &mod}}
		paths[id] = p
		total += fi.Size()
	}
	if len(metas) == 0 {
		return errors.New("no files to send")
	}
	body, _ := json.Marshal(prepareReq{Info: n.info, Files: metas})
	u := url(d.Protocol, d.IP, d.Port, "/prepare-upload")
	if pin != "" {
		u += "?pin=" + neturl.QueryEscape(pin)
	}
	want := ""
	if d.Protocol != "http" {
		want = d.Fingerprint
	}
	// the receiver's person decides: up to some minutes
	req, _ := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := n.client(want, 5*time.Minute, nil).Do(req)
	if err != nil {
		if errors.Is(err, ErrWrongKey) {
			return ErrWrongKey
		}
		return err
	}
	var pr prepareResp
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&pr)
	res.Body.Close()
	switch res.StatusCode {
	case 200:
	case 204:
		return nil // the receiver needs none of them
	case 401:
		return ErrPIN
	case 403:
		return ErrRejected
	case 409:
		return ErrBusy
	case 429:
		return ErrTooMany
	default:
		return fmt.Errorf("prepare-upload: %s", res.Status)
	}
	if err != nil {
		return err
	}
	var done int64
	ids := make([]string, 0, len(pr.Files))
	for id := range pr.Files {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		p, ok := paths[id]
		if !ok {
			continue
		}
		if err := n.put(ctx, d, want, pr.SessionID, id, pr.Files[id], p, &done, total, tell); err != nil {
			if ctx.Err() != nil {
				c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				r, _ := http.NewRequestWithContext(c, "POST", url(d.Protocol, d.IP, d.Port, "/cancel?sessionId="+pr.SessionID), nil)
				if res, err := n.client(want, 3*time.Second, nil).Do(r); err == nil {
					res.Body.Close()
				}
				cancel()
			}
			return err
		}
	}
	return nil
}

func (n *Node) put(ctx context.Context, d Device, want, sid, id, tok, p string, done *int64, total int64, tell Progress) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, _ := f.Stat()
	q := "/upload?sessionId=" + sid + "&fileId=" + id + "&token=" + tok
	req, _ := http.NewRequestWithContext(ctx, "POST", url(d.Protocol, d.IP, d.Port, q), &countReader{r: f, n: done, tot: total, tell: tell})
	req.ContentLength = fi.Size()
	req.Header.Set("Content-Type", "application/octet-stream")
	res, err := n.client(want, 0, nil).Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	switch res.StatusCode {
	case 200, 204:
		return nil
	case 403:
		return ErrRejected
	case 409:
		return ErrBusy
	case 422:
		return ErrChecksum
	}
	return fmt.Errorf("upload %s: %s", filepath.Base(p), res.Status)
}

// ---------------------------------------------------------------- server

func remoteIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// peerFP: over HTTPS LocalSend clients show their own certificate; its
// fingerprint is the device's.
func peerFP(r *http.Request, said string) string {
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		return Fingerprint(r.TLS.PeerCertificates[0].Raw)
	}
	return said
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (n *Node) register(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST", 405)
		return
	}
	var in Info
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		http.Error(w, "invalid body", 400)
		return
	}
	in.Fingerprint = peerFP(r, in.Fingerprint)
	n.seen(in, remoteIP(r))
	out := n.info
	out.Announce = nil
	writeJSON(w, out)
}

func (n *Node) infoH(w http.ResponseWriter, r *http.Request) {
	out := n.info
	out.Announce = nil
	writeJSON(w, out)
}

// MaxFiles in one offer.
const MaxFiles = 10000

func (n *Node) prepare(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST", 405)
		return
	}
	var req prepareReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(&req); err != nil || len(req.Files) > MaxFiles {
		http.Error(w, "invalid body", 400)
		return
	}
	ip := remoteIP(r)
	req.Info.Fingerprint = peerFP(r, req.Info.Fingerprint)
	if n.cfg.Ask == nil {
		http.Error(w, "rejected", 403)
		return
	}
	n.mu.Lock()
	busy := n.sess != nil || n.asking
	if !busy {
		n.asking = true
	}
	n.mu.Unlock()
	if busy {
		http.Error(w, "blocked by another session", 409)
		return
	}
	defer func() { n.mu.Lock(); n.asking = false; n.mu.Unlock() }()
	n.seen(req.Info, ip)
	var files []FileMeta
	for _, f := range req.Files {
		if f.Size < 0 || f.ID == "" {
			http.Error(w, "invalid body", 400)
			return
		}
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].FileName < files[j].FileName })
	offer := Offer{From: Device{Info: req.Info, IP: ip, Seen: time.Now()}, Files: files}
	dir, ok := n.cfg.Ask(offer)
	if !ok {
		http.Error(w, "rejected", 403)
		return
	}
	s := &session{id: token(), ip: ip, offer: offer, dir: dir, files: map[string]*rfile{}, taken: map[string]bool{}, last: time.Now()}
	resp := prepareResp{SessionID: s.id, Files: map[string]string{}}
	for _, f := range files {
		t := token()
		s.files[f.ID] = &rfile{meta: f, token: t}
		resp.Files[f.ID] = t
	}
	n.mu.Lock()
	if n.sess != nil || n.closed {
		n.mu.Unlock()
		http.Error(w, "blocked by another session", 409)
		return
	}
	if len(files) == 0 {
		n.mu.Unlock()
		w.WriteHeader(204)
		return
	}
	n.sess = s
	n.mu.Unlock()
	writeJSON(w, resp)
}

func (n *Node) upload(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST", 405)
		return
	}
	q := r.URL.Query()
	sid, fid, tok := q.Get("sessionId"), q.Get("fileId"), q.Get("token")
	if sid == "" || fid == "" || tok == "" {
		http.Error(w, "missing parameters", 400)
		return
	}
	n.mu.Lock()
	s := n.sess
	var f *rfile
	if s != nil && s.id == sid && s.ip == remoteIP(r) {
		f = s.files[fid]
	}
	if f == nil || f.token != tok || f.done {
		n.mu.Unlock()
		if s != nil && s.id != sid {
			http.Error(w, "blocked by another session", 409)
			return
		}
		http.Error(w, "invalid token or IP address", 403)
		return
	}
	s.last = time.Now()
	dst := freeName(s.dir, safeRel(f.meta.FileName), s.taken)
	s.taken[dst] = true
	n.mu.Unlock()

	err := receive(r.Body, dst, f.meta)
	n.mu.Lock()
	delete(s.taken, dst)
	if err == nil {
		f.done, f.saved = true, dst
		s.saved = append(s.saved, dst)
	}
	s.last = time.Now()
	all := true
	for _, x := range s.files {
		if !x.done {
			all = false
		}
	}
	end := all && n.sess == s
	if end {
		n.sess = nil
	}
	n.mu.Unlock()
	switch {
	case errors.Is(err, ErrChecksum):
		http.Error(w, "checksum mismatch", 422)
	case err != nil:
		http.Error(w, "could not save", 500)
	default:
		w.WriteHeader(200)
	}
	if end {
		n.report(s, nil)
	}
}

// receive writes a file through a hidden part file, only as long as it
// was said to be, checking its checksum when one was given.
func receive(body io.Reader, dst string, m FileMeta) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".twinfm-part-*")
	if err != nil {
		return err
	}
	h := sha256.New()
	k, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(body, m.Size+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && k != m.Size {
		err = fmt.Errorf("%d bytes instead of %d", k, m.Size)
	}
	if err == nil && m.SHA256 != nil && *m.SHA256 != "" && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), *m.SHA256) {
		err = ErrChecksum
	}
	if err == nil && m.Metadata != nil && m.Metadata.Modified != nil {
		if t, perr := time.Parse(time.RFC3339Nano, *m.Metadata.Modified); perr == nil {
			os.Chtimes(tmp.Name(), time.Now(), t)
		}
	}
	if err == nil {
		if _, serr := os.Lstat(dst); serr == nil {
			err = fmt.Errorf("%s appeared meanwhile", dst)
		} else {
			err = os.Rename(tmp.Name(), dst)
		}
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

func (n *Node) cancel(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("sessionId")
	n.mu.Lock()
	s := n.sess
	if s != nil && (s.id == sid || sid == "") && s.ip == remoteIP(r) {
		n.sess = nil
	} else {
		s = nil
	}
	n.mu.Unlock()
	if s != nil {
		n.report(s, errors.New("the sender cancelled"))
	}
	w.WriteHeader(200)
}

// clean: nothing to do, as each upload removes its own part file
func (s *session) clean() {}

func (n *Node) report(s *session, err error) {
	if n.cfg.Received != nil {
		n.cfg.Received(s.offer, append([]string(nil), s.saved...), err)
	}
}
