package guide

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/ai"
)

// TestLiveTranslate translates the start of a real article with a real
// local model: TWINFM_LIVE_LOCAL (server), TWINFM_LIVE_MODEL, and
// TWINFM_LIVE_URL (an article; default the Go tutorial). It logs the time
// and the checks, and writes the result to TWINFM_LIVE_OUT if set.
func TestLiveTranslate(t *testing.T) {
	srv, model := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_MODEL")
	if srv == "" || model == "" {
		t.Skip("set TWINFM_LIVE_LOCAL and TWINFM_LIVE_MODEL")
	}
	addr := os.Getenv("TWINFM_LIVE_URL")
	if addr == "" {
		addr = "https://go.dev/doc/tutorial/getting-started"
	}
	ctx := context.Background()
	var d Doc
	var err error
	if b, e := os.ReadFile(addr); e == nil {
		d = Doc{URL: addr, Kind: "md", Body: b}
	} else {
		d, err = Fetch(ctx, NewHTTP(), addr)
	}
	if err != nil {
		t.Fatal(err)
	}
	md := string(d.Body)
	if d.Kind == "html" {
		u, _ := url.Parse(d.URL)
		p, err := ExtractHTML(d.Body, u)
		if err != nil {
			t.Fatal(err)
		}
		md = p.Markdown
	}
	c := ai.NewLocal(ai.LocalConfig{URL: srv, Model: model, Context: 16384})
	c.SetTemperature(0)
	c.SetNoThinking(os.Getenv("TWINFM_LIVE_THINK") == "")
	tr := &Translator{Ask: func(ctx context.Context, system, user string) (string, error) {
		c.SetMaxTokens(ReplyLimit(user))
		return c.Ask(ctx, system, []ai.Turn{{User: true, Text: user}}, "medium", nil)
	}}
	from := Lang(md)
	to := "ru"
	if from == "ru" {
		to = "en"
	}
	prot := Protect(md)
	pieces := Pieces(prot.Text, 2400)
	n := len(pieces)
	if lim := os.Getenv("TWINFM_LIVE_PIECES"); lim != "" {
		var k int
		for _, ch := range lim {
			k = k*10 + int(ch-'0')
		}
		n = min(n, k)
	}
	var out []string
	start := time.Now()
	bad := 0
	for i := 0; i < n; i++ {
		t0 := time.Now()
		prev := ""
		if i > 0 {
			prev = tail(out[i-1], 600)
		}
		s, probs, err := tr.Piece(ctx, pieces[i], from, to, prev)
		if err != nil {
			t.Fatal(err)
		}
		if len(probs) > 0 {
			bad++
		}
		t.Logf("piece %d/%d: %d chars in %s, problems %v", i+1, n, len([]rune(pieces[i])), time.Since(t0).Round(time.Second), probs)
		out = append(out, s)
	}
	res, lost := prot.Restore(strings.Join(out, "\n\n"))
	t.Logf("model %s: %d pieces in %s, %d with problems, %d tokens lost", model, n, time.Since(start).Round(time.Second), bad, len(lost))
	if o := os.Getenv("TWINFM_LIVE_OUT"); o != "" {
		_ = os.MkdirAll(o, 0o755)
		name := Slug(model, 40)
		_ = os.WriteFile(filepath.Join(o, "source.md"), []byte(srcText(prot, pieces[:n])), 0o644)
		_ = os.WriteFile(filepath.Join(o, name+"."+to+".md"), []byte(res), 0o644)
	}
}

func srcText(p Protected, pieces []string) string {
	s, _ := p.Restore(strings.Join(pieces, "\n\n"))
	return s
}
