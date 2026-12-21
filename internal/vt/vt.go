// Package vt asks VirusTotal (API v3) what it knows of a file, by its
// hash only: the file itself is never sent. Field names follow the File
// object documented at virustotal.readme.io/reference/files.
package vt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Base is the API's address.
const Base = "https://www.virustotal.com/api/v3"

// GUI is the page of a file on VirusTotal's site.
func GUI(sha256 string) string {
	return "https://www.virustotal.com/gui/file/" + url.PathEscape(sha256)
}

var (
	ErrNotFound = errors.New("VirusTotal has never seen this file (that alone says nothing: a new or private file is unknown too)")
	ErrBadKey   = errors.New("VirusTotal refused the API key")
	ErrQuota    = errors.New("the API key's quota (per minute, day or month) is used up")
)

// Detection is one engine that flagged the file.
type Detection struct {
	Engine   string
	Category string // malicious, suspicious
	Result   string // the name it gives the threat
}

// Report is what VirusTotal says.
type Report struct {
	SHA256     string
	Name       string // the most telling of its names
	Names      []string
	Type       string
	Stats      map[string]int // malicious, suspicious, undetected, harmless, timeout…
	Detections []Detection
	Analyzed   time.Time
	FirstSeen  time.Time
	Reputation int
}

// Malicious and the like are counts of the last analysis.
func (r *Report) Malicious() int  { return r.Stats["malicious"] }
func (r *Report) Suspicious() int { return r.Stats["suspicious"] }

// Engines is how many engines gave an answer about the file (not the
// ones that timed out, failed or do not read its type).
func (r *Report) Engines() int {
	return r.Stats["malicious"] + r.Stats["suspicious"] + r.Stats["undetected"] + r.Stats["harmless"]
}

// Client calls the API.
type Client struct {
	Key  string
	Base string // "": Base
	HTTP *http.Client
}

type fileResp struct {
	Data struct {
		ID         string `json:"id"`
		Attributes struct {
			MeaningfulName      string         `json:"meaningful_name"`
			Names               []string       `json:"names"`
			TypeDescription     string         `json:"type_description"`
			LastAnalysisDate    int64          `json:"last_analysis_date"`
			FirstSubmissionDate int64          `json:"first_submission_date"`
			Reputation          int            `json:"reputation"`
			LastAnalysisStats   map[string]int `json:"last_analysis_stats"`
			LastAnalysisResults map[string]struct {
				Category   string  `json:"category"`
				EngineName string  `json:"engine_name"`
				Result     *string `json:"result"`
			} `json:"last_analysis_results"`
		} `json:"attributes"`
	} `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func unix(s int64) time.Time {
	if s <= 0 {
		return time.Time{}
	}
	return time.Unix(s, 0).UTC()
}

// File looks a hash (SHA-256, SHA-1 or MD5) up.
func (c Client) File(ctx context.Context, hash string) (*Report, error) {
	hash = strings.ToLower(strings.TrimSpace(hash))
	for _, r := range hash {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return nil, errors.New("not a hash")
		}
	}
	base := c.Base
	if base == "" {
		base = Base
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/files/"+hash, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-apikey", c.Key)
	req.Header.Set("Accept", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	var fr fileResp
	jerr := json.Unmarshal(body, &fr)
	code := ""
	if fr.Error != nil {
		code = fr.Error.Code
	}
	switch {
	case resp.StatusCode == http.StatusNotFound || code == "NotFoundError":
		return nil, ErrNotFound
	case resp.StatusCode == http.StatusUnauthorized || code == "WrongCredentialsError" || code == "AuthenticationRequiredError":
		return nil, ErrBadKey
	case resp.StatusCode == http.StatusTooManyRequests || code == "QuotaExceededError" || code == "TooManyRequestsError":
		return nil, ErrQuota
	case resp.StatusCode != http.StatusOK:
		msg := resp.Status
		if fr.Error != nil {
			msg = fr.Error.Code + ": " + fr.Error.Message
		}
		return nil, fmt.Errorf("VirusTotal: %s", msg)
	case jerr != nil:
		return nil, fmt.Errorf("VirusTotal's answer could not be read: %w", jerr)
	}
	a := fr.Data.Attributes
	r := &Report{SHA256: fr.Data.ID, Name: a.MeaningfulName, Names: a.Names, Type: a.TypeDescription,
		Stats: a.LastAnalysisStats, Analyzed: unix(a.LastAnalysisDate), FirstSeen: unix(a.FirstSubmissionDate), Reputation: a.Reputation}
	if r.Stats == nil {
		r.Stats = map[string]int{}
	}
	for key, e := range a.LastAnalysisResults {
		if e.Category != "malicious" && e.Category != "suspicious" {
			continue
		}
		name := e.EngineName
		if name == "" {
			name = key
		}
		d := Detection{Engine: name, Category: e.Category}
		if e.Result != nil {
			d.Result = *e.Result
		}
		r.Detections = append(r.Detections, d)
	}
	sort.Slice(r.Detections, func(i, j int) bool {
		if r.Detections[i].Category != r.Detections[j].Category {
			return r.Detections[i].Category == "malicious"
		}
		return strings.ToLower(r.Detections[i].Engine) < strings.ToLower(r.Detections[j].Engine)
	})
	return r, nil
}
