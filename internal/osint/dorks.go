package osint

import (
	"fmt"
	"net/url"
	"strings"
)

// Dork is a ready search-engine query for a target.
type Dork struct {
	Label string // what it finds
	Query string
	// Simple: plain words, quotes and at most one site:, which Bing,
	// DuckDuckGo and Yandex read as Google does; the others are for Google
	// (filetype:, inurl:, intitle:, ext:, intext:, OR)
	Simple bool
}

// Engines a dork can be opened in, the first one taking every operator.
var Engines = []struct{ Name, Base string }{
	{"Google", "https://www.google.com/search?q="},
	{"Bing", "https://www.bing.com/search?q="},
	{"DuckDuckGo", "https://duckduckgo.com/?q="},
	{"Yandex", "https://yandex.com/search/?text="},
}

// SearchURL is the engine's results page for q.
func SearchURL(base, q string) string { return base + url.QueryEscape(q) }

const pastes = `(site:pastebin.com OR site:github.com OR site:gitlab.com OR site:trello.com)`

// Dorks are the queries worth running for a target. For a domain they
// look for what its owner may not mean to show (documents, listings,
// admin pages, forgotten files): for your own sites and ones you may test.
func Dorks(k Kind, target string) []Dork {
	q := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, "") + `"` }
	t := target
	switch k {
	case KindDomain:
		return []Dork{
			{"Pages of the site in the index", "site:" + t, true},
			{"Subdomains in the index", fmt.Sprintf("site:*.%s -site:www.%s", t, t), false},
			{"Documents (PDF, Word, Excel, PowerPoint)", fmt.Sprintf("site:%s (filetype:pdf OR filetype:doc OR filetype:docx OR filetype:xls OR filetype:xlsx OR filetype:ppt OR filetype:pptx)", t), false},
			{"Open folder listings", fmt.Sprintf(`site:%s intitle:"index of"`, t), false},
			{"Login and admin pages", fmt.Sprintf("site:%s (inurl:login OR inurl:admin OR inurl:signin OR inurl:wp-admin OR inurl:dashboard)", t), false},
			{"Configuration, backup, log and database files", fmt.Sprintf("site:%s (ext:env OR ext:sql OR ext:log OR ext:bak OR ext:conf OR ext:ini OR ext:old OR ext:backup)", t), false},
			{"Error messages that show the inside", fmt.Sprintf(`site:%s (intext:"Fatal error" OR intext:"SQL syntax" OR intext:"Stack trace" OR intext:"Warning: mysql")`, t), false},
			{"Mentions on paste sites and code hosts", q(t) + " " + pastes, false},
			{"Mentions on other sites", fmt.Sprintf("%s -site:%s", q(t), t), true},
		}
	case KindIP:
		return []Dork{
			{"Mentions of the address", q(t), true},
			{"On paste sites and code hosts (leaked configurations, logs)", q(t) + " " + pastes, false},
		}
	case KindEmail:
		return []Dork{
			{"Where the address is published", q(t), true},
			{"On paste sites and code hosts", q(t) + " " + pastes, false},
			{"In documents", q(t) + " (filetype:pdf OR filetype:doc OR filetype:docx OR filetype:xls OR filetype:xlsx)", false},
		}
	case KindUsername:
		return []Dork{
			{"Pages with the user name", q(t), true},
			{"Profile pages with it in the address", "inurl:" + t, false},
			{"On forums and code hosts", q(t) + " (site:reddit.com OR site:github.com OR site:gitlab.com OR site:stackoverflow.com OR site:habr.com)", false},
			{"On social networks", q(t) + " (site:vk.com OR site:x.com OR site:instagram.com OR site:tiktok.com OR site:youtube.com OR site:facebook.com OR site:linkedin.com)", false},
			{"Mentions in Telegram channels and their web copies", q("@"+t) + " (site:t.me OR site:tgstat.ru OR site:telemetr.io)", false},
		}
	case KindPhone:
		if e := E164(t); e != "" {
			forms := phoneForms(t)
			return []Dork{
				{"Where the number is published (companies, ads), in all its formats", strings.Join(forms, " OR "), len(forms) == 1},
				{"In documents", "(" + strings.Join(forms, " OR ") + ") (filetype:pdf OR filetype:doc OR filetype:docx OR filetype:xls OR filetype:xlsx)", false},
			}
		}
	case KindHash, KindFile:
		if !hashRe.MatchString(t) { // a file not hashed yet, or its path
			return nil
		}
		return []Dork{{"Mentions of the hash (malware reports, forums)", q(t), true}}
	case KindCrypto:
		return []Dork{
			{"Mentions of the address", q(t), true},
			{"Scam reports and forum posts", q(t) + " (site:bitcointalk.org OR site:reddit.com OR site:chainabuse.com)", false},
		}
	}
	return nil
}

// phoneForms are a number's ways of writing, quoted.
func phoneForms(s string) []string {
	n, err := parsePhone(s)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range []string{
		formatPhone(n, "e164"), formatPhone(n, "intl"), formatPhone(n, "national"),
		strings.TrimPrefix(formatPhone(n, "e164"), "+"),
	} {
		if f != "" && !seen[f] {
			seen[f] = true
			out = append(out, `"`+f+`"`)
		}
	}
	return out
}
