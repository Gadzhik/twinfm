package vt

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The shape of the File object's example in VirusTotal's documentation;
// the values are made up.
const sample = `{"data": {"attributes": {
  "first_submission_date": 1592141610, "last_analysis_date": 1592141900,
  "last_analysis_results": {
    "ALYac": {"category": "malicious", "engine_name": "ALYac", "engine_update": "20200614", "engine_version": "1.1.1.5", "method": "blacklist", "result": "Trojan.Test"},
    "Engine2": {"category": "undetected", "engine_name": "Engine2", "engine_update": "20200614", "engine_version": "1", "method": "blacklist", "result": null},
    "Engine3": {"category": "suspicious", "engine_name": "Engine3", "engine_update": "20200614", "engine_version": "1", "method": "blacklist", "result": "Heur.Test"}
  },
  "last_analysis_stats": {"confirmed-timeout": 0, "failure": 0, "harmless": 0, "malicious": 1, "suspicious": 1, "timeout": 0, "type-unsupported": 0, "undetected": 1},
  "meaningful_name": "sample.exe", "names": ["sample.exe", "x.bin"], "reputation": -12, "type_description": "Win32 EXE"},
  "id": "` + h + `", "links": {"self": "https://www.virustotal.com/ui/files/` + h + `"}, "type": "file"}}`

const h = "275a021bbfb6489e54d471899f7db9d1663fc695ec2fe2a2c4538aabf651fd0f"

func server(t *testing.T, gotKey *string) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*gotKey = r.Header.Get("x-apikey")
		switch r.URL.Path {
		case "/files/" + h:
			w.Write([]byte(sample))
		case "/files/" + "00000000000000000000000000000000":
			w.WriteHeader(404)
			w.Write([]byte(`{"error": {"code": "NotFoundError", "message": "File not found"}}`))
		case "/files/" + "11111111111111111111111111111111":
			w.WriteHeader(401)
			w.Write([]byte(`{"error": {"code": "WrongCredentialsError", "message": "Wrong API key"}}`))
		case "/files/" + "22222222222222222222222222222222":
			w.WriteHeader(429)
			w.Write([]byte(`{"error": {"code": "QuotaExceededError", "message": "Quota exceeded"}}`))
		default:
			w.WriteHeader(503)
			w.Write([]byte(`{"error": {"code": "TransientError", "message": "try later"}}`))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func TestFile(t *testing.T) {
	var key string
	s := server(t, &key)
	c := Client{Key: "test-key", Base: s.URL}
	r, err := c.File(context.Background(), " "+h+" ")
	if err != nil {
		t.Fatal(err)
	}
	if key != "test-key" {
		t.Errorf("key header %q", key)
	}
	if r.SHA256 != h || r.Name != "sample.exe" || r.Type != "Win32 EXE" || r.Malicious() != 1 || r.Suspicious() != 1 || r.Engines() != 3 || r.Reputation != -12 {
		t.Errorf("%+v", r)
	}
	if !r.FirstSeen.Equal(time.Date(2020, 6, 14, 13, 33, 30, 0, time.UTC)) {
		t.Errorf("first seen %v", r.FirstSeen)
	}
	if len(r.Detections) != 2 || r.Detections[0] != (Detection{"ALYac", "malicious", "Trojan.Test"}) || r.Detections[1].Engine != "Engine3" {
		t.Errorf("%+v", r.Detections)
	}
	for hash, want := range map[string]error{
		"00000000000000000000000000000000": ErrNotFound,
		"11111111111111111111111111111111": ErrBadKey,
		"22222222222222222222222222222222": ErrQuota,
	} {
		if _, err := c.File(context.Background(), hash); !errors.Is(err, want) {
			t.Errorf("%s: %v", hash, err)
		}
	}
	if _, err := c.File(context.Background(), "33333333333333333333333333333333"); err == nil || err.Error() != "VirusTotal: TransientError: try later" {
		t.Errorf("%v", err)
	}
	if _, err := c.File(context.Background(), "../etc"); err == nil {
		t.Error("a path taken for a hash")
	}
}
