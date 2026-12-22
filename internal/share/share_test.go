package share

import (
	"bytes"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// the loopback only: no firewall question on Windows
func TestMain(m *testing.M) {
	ListenAddr = "127.0.0.1:0"
	os.Exit(m.Run())
}

func get(t *testing.T, u string) (int, string, http.Header) {
	t.Helper()
	r, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b), r.Header
}

func TestServeOneAndMany(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "отчёт 1.txt"), filepath.Join(dir, "b.bin")
	os.WriteFile(a, []byte("hello"), 0o644)
	os.WriteFile(b, []byte{1, 2, 3}, 0o644)
	os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("no"), 0o644)

	s, err := Start([]string{a}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u := s.URL("127.0.0.1")
	code, body, h := get(t, u)
	if code != 200 || body != "hello" || !strings.Contains(h.Get("Content-Disposition"), "attachment") {
		t.Errorf("%d %q %v", code, body, h)
	}
	if s.Downloads() != 1 {
		t.Errorf("downloads %d", s.Downloads())
	}
	// nothing but the token's path; no other file, no climbing out
	base := strings.TrimSuffix(u, s.token+"/")
	for _, p := range []string{base, base + "secret.txt", base + "x" + s.token[1:] + "/", u + "1", u + "../secret.txt", u + "-1"} {
		if code, _, _ := get(t, p); code != 404 {
			t.Errorf("%s: %d", p, code)
		}
	}
	if r, _ := http.Post(u, "text/plain", strings.NewReader("x")); r == nil || r.StatusCode != 405 {
		t.Error("POST allowed")
	}
	s.Stop()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("did not stop")
	}
	if _, err := http.Get(u); err == nil {
		t.Error("still serving after Stop")
	}

	m, err := Start([]string{a, b}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	code, body, _ = get(t, m.URL("127.0.0.1"))
	if code != 200 || !strings.Contains(body, "отчёт 1.txt") || !strings.Contains(body, `href="1/b.bin"`) {
		t.Errorf("index %d %q", code, body)
	}
	if _, body, _ := get(t, m.URL("127.0.0.1")+"1/b.bin"); body != "\x01\x02\x03" {
		t.Errorf("second file %q", body)
	}
}

func TestLifetime(t *testing.T) {
	f := filepath.Join(t.TempDir(), "a")
	os.WriteFile(f, []byte("a"), 0o644)
	s, err := Start([]string{f}, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("still serving after its lifetime")
	}
	if _, err := Start([]string{t.TempDir()}, 0); err == nil {
		t.Error("a folder was accepted")
	}
}

// The QR code reads back as the address (when zbarimg is installed).
func TestQRDecodes(t *testing.T) {
	zbar, err := exec.LookPath("zbarimg")
	if err != nil {
		t.Skip("no zbarimg")
	}
	text := "http://192.168.1.23:41234/0123456789abcdef0123456789abcdef/"
	img, err := QR(text, 6)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	p := filepath.Join(t.TempDir(), "q.png")
	os.WriteFile(p, buf.Bytes(), 0o644)
	out, err := exec.Command(zbar, "-q", "--raw", p).Output()
	if err != nil || strings.TrimSpace(string(out)) != text {
		t.Errorf("%q %v", out, err)
	}
}

func TestIsVirtual(t *testing.T) {
	for n, want := range map[string]bool{"docker0": true, "br-1a2b": true, "virbr0": true, "wg0": true, "tailscale0": true, "wlan0": false, "enp3s0": false, "eth0": false, "Wi-Fi": false} {
		if isVirtual(n) != want {
			t.Errorf("%s", n)
		}
	}
}
