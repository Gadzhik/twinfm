package localsend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func node(t *testing.T, alias string, http bool, ask func(Offer) (string, bool)) (*Node, chan []string) {
	t.Helper()
	got := make(chan []string, 4)
	n, err := Start(Config{Alias: alias, Port: freePort(t), HTTP: http, Bind: "127.0.0.1", NoMulticast: true, Ask: ask,
		CertFile: filepath.Join(t.TempDir(), alias+".pem"),
		Received: func(o Offer, saved []string, err error) {
			if err == nil {
				got <- saved
			} else {
				got <- nil
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)
	return n, got
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func put(t *testing.T, p, s string) {
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSendReceive(t *testing.T) {
	for _, plain := range []bool{false, true} {
		inbox := t.TempDir()
		var asked atomic.Int32
		recv, got := node(t, "phone", plain, func(o Offer) (string, bool) {
			asked.Add(1)
			if o.From.Alias != "pc" || len(o.Files) != 2 || o.Size() != 9 {
				t.Errorf("%+v", o)
			}
			return inbox, true
		})
		send, _ := node(t, "pc", plain, nil)
		proto := "https"
		if plain {
			proto = "http"
		}
		d, err := send.registerAt(context.Background(), "127.0.0.1", recv.Port(), proto)
		if err != nil {
			t.Fatal(err)
		}
		if d.Alias != "phone" || d.Fingerprint != recv.Fingerprint() {
			t.Fatal(d.Info, recv.Fingerprint())
		}
		if len(recv.Devices()) != 1 || recv.Devices()[0].Alias != "pc" {
			t.Fatal("the receiver did not learn about the sender", recv.Devices())
		}
		src := t.TempDir()
		a, b := filepath.Join(src, "a.txt"), filepath.Join(src, "photo.jpg")
		put(t, a, "hello")
		put(t, b, "jpeg")
		mt := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
		os.Chtimes(a, mt, mt)
		put(t, filepath.Join(inbox, "a.txt"), "taken") // never overwritten
		var last int64
		if err := send.Send(context.Background(), d, items(t, a, b), "", func(done, total int64) { last = done }); err != nil {
			t.Fatal(plain, err)
		}
		saved := <-got
		if len(saved) != 2 || last != 9 || asked.Load() != 1 {
			t.Fatal(saved, last)
		}
		if g, _ := os.ReadFile(filepath.Join(inbox, "a.txt")); string(g) != "taken" {
			t.Fatal("overwritten")
		}
		if g, _ := os.ReadFile(filepath.Join(inbox, "a (2).txt")); string(g) != "hello" {
			t.Fatal(string(g))
		}
		if fi, _ := os.Stat(filepath.Join(inbox, "a (2).txt")); !fi.ModTime().Equal(mt) {
			t.Fatal("time", fi.ModTime())
		}
		es, _ := os.ReadDir(inbox)
		if len(es) != 3 {
			t.Fatal("left behind", es)
		}
	}
}

func TestDeclineAndPinning(t *testing.T) {
	recv, _ := node(t, "phone", false, func(Offer) (string, bool) { return "", false })
	send, _ := node(t, "pc", false, nil)
	d, err := send.registerAt(context.Background(), "127.0.0.1", recv.Port(), "https")
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "x.txt")
	put(t, f, "x")
	if err := send.Send(context.Background(), d, items(t, f), "", nil); !errors.Is(err, ErrRejected) {
		t.Fatal(err)
	}
	// another device at that address: its certificate is not the one announced
	// (always another one: "00…" was the same one when it began so, 1 in 256)
	other := "00"
	if strings.HasPrefix(d.Fingerprint, other) {
		other = "ff"
	}
	d.Fingerprint = other + d.Fingerprint[2:]
	if err := send.Send(context.Background(), d, items(t, f), "", nil); !errors.Is(err, ErrWrongKey) {
		t.Fatal(err)
	}
	// the certificate stays between starts
	file := filepath.Join(t.TempDir(), "c.pem")
	c1, _ := loadCert(file)
	c2, _ := loadCert(file)
	if Fingerprint(c1.Certificate[0]) != Fingerprint(c2.Certificate[0]) || len(Fingerprint(c1.Certificate[0])) != 64 {
		t.Fatal("not kept")
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatal("key readable by others")
	}
}

func TestReceiverChecks(t *testing.T) {
	inbox := t.TempDir()
	hold := make(chan struct{})
	recv, got := node(t, "phone", true, func(Offer) (string, bool) { <-hold; return inbox, true })
	base := "http://127.0.0.1:" + strconv.Itoa(recv.Port()) + apiBase
	sum := "0000000000000000000000000000000000000000000000000000000000000000"
	body := `{"info":{"alias":"x","version":"2.2","deviceModel":null,"deviceType":"mobile","fingerprint":"F","port":1,"protocol":"http","download":false},
	"files":{"f1":{"id":"f1","fileName":"../../evil/..\\x.txt","size":3,"fileType":"text/plain","sha256":null,"preview":null},
	"f2":{"id":"f2","fileName":"sum.txt","size":2,"fileType":"text/plain","sha256":"` + sum + `"}}}`
	type res struct {
		code int
		b    string
	}
	first := make(chan res, 1)
	go func() {
		r, err := http.Post(base+"/prepare-upload", "application/json", bytes.NewBufferString(body))
		if err != nil {
			first <- res{}
			return
		}
		var buf bytes.Buffer
		buf.ReadFrom(r.Body)
		r.Body.Close()
		first <- res{r.StatusCode, buf.String()}
	}()
	time.Sleep(200 * time.Millisecond)
	close(hold)
	r1 := <-first
	if r1.code != 200 {
		t.Fatal(r1)
	}
	// a second sender while the first is on
	r, _ := http.Post(base+"/prepare-upload", "application/json", bytes.NewBufferString(body))
	if r.StatusCode != 409 {
		t.Fatal("second", r.StatusCode)
	}
	r.Body.Close()
	var pr prepareResp
	jsonDecode(t, r1.b, &pr)
	post := func(q, data string) int {
		r, err := http.Post(base+"/upload?"+q, "application/octet-stream", bytes.NewBufferString(data))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if c := post("sessionId="+pr.SessionID+"&fileId=f1&token=wrong", "abc"); c != 403 {
		t.Fatal("wrong token", c)
	}
	if c := post("sessionId="+pr.SessionID+"&fileId=f2&token="+pr.Files["f2"], "ok"); c != 422 {
		t.Fatal("checksum", c)
	}
	if c := post("sessionId="+pr.SessionID+"&fileId=f1&token="+pr.Files["f1"], "abcdef"); c != 500 {
		t.Fatal("longer than said", c)
	}
	if c := post("sessionId="+pr.SessionID+"&fileId=f1&token="+pr.Files["f1"], "abc"); c != 200 {
		t.Fatal("upload", c)
	}
	// the name stays inside the inbox
	if b, err := os.ReadFile(filepath.Join(inbox, "evil", "x.txt")); err != nil || string(b) != "abc" {
		ms, _ := filepath.Glob(filepath.Join(inbox, "*", "*"))
		t.Fatal("saved as", ms, err)
	}
	// cancel ends it, with what came
	http.Post(base+"/cancel?sessionId="+pr.SessionID, "", nil)
	if saved := <-got; saved != nil {
		t.Fatal(saved)
	}
	es, _ := os.ReadDir(inbox)
	for _, e := range es {
		if e.Name()[0] == '.' {
			t.Fatal("part file left", e.Name())
		}
	}
}

func TestSafeRel(t *testing.T) {
	for in, want := range map[string]string{
		"../../etc/passwd": filepath.Join("etc", "passwd"),
		`C:\Windows\x.dll`: filepath.Join("C_", "Windows", "x.dll"),
		"folder/sub/a.txt": filepath.Join("folder", "sub", "a.txt"),
		"con.txt":          "_con.txt",
		"..":               "file",
		"a<b>.txt":         "a_b_.txt",
	} {
		if got := safeRel(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestScanAndNeighbours(t *testing.T) {
	recv, _ := node(t, "phone", false, nil)
	send, _ := node(t, "pc", false, nil)
	if n := send.Scan(context.Background(), []string{"127.0.0.1"}, recv.Port()); n != 1 || len(send.Devices()) != 1 {
		t.Fatal(n, send.Devices())
	}
	ns := Neighbours([]string{"192.168.1.20"})
	if len(ns) != 253 || ns[0] != "192.168.1.1" {
		t.Fatal(len(ns), ns[0])
	}
}

func jsonDecode(t *testing.T, s string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), v); err != nil {
		t.Fatal(err, s)
	}
}

func items(t *testing.T, paths ...string) []Item {
	t.Helper()
	it, err := Items(paths)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func TestFolderItems(t *testing.T) {
	d := t.TempDir()
	put(t, filepath.Join(d, "Trip", "a.jpg"), "a")
	put(t, filepath.Join(d, "Trip", "day 2", "b.jpg"), "b")
	os.Symlink("/etc/passwd", filepath.Join(d, "Trip", "link"))
	it := items(t, filepath.Join(d, "Trip"))
	if len(it) != 2 || it[0].Name != "Trip/a.jpg" || it[1].Name != "Trip/day 2/b.jpg" {
		t.Fatal(it)
	}
	inbox := t.TempDir()
	recv, got := node(t, "phone", false, func(Offer) (string, bool) { return inbox, true })
	send, _ := node(t, "pc", false, nil)
	dev, err := send.registerAt(context.Background(), "127.0.0.1", recv.Port(), "https")
	if err != nil {
		t.Fatal(err)
	}
	if err := send.Send(context.Background(), dev, it, "", nil); err != nil {
		t.Fatal(err)
	}
	<-got
	if b, _ := os.ReadFile(filepath.Join(inbox, "Trip", "day 2", "b.jpg")); string(b) != "b" {
		t.Fatal("folder not kept")
	}
}
