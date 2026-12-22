// Package kev reads CISA's catalog of Known Exploited Vulnerabilities:
// the CVEs attackers are seen using, the ones to fix first.
package kev

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// URL is the catalog's JSON feed.
const URL = "https://www.cisa.gov/sites/default/files/feeds/known_exploited_vulnerabilities.json"

// Entry is one exploited vulnerability.
type Entry struct {
	CVE        string `json:"cveID"`
	Vendor     string `json:"vendorProject"`
	Product    string `json:"product"`
	Name       string `json:"vulnerabilityName"`
	Added      string `json:"dateAdded"`
	Due        string `json:"dueDate"`
	Ransomware string `json:"knownRansomwareCampaignUse"` // Known, Unknown
	Action     string `json:"requiredAction"`
}

// Catalog is the list.
type Catalog struct {
	Version  string  `json:"catalogVersion"`
	Released string  `json:"dateReleased"`
	Entries  []Entry `json:"vulnerabilities"`
	by       map[string]Entry
}

// Parse reads the feed.
func Parse(data []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	if len(c.Entries) == 0 || c.Version == "" {
		return nil, errors.New("not CISA's KEV catalog")
	}
	c.by = map[string]Entry{}
	for _, e := range c.Entries {
		c.by[strings.ToUpper(e.CVE)] = e
	}
	return &c, nil
}

// Lookup finds the first of ids (CVE-… and others) in the catalog.
func (c *Catalog) Lookup(ids ...string) (Entry, bool) {
	for _, id := range ids {
		if e, ok := c.by[strings.ToUpper(id)]; ok {
			return e, true
		}
	}
	return Entry{}, false
}

// Fetch gives the catalog, from cache when it is younger than a day.
func Fetch(ctx context.Context, url, cache string) (*Catalog, error) {
	if cache != "" {
		if fi, err := os.Stat(cache); err == nil && time.Since(fi.ModTime()) < 24*time.Hour {
			if b, err := os.ReadFile(cache); err == nil {
				if c, err := Parse(b); err == nil {
					return c, nil
				}
			}
		}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	cl := &http.Client{Timeout: 60 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("cisa.gov: %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	c, err := Parse(b)
	if err != nil {
		return nil, err
	}
	if cache != "" {
		os.MkdirAll(filepath.Dir(cache), 0o755)
		tmp := cache + ".tmp"
		if os.WriteFile(tmp, b, 0o644) == nil {
			os.Rename(tmp, cache)
		}
	}
	return c, nil
}
