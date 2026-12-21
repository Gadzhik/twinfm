package osint

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
)

// Accounts with a user name, asked of each site's own API, whose answer is
// yes or no: not as Sherlock and Maigret do, from a profile page that many
// sites show for any name. Each site's answer was checked on 2026-12-21
// with an existing name and a made-up one (TestAccountSitesLive). Sites
// that answer every name alike (PyPI) or refuse such requests (Reddit) are
// not here.

// AccountResult is one site's answer.
type AccountResult struct {
	Site    string
	Host    string // the profile's host, to match a program's list
	Profile string // the profile's address
	Exists  bool
	Err     string // not checked: why (Exists means nothing then)
	Note    string // what to know about the answer
}

type accountSite struct {
	name, profile, api string // profile and api: fmt with the name
	note               string
	lower              bool                                       // the API wants the name in lower case
	found              func(status int, body []byte) (bool, bool) // exists, answered; nil: 200 yes, 404 no
}

var accountSites = []accountSite{
	{name: "GitHub", profile: "https://github.com/%s", api: "https://api.github.com/users/%s"},
	{name: "GitLab", profile: "https://gitlab.com/%s", api: "https://gitlab.com/api/v4/users?username=%s",
		found: func(st int, b []byte) (bool, bool) {
			var list []json.RawMessage
			if st != 200 || json.Unmarshal(b, &list) != nil {
				return false, false
			}
			return len(list) > 0, true
		}},
	{name: "Codeberg", profile: "https://codeberg.org/%s", api: "https://codeberg.org/api/v1/users/%s"},
	{name: "Docker Hub", profile: "https://hub.docker.com/u/%s", api: "https://hub.docker.com/v2/users/%s/", lower: true},
	{name: "Keybase", profile: "https://keybase.io/%s", api: "https://keybase.io/_/api/1.0/user/lookup.json?fields=basics&usernames=%s",
		found: func(st int, b []byte) (bool, bool) {
			var r struct {
				Status struct{ Code int }
				Them   []json.RawMessage
			}
			if st != 200 || json.Unmarshal(b, &r) != nil || r.Status.Code != 0 || len(r.Them) != 1 {
				return false, false
			}
			return string(r.Them[0]) != "null", true
		}},
	{name: "Hacker News", profile: "https://news.ycombinator.com/user?id=%s", api: "https://hacker-news.firebaseio.com/v0/user/%s.json",
		note: "names there tell capitals from small letters",
		found: func(st int, b []byte) (bool, bool) {
			if st != 200 {
				return false, false
			}
			return string(bytes.TrimSpace(b)) != "null", true
		}},
	{name: "Lichess", profile: "https://lichess.org/@/%s", api: "https://lichess.org/api/user/%s"},
	{name: "Chess.com", profile: "https://www.chess.com/member/%s", api: "https://api.chess.com/pub/player/%s", lower: true},
	{name: "DEV", profile: "https://dev.to/%s", api: "https://dev.to/api/users/by_username?url=%s"},
	{name: "Mastodon (mastodon.social)", profile: "https://mastodon.social/@%s", api: "https://mastodon.social/.well-known/webfinger?resource=acct:%s@mastodon.social",
		note: "one server of the Fediverse: the name may be taken on others"},
	{name: "Bluesky (bsky.social)", profile: "https://bsky.app/profile/%s.bsky.social", api: "https://public.api.bsky.app/xrpc/com.atproto.identity.resolveHandle?handle=%s.bsky.social",
		note: "only handles under bsky.social; a person may use their own domain",
		found: func(st int, b []byte) (bool, bool) {
			switch {
			case st == 200:
				return true, true
			case st == 400 && bytes.Contains(b, []byte("Unable to resolve handle")):
				return false, true
			}
			return false, false
		}},
}

// AccountsBase, when set, takes every site's requests instead (tests):
// AccountsBase/<the site's host><its path>.
var AccountsBase = ""

// accountNameRe: the names these sites allow are within this; another name
// is not asked (it could not be a name there, and would be sent for nothing).
var accountNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// CheckAccounts asks every site at once whether it has an account with
// the name.
func CheckAccounts(ctx context.Context, name string) []AccountResult {
	name = strings.TrimPrefix(strings.TrimSpace(name), "@")
	out := make([]AccountResult, len(accountSites))
	if !accountNameRe.MatchString(name) {
		for i, s := range accountSites {
			out[i] = AccountResult{Site: s.name, Err: "not a name these sites allow"}
		}
		return out
	}
	var wg sync.WaitGroup
	for i, s := range accountSites {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = checkAccount(ctx, s, name)
		}()
	}
	wg.Wait()
	return out
}

func checkAccount(ctx context.Context, s accountSite, name string) AccountResult {
	n := name
	if s.lower {
		n = strings.ToLower(n)
	}
	r := AccountResult{Site: s.name, Profile: fmt.Sprintf(s.profile, n), Note: s.note}
	if u, err := url.Parse(r.Profile); err == nil {
		r.Host = strings.TrimPrefix(u.Host, "www.")
	}
	api := fmt.Sprintf(s.api, url.PathEscape(n))
	if AccountsBase != "" {
		api = AccountsBase + "/" + strings.TrimPrefix(api, "https://")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", api, nil)
	if err != nil {
		r.Err = err.Error()
		return r
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req) // redirects followed: Docker Hub sends an organisation's name to /orgs
	if err != nil {
		r.Err = err.Error()
		return r
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if s.found != nil {
		ok := false
		if r.Exists, ok = s.found(resp.StatusCode, body); !ok {
			r.Err = resp.Status
		}
		return r
	}
	switch resp.StatusCode {
	case 200:
		r.Exists = true
	case 404:
	default:
		r.Err = resp.Status // a limit (GitHub: 60 an hour), a refusal: not an answer
	}
	return r
}

// accountsSection is the lookup's section for a user name.
func accountsSection(ctx context.Context, name string) Section {
	sec := Section{Title: "Accounts with this name (each site's own answer)", Source: "each site's API, asked by TwinFM: an exact yes or no, unlike a profile page"}
	for _, r := range CheckAccounts(ctx, name) {
		sec.Lines = append(sec.Lines, r.line())
	}
	sec.Lines = append(sec.Lines, "An account with the name may belong to another person: the same name proves no link.")
	return sec
}

func (r AccountResult) line() string {
	var s string
	switch {
	case r.Err != "":
		s = fmt.Sprintf("%s: not checked (%s)", r.Site, r.Err)
	case r.Exists:
		s = fmt.Sprintf("%s: an account exists: %s", r.Site, r.Profile)
	default:
		s = fmt.Sprintf("%s: no account with this name", r.Site)
	}
	if r.Note != "" && r.Err == "" {
		s += " (" + r.Note + ")"
	}
	return s
}

var foundLineRe = regexp.MustCompile(`(?m)^\[\+\]\s*([^:\n]+):\s*(https?://\S+)`)

// CompareFound sets Sherlock's or Maigret's list ("[+] Site: link")
// against the sites' own answers, for the sites both have: a site the
// program reports where the site itself says there is no such account is
// its false positive.
func CompareFound(output string, rs []AccountResult) string {
	reported := map[string]string{}
	for _, m := range foundLineRe.FindAllStringSubmatch(output, -1) {
		if u, err := url.Parse(m[2]); err == nil {
			reported[strings.TrimPrefix(strings.ToLower(u.Host), "www.")] = strings.TrimSpace(m[1])
		}
	}
	var b strings.Builder
	for _, r := range rs {
		if r.Host == "" {
			continue
		}
		_, rep := reported[r.Host]
		var verdict string
		switch {
		case r.Err != "":
			verdict = "not checked (" + r.Err + ")"
		case rep && r.Exists:
			verdict = "reported, and the site confirms the account"
		case rep && !r.Exists:
			verdict = "reported, but the site says there is no such account: a false positive"
		case r.Exists:
			verdict = "not reported, but the site has an account with this name"
		default:
			verdict = "not reported, and the site has no such account"
		}
		fmt.Fprintf(&b, "- %s: %s\n", r.Site, verdict)
	}
	return b.String()
}
