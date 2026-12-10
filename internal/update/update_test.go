package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.2.0", "v0.1.0", true},
		{"v0.1.0", "v0.1.0", false},
		{"v0.1.0", "v0.2.0", false},
		{"v1.0", "v0.9.9", true},
		{"v0.1.1", "v0.1.0-3-gabc", true},
		{"v0.1.0", "v0.1.0-3-gabc", false},
		{"v0.1.0", "dev", true},
		{"dev", "v0.1.0", false},
		{"v0.10.0", "v0.9.0", true},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestLatest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v0.3.0","name":"TwinFM 0.3.0","html_url":"https://example.com/r"}`))
	}))
	defer srv.Close()
	old := API
	API = srv.URL
	defer func() { API = old }()
	r, err := Latest(context.Background())
	if err != nil || r.Tag != "v0.3.0" || r.URL != "https://example.com/r" {
		t.Fatal(r, err)
	}
}
