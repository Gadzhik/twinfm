package osint

import (
	"context"
	"os"
	"testing"
)

// TestLiveLookup asks the real services: TWINFM_LIVE_OSINT=1.
func TestLiveLookup(t *testing.T) {
	if os.Getenv("TWINFM_LIVE_OSINT") == "" {
		t.Skip("TWINFM_LIVE_OSINT not set")
	}
	for _, c := range []struct {
		k Kind
		v string
	}{{KindDomain, "example.com"}, {KindIP, "1.1.1.1"}} {
		r := Lookup(context.Background(), c.k, c.v)
		t.Log("\n" + r.Markdown())
		for _, s := range r.Sections {
			if s.Err != "" && s.Title != "Reverse DNS" {
				t.Errorf("%s: %s", s.Title, s.Err)
			}
		}
	}
}
