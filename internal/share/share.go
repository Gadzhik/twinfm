// Package share gives files to a phone on the same network: a small web
// server on a random port serves them under a random, unguessable path,
// shown as a QR code to scan. It only serves the files it was given, only
// for reading, and stops when told or after a while.
package share

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"rsc.io/qr"
)

// Server serves some files until Stop.
type Server struct {
	files []string // OS paths
	token string
	ln    net.Listener
	srv   *http.Server
	gets  atomic.Int64 // downloads started
	done  chan struct{}
}

// ListenAddr is every interface (a phone fetches the files); the tests
// use the loopback, so Windows does not ask to let them through its
// firewall.
var ListenAddr = ":47391"

// Port is the one a firewall can be opened for once; when another
// program holds it, a free one is taken.
const Port = 47391

// Start serves files (OS paths of regular files) on every interface, on
// Port (or a free one when it is taken), for at most life.
func Start(files []string, life time.Duration) (*Server, error) {
	if len(files) == 0 {
		return nil, errors.New("no files")
	}
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a file", filepath.Base(f))
		}
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", ListenAddr)
	if err != nil && ListenAddr == fmt.Sprintf(":%d", Port) {
		ln, err = net.Listen("tcp", ":0")
	}
	if err != nil {
		return nil, err
	}
	s := &Server{files: append([]string(nil), files...), token: hex.EncodeToString(b), ln: ln, done: make(chan struct{})}
	s.srv = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		_ = s.srv.Serve(ln)
		close(s.done)
	}()
	if life > 0 {
		go func() {
			select {
			case <-time.After(life):
				s.Stop()
			case <-s.done:
			}
		}()
	}
	return s, nil
}

// Port is the port the server listens on.
func (s *Server) Port() int { return s.ln.Addr().(*net.TCPAddr).Port }

// URL is the address to open from host (an address of this computer).
func (s *Server) URL(host string) string {
	return "http://" + net.JoinHostPort(host, strconv.Itoa(s.Port())) + "/" + s.token + "/"
}

// Downloads is how many downloads were started.
func (s *Server) Downloads() int64 { return s.gets.Load() }

// Done is closed when the server has stopped.
func (s *Server) Done() <-chan struct{} { return s.done }

// Stop stops serving; downloads under way are cut.
func (s *Server) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.srv.Shutdown(ctx)
	_ = s.srv.Close()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/"+s.token+"/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if rest == "" {
		if len(s.files) == 1 {
			s.serveFile(w, r, 0)
			return
		}
		s.index(w)
		return
	}
	i, err := strconv.Atoi(strings.SplitN(rest, "/", 2)[0])
	if err != nil || i < 0 || i >= len(s.files) {
		http.NotFound(w, r)
		return
	}
	s.serveFile(w, r, i)
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, i int) {
	f, err := os.Open(s.files[i])
	if err != nil {
		http.Error(w, "the file is gone", http.StatusGone)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "the file is gone", http.StatusGone)
		return
	}
	name := filepath.Base(s.files[i])
	if t := mime.TypeByExtension(filepath.Ext(name)); t != "" {
		w.Header().Set("Content-Type", t)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	if r.Method == http.MethodGet && r.Header.Get("Range") == "" {
		s.gets.Add(1)
	}
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func (s *Server) index(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>TwinFM</title>` +
		`<style>body{font:18px sans-serif;margin:1em}a{display:block;padding:.7em 0;border-bottom:1px solid #ccc}small{color:#777}</style></head><body>`)
	for i, f := range s.files {
		size := ""
		if info, err := os.Stat(f); err == nil {
			size = humanSize(info.Size())
		}
		fmt.Fprintf(&b, `<a href="%d/%s">%s <small>%s</small></a>`, i, url.PathEscape(filepath.Base(f)), html.EscapeString(filepath.Base(f)), size)
	}
	b.WriteString("</body></html>")
	_, _ = w.Write([]byte(b.String()))
}

func humanSize(n int64) string {
	const k = 1024
	switch {
	case n < k:
		return fmt.Sprintf("%d B", n)
	case n < k*k:
		return fmt.Sprintf("%.1f KB", float64(n)/k)
	case n < k*k*k:
		return fmt.Sprintf("%.1f MB", float64(n)/(k*k))
	}
	return fmt.Sprintf("%.2f GB", float64(n)/(k*k*k))
}

// Addresses lists this computer's IPv4 addresses a phone on the same
// network can reach: private ones first (home and office networks), no
// loopback, no link-local.
func Addresses() []string {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	type addr struct {
		ip      string
		private bool
		virtual bool
	}
	var out []addr
	for _, in := range ifs {
		if in.Flags&net.FlagUp == 0 || in.Flags&net.FlagLoopback != 0 {
			continue
		}
		as, _ := in.Addrs()
		for _, a := range as {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := n.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, addr{ip.String(), ip.IsPrivate(), isVirtual(in.Name)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].virtual != out[j].virtual {
			return !out[i].virtual
		}
		return out[i].private && !out[j].private
	})
	var ips []string
	for _, a := range out {
		ips = append(ips, a.ip)
	}
	return ips
}

// isVirtual names the interfaces of containers, VMs and VPNs: a phone
// cannot reach those addresses.
func isVirtual(name string) bool {
	n := strings.ToLower(name)
	for _, p := range []string{"docker", "br-", "veth", "virbr", "vmnet", "vboxnet", "tun", "tap", "wg", "tailscale", "zt", "lxc", "cni", "flannel", "podman", "vethernet"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

// QR draws text as a QR code, scale pixels a module, with the quiet zone
// readers need around it.
func QR(text string, scale int) (image.Image, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	const quiet = 4
	n := c.Size + 2*quiet
	img := image.NewGray(image.Rect(0, 0, n*scale, n*scale))
	for y := 0; y < n*scale; y++ {
		for x := 0; x < n*scale; x++ {
			mx, my := x/scale-quiet, y/scale-quiet
			v := uint8(255)
			if mx >= 0 && my >= 0 && mx < c.Size && my < c.Size && c.Black(mx, my) {
				v = 0
			}
			img.SetGray(x, y, color.Gray{v})
		}
	}
	return img, nil
}
