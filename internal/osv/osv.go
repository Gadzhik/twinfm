package osv

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Base is OSV.dev's API.
const Base = "https://api.osv.dev"

// Vuln is a known vulnerability of a pinned package.
type Vuln struct {
	ID       string
	Aliases  []string // CVE and other ids
	Summary  string
	Severity string // the database's own word (HIGH, MODERATE…), or a CVSS vector
	Fixed    []string
	Package  Package
	Link     string
}

// Client asks OSV.dev.
type Client struct {
	Base string // "": Base
	HTTP *http.Client
}

func (c Client) base() string {
	if c.Base == "" {
		return Base
	}
	return c.Base
}

func (c Client) http() *http.Client {
	if c.HTTP == nil {
		return &http.Client{Timeout: 60 * time.Second}
	}
	return c.HTTP
}

type query struct {
	Package struct {
		Name      string `json:"name"`
		Ecosystem string `json:"ecosystem"`
	} `json:"package"`
	Version   string `json:"version"`
	PageToken string `json:"page_token,omitempty"`
}

type batchResp struct {
	Results []struct {
		Vulns []struct {
			ID string `json:"id"`
		} `json:"vulns"`
		NextPageToken string `json:"next_page_token"`
	} `json:"results"`
}

func (c Client) post(ctx context.Context, path string, body any, out any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, out)
}

func (c Client) do(req *http.Request, out any) error {
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("OSV.dev: %s %s", resp.Status, strings.TrimSpace(string(data[:min(len(data), 300)])))
	}
	return json.Unmarshal(data, out)
}

const batchSize = 1000

// Check asks which of the packages have known vulnerabilities, then reads
// each one's details.
func (c Client) Check(ctx context.Context, pkgs []Package) ([]Vuln, error) {
	ids := make([][]string, len(pkgs))
	for start := 0; start < len(pkgs); start += batchSize {
		end := min(start+batchSize, len(pkgs))
		qs := make([]query, end-start)
		idx := make([]int, end-start) // query → package
		for i := range qs {
			p := pkgs[start+i]
			qs[i].Package.Name, qs[i].Package.Ecosystem, qs[i].Version = p.Name, p.Ecosystem, p.Version
			idx[i] = start + i
		}
		for len(qs) > 0 {
			var r batchResp
			if err := c.post(ctx, "/v1/querybatch", map[string]any{"queries": qs}, &r); err != nil {
				return nil, err
			}
			if len(r.Results) != len(qs) {
				return nil, fmt.Errorf("OSV.dev answered %d results for %d questions", len(r.Results), len(qs))
			}
			// the pages left: only the queries with a token are asked again
			var more []query
			var moreIdx []int
			for i, res := range r.Results {
				for _, v := range res.Vulns {
					ids[idx[i]] = append(ids[idx[i]], v.ID)
				}
				if res.NextPageToken != "" {
					q := qs[i]
					q.PageToken = res.NextPageToken
					more, moreIdx = append(more, q), append(moreIdx, idx[i])
				}
			}
			qs, idx = more, moreIdx
		}
	}
	// details, each id once
	need := map[string]bool{}
	for _, l := range ids {
		for _, id := range l {
			need[id] = true
		}
	}
	details := map[string]*record{}
	var mu sync.Mutex
	var firstErr error
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for id := range need {
		wg.Add(1)
		sem <- struct{}{}
		go func(id string) {
			defer wg.Done()
			defer func() { <-sem }()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base()+"/v1/vulns/"+url.PathEscape(id), nil)
			var rec record
			if err == nil {
				err = c.do(req, &rec)
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			details[id] = &rec
		}(id)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	var out []Vuln
	for i, l := range ids {
		for _, id := range l {
			out = append(out, details[id].vuln(pkgs[i]))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Package.Name != out[j].Package.Name {
			return out[i].Package.Name < out[j].Package.Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// record is the part of an OSV entry read here (the OSV schema).
type record struct {
	ID       string   `json:"id"`
	Summary  string   `json:"summary"`
	Details  string   `json:"details"`
	Aliases  []string `json:"aliases"`
	Severity []struct {
		Type  string `json:"type"`
		Score string `json:"score"`
	} `json:"severity"`
	Affected []struct {
		Package struct {
			Name      string `json:"name"`
			Ecosystem string `json:"ecosystem"`
		} `json:"package"`
		Ranges []struct {
			Events []map[string]string `json:"events"`
		} `json:"ranges"`
		EcosystemSpecific map[string]any `json:"ecosystem_specific"`
		DatabaseSpecific  map[string]any `json:"database_specific"`
	} `json:"affected"`
	DatabaseSpecific map[string]any `json:"database_specific"`
}

func (r *record) vuln(p Package) Vuln {
	v := Vuln{ID: r.ID, Aliases: r.Aliases, Summary: r.Summary, Package: p, Link: "https://osv.dev/vulnerability/" + url.PathEscape(r.ID)}
	if v.Summary == "" {
		v.Summary = strings.SplitN(strings.TrimSpace(r.Details), "\n", 2)[0]
	}
	word := func(m map[string]any) string {
		if s, ok := m["severity"].(string); ok {
			return strings.ToUpper(s)
		}
		return ""
	}
	v.Severity = word(r.DatabaseSpecific)
	seen := map[string]bool{}
	for _, a := range r.Affected {
		if a.Package.Ecosystem != p.Ecosystem || !strings.EqualFold(a.Package.Name, p.Name) {
			continue
		}
		if v.Severity == "" {
			if v.Severity = word(a.EcosystemSpecific); v.Severity == "" {
				v.Severity = word(a.DatabaseSpecific)
			}
		}
		for _, rg := range a.Ranges {
			for _, e := range rg.Events {
				if f := e["fixed"]; f != "" && !seen[f] {
					seen[f] = true
					v.Fixed = append(v.Fixed, f)
				}
			}
		}
	}
	if v.Severity == "" && len(r.Severity) > 0 {
		v.Severity = r.Severity[0].Score
	}
	return v
}
