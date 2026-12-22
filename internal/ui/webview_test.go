package ui

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/config"
)

// Nothing shared: the active folder is offered (read only); a phone
// opens the link, is allowed here, sees the files; Stop ends it.
func TestWebAccess(t *testing.T) {
	webBind = "127.0.0.1"
	old := shareAddresses
	shareAddresses = func() []string { return []string{"127.0.0.1"} }
	defer func() { webBind = "127.0.0.1"; shareAddresses = old }()

	dir := t.TempDir()
	put(t, filepath.Join(dir, "holiday.txt"), []byte("sea"))
	a := duApp(t, dir)
	defer uiDoWait(a.webStop)
	uiDoWait(func() { a.setActive(a.panels[0]); a.runAction("web_access") })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "No folder is shared yet") })
	tapButton(t, a, "Share")
	waitFor(t, func() bool { return a.web != nil })
	if len(a.cfg.Peers.Shares) != 1 || !a.cfg.Peers.Shares[0].ReadOnly {
		t.Fatalf("%+v", a.cfg.Peers.Shares)
	}
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "Point the phone's camera") })
	var link string
	uiDoWait(func() { link = a.web.URL("127.0.0.1") })

	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	get := func(u string) string {
		r, err := c.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return string(b)
	}
	req, _ := http.NewRequest("GET", link, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/131.0 Mobile Safari/537.36")
	r, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "Chrome on Android") })
	tapButton(t, a, "Allow")
	base := link[:strings.Index(link, "/t/")]
	name := a.cfg.Peers.Shares[0].Name
	if body := get(base + "/f/" + name); !strings.Contains(body, "holiday.txt") {
		t.Fatal(body)
	}
	if body := get(base + "/f/" + name + "/holiday.txt"); body != "sea" {
		t.Fatal(body)
	}
	// a share made in Other computers shows at once
	other := t.TempDir()
	uiDoWait(func() {
		a.cfg.Peers.Shares = append(a.cfg.Peers.Shares, config.PeerShare{Name: "music", Path: other})
		a.peerSync()
	})
	if body := get(base + "/"); !strings.Contains(body, "music") {
		t.Fatal("a new share is not seen")
	}
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "allowed") })
	tapButton(t, a, "Stop")
	waitFor(t, func() bool { return a.web == nil })
	if _, err := c.Get(base + "/"); err == nil {
		t.Fatal("still serving")
	}
}

func TestAgentName(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1": "Safari on iPhone",
		"Mozilla/5.0 (Linux; Android 14; SM-S918B) AppleWebKit/537.36 SamsungBrowser/26.0 Chrome/122.0 Mobile Safari/537.36":  "Samsung Internet on Android",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131.0 Safari/537.36 Edg/131.0":                   "Edge on Windows",
		"Mozilla/5.0 (Android 14; Mobile; rv:133.0) Gecko/133.0 Firefox/133.0":                                                "Firefox on Android",
		"curl/8": "a browser",
	} {
		if got := agentName(ua); got != want {
			t.Errorf("%q", got)
		}
	}
}
