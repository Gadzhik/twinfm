package osint

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

// fakeSites answers as the sites did for an existing name ("real") and a
// made-up one, on 2026-12-21.
type fakeSites struct{ asked []string }

func (f *fakeSites) RoundTrip(r *http.Request) (*http.Response, error) {
	f.asked = append(f.asked, r.URL.String())
	u := r.URL.String()
	real := strings.Contains(u, "real")
	st, body := 404, `{"message":"Not Found"}`
	switch {
	case strings.Contains(u, "gitlab.com"):
		st, body = 200, "[]"
		if real {
			body = `[{"id":1,"username":"real"}]`
		}
	case strings.Contains(u, "keybase.io"):
		st, body = 200, `{"status":{"code":0,"name":"OK"},"them":[null]}`
		if real {
			body = `{"status":{"code":0,"name":"OK"},"them":[{"id":"x"}]}`
		}
	case strings.Contains(u, "firebaseio.com"):
		st, body = 200, "null"
		if real {
			body = `{"id":"real"}`
		}
	case strings.Contains(u, "bsky.app"):
		st, body = 400, `{"error":"InvalidRequest","message":"Unable to resolve handle"}`
		if real {
			st, body = 200, `{"did":"did:plc:x"}`
		}
	case strings.Contains(u, "api.github.com") && strings.Contains(u, "limited"):
		st, body = 403, `{"message":"API rate limit exceeded"}`
	case real:
		st, body = 200, `{"login":"real"}`
	}
	return &http.Response{StatusCode: st, Status: http.StatusText(st), Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
}

func withFakeSites(t *testing.T) *fakeSites {
	f := &fakeSites{}
	old := client
	client = &http.Client{Transport: f}
	t.Cleanup(func() { client = old })
	return f
}

func TestCheckAccounts(t *testing.T) {
	withFakeSites(t)
	for _, r := range CheckAccounts(context.Background(), "@real") {
		if !r.Exists || r.Err != "" {
			t.Errorf("%s: %+v", r.Site, r)
		}
	}
	for _, r := range CheckAccounts(context.Background(), "nobody") {
		if r.Exists || r.Err != "" {
			t.Errorf("%s: %+v", r.Site, r)
		}
	}
	// a limit is no answer
	rs := CheckAccounts(context.Background(), "limited")
	if rs[0].Site != "GitHub" || rs[0].Err == "" || rs[0].Exists {
		t.Errorf("GitHub limited: %+v", rs[0])
	}
	// a name no site allows is not sent
	f := withFakeSites(t)
	for _, r := range CheckAccounts(context.Background(), "a b/../x") {
		if r.Err == "" {
			t.Errorf("%s asked", r.Site)
		}
	}
	if len(f.asked) != 0 {
		t.Errorf("asked %v", f.asked)
	}
}

func TestCompareFound(t *testing.T) {
	withFakeSites(t)
	rs := CheckAccounts(context.Background(), "nobody")
	rs[0].Exists = true // GitHub has it
	out := "[*] Checking username nobody on:\n\n[+] GitHub: https://github.com/nobody\n[+] Lichess: https://lichess.org/@/nobody\n[+] TikTok: https://www.tiktok.com/@nobody\n"
	got := CompareFound(out, rs)
	for _, want := range []string{"- GitHub: reported, and the site confirms the account", "- Lichess: reported, but the site says there is no such account: a false positive", "- Codeberg: not reported, and the site has no such account"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
}

// TestAccountSitesLive asks the real sites for their own accounts and a
// made-up name: TWINFM_LIVE_ACCOUNTS=1. Each site must say yes and no.
func TestAccountSitesLive(t *testing.T) {
	if os.Getenv("TWINFM_LIVE_ACCOUNTS") == "" {
		t.Skip("TWINFM_LIVE_ACCOUNTS not set")
	}
	own := map[string]string{"GitHub": "github", "GitLab": "gitlab-bot", "Codeberg": "forgejo", "Docker Hub": "library", "Keybase": "chris", "Hacker News": "pg",
		"Lichess": "lichess", "Chess.com": "hikaru", "DEV": "ben", "Mastodon (mastodon.social)": "Gargron", "Bluesky (bsky.social)": "jay"}
	for _, s := range accountSites {
		yes := checkAccount(context.Background(), s, own[s.name])
		no := checkAccount(context.Background(), s, "zq9x7vk2tq8m3p")
		t.Logf("%-28s %s: %v %s | made-up: %v %s", s.name, own[s.name], yes.Exists, yes.Err, no.Exists, no.Err)
		if !yes.Exists || yes.Err != "" || no.Exists || no.Err != "" {
			t.Errorf("%s does not tell yes from no", s.name)
		}
	}
}
