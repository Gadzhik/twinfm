package kev

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// The shape of the real feed (catalogVersion 2026.12.18), two entries.
const feed = `{"title":"CISA Catalog of Known Exploited Vulnerabilities","catalogVersion":"2026.12.18","dateReleased":"2026-12-18T19:46:51.5617Z","count":2,
"vulnerabilities":[
{"cveID":"CVE-2021-44228","vendorProject":"Apache","product":"Log4j2","vulnerabilityName":"Apache Log4j2 Remote Code Execution Vulnerability","dateAdded":"2021-12-10","shortDescription":"…","requiredAction":"Apply updates per vendor instructions.","dueDate":"2021-12-24","knownRansomwareCampaignUse":"Known","notes":"","cwes":["CWE-20"]},
{"cveID":"CVE-2099-0001","vendorProject":"Example","product":"Widget","vulnerabilityName":"Made-up entry","dateAdded":"2099-01-01","shortDescription":"","requiredAction":"","dueDate":"2099-01-15","knownRansomwareCampaignUse":"Unknown","notes":"","cwes":[]}]}`

func TestFetch(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte(feed))
	}))
	defer srv.Close()
	cache := filepath.Join(t.TempDir(), "kev.json")
	c, err := Fetch(context.Background(), srv.URL, cache)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := c.Lookup("GHSA-jfh8-c2jp-5v3q", "cve-2021-44228")
	if !ok || e.Product != "Log4j2" || e.Ransomware != "Known" || e.Added != "2021-12-10" {
		t.Errorf("%+v %v", e, ok)
	}
	if _, ok := c.Lookup("CVE-2000-0001"); ok {
		t.Error("found an unlisted CVE")
	}
	// a second call within a day uses the cache
	if _, err := Fetch(context.Background(), srv.URL, cache); err != nil || hits.Load() != 1 {
		t.Errorf("%v, %d requests", err, hits.Load())
	}
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(cache, old, old)
	Fetch(context.Background(), srv.URL, cache)
	if hits.Load() != 2 {
		t.Errorf("a stale cache was used: %d", hits.Load())
	}
	if _, err := Parse([]byte(`{"a":1}`)); err == nil {
		t.Error("parsed something else")
	}
}
