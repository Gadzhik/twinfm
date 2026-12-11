package guide

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// Doc is a downloaded document.
type Doc struct {
	URL  string // the address after redirects
	Kind string // "html", "md", "pdf", "text"
	Body []byte
}

// MaxDoc is the most read of one document.
const MaxDoc = 20 << 20

// UserAgent goes with every request (no personal data).
const UserAgent = "TwinFM guide builder (+https://github.com/Gadzhik/twinfm)"

// NewHTTP makes the client used for documents.
func NewHTTP() *http.Client {
	return &http.Client{Timeout: 90 * time.Second}
}

// RawURL turns a page that shows a file in a repository into the file
// itself (GitHub's blob pages, GitLab's and Codeberg's too).
func RawURL(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch strings.TrimPrefix(u.Host, "www.") {
	case "github.com":
		if len(parts) > 4 && parts[2] == "blob" && isTextDoc(u.Path) {
			return "https://raw.githubusercontent.com/" + parts[0] + "/" + parts[1] + "/" + strings.Join(parts[3:], "/")
		}
	case "gitlab.com", "codeberg.org":
		for i, p := range parts {
			if p == "blob" && i > 0 && i+1 < len(parts) && isTextDoc(u.Path) {
				parts[i] = "raw"
				u.Path = "/" + strings.Join(parts, "/")
				u.RawQuery = ""
				return u.String()
			}
		}
	}
	return s
}

func isTextDoc(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".md", ".markdown", ".mdx", ".rst", ".txt", ".adoc", ".asciidoc":
		return true
	}
	return false
}

// Fetch downloads a document and tells what kind it is.
func Fetch(ctx context.Context, hc *http.Client, addr string) (Doc, error) {
	// a GitHub repository's page is its README in the site's frame (files,
	// stars, branches): the README itself is the article
	if d, ok := githubReadme(ctx, hc, addr); ok {
		return d, nil
	}
	return fetch(ctx, hc, addr)
}

// githubAPI is GitHub's API, a variable for tests.
var githubAPI = "https://api.github.com"

// githubReadme fetches the README of a repository page
// (github.com/owner/repo, or …/tree/branch/folder).
func githubReadme(ctx context.Context, hc *http.Client, addr string) (Doc, bool) {
	u, err := url.Parse(addr)
	if err != nil || strings.TrimPrefix(u.Host, "www.") != "github.com" {
		return Doc{}, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	api := ""
	switch {
	case len(parts) == 2:
		api = githubAPI + "/repos/" + parts[0] + "/" + parts[1] + "/readme"
	case len(parts) >= 4 && parts[2] == "tree":
		api = githubAPI + "/repos/" + parts[0] + "/" + parts[1] + "/readme/" + strings.Join(parts[4:], "/") + "?ref=" + url.QueryEscape(parts[3])
	default:
		return Doc{}, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	if err != nil {
		return Doc{}, false
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := hc.Do(req)
	if err != nil {
		return Doc{}, false
	}
	defer resp.Body.Close()
	var info struct {
		DownloadURL string `json:"download_url"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info) != nil || info.DownloadURL == "" {
		return Doc{}, false
	}
	d, err := fetch(ctx, hc, info.DownloadURL)
	if err != nil || len(bytes.TrimSpace(d.Body)) == 0 {
		return Doc{}, false
	}
	return d, true
}

func fetch(ctx context.Context, hc *http.Client, addr string) (Doc, error) {
	addr = RawURL(addr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return Doc{}, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "text/html,text/markdown,text/plain,application/pdf;q=0.9,*/*;q=0.5")
	var resp *http.Response
	// a site that says "too many requests" is asked again after a pause
	for try := 0; ; try++ {
		resp, err = hc.Do(req)
		if err != nil {
			return Doc{}, err
		}
		if resp.StatusCode != http.StatusTooManyRequests || try == 3 {
			break
		}
		resp.Body.Close()
		wait := time.Duration(5<<try) * time.Second
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 && s <= 120 {
			wait = time.Duration(s) * time.Second
		}
		select {
		case <-ctx.Done():
			return Doc{}, ctx.Err()
		case <-time.After(wait):
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Doc{}, fmt.Errorf("%s: %s", addr, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxDoc+1))
	if err != nil {
		return Doc{}, err
	}
	if len(body) > MaxDoc {
		return Doc{}, fmt.Errorf("%s: larger than %d MB", addr, MaxDoc>>20)
	}
	d := Doc{URL: resp.Request.URL.String(), Body: body}
	d.Kind = kindOf(resp.Header.Get("Content-Type"), resp.Request.URL.Path, body)
	return d, nil
}

func kindOf(ctype, p string, body []byte) string {
	mt, _, _ := mime.ParseMediaType(ctype)
	ext := strings.ToLower(path.Ext(p))
	switch {
	case mt == "application/pdf" || ext == ".pdf" || strings.HasPrefix(string(body[:min(len(body), 5)]), "%PDF-"):
		return "pdf"
	case mt == "text/markdown" || mt == "text/x-markdown" || ext == ".md" || ext == ".markdown" || ext == ".mdx":
		return "md"
	case mt == "text/html" || mt == "application/xhtml+xml":
		return "html"
	case strings.HasPrefix(mt, "text/"):
		if ext == ".rst" || ext == ".txt" || ext == ".adoc" {
			return "text"
		}
		if looksHTML(body) {
			return "html"
		}
		return "text"
	}
	if looksHTML(body) {
		return "html"
	}
	return "text"
}

func looksHTML(b []byte) bool {
	s := strings.ToLower(strings.TrimSpace(string(b[:min(len(b), 512)])))
	return strings.HasPrefix(s, "<!doctype html") || strings.HasPrefix(s, "<html") || strings.Contains(s, "<head")
}

// FetchFile downloads a picture or another file to keep next to the guide.
func FetchFile(ctx context.Context, hc *http.Client, addr string, limit int64) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%s: %s", addr, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(b)) > limit {
		return nil, "", fmt.Errorf("%s: too large", addr)
	}
	return b, resp.Header.Get("Content-Type"), nil
}
