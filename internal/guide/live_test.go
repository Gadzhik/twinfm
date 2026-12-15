package guide

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"twinfm/internal/ai"
	"twinfm/internal/media"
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

// TestLiveBuild builds a whole guide with a real model, as the dialog does:
// TWINFM_LIVE_REPO is a git repository (cloned) or a folder; its
// documentation and the web links of its README or table of contents.
// TWINFM_LIVE_OUT is where the guide goes (default: a temporary folder),
// TWINFM_LIVE_PDF=1 prints the PDFs too. Running it again goes on where
// it stopped.
func TestLiveBuild(t *testing.T) {
	srv, model, repo := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_MODEL"), os.Getenv("TWINFM_LIVE_REPO")
	if srv == "" || model == "" || repo == "" {
		t.Skip("set TWINFM_LIVE_LOCAL, TWINFM_LIVE_MODEL and TWINFM_LIVE_REPO")
	}
	out := os.Getenv("TWINFM_LIVE_OUT")
	if out == "" {
		out = t.TempDir()
	}
	ctx := context.Background()
	dir, web := repo, ""
	if IsRepo(repo) {
		dir = filepath.Join(out, "repo")
		if _, err := os.Stat(dir); err != nil {
			if err := Clone(ctx, repo, dir); err != nil {
				t.Fatal(err)
			}
		}
		web = repo
	}
	items, err := CollectFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	// TWINFM_LIVE_ALL=1: every link of every document is a chapter, and so
	// are the repository's other files
	if os.Getenv("TWINFM_LIVE_ALL") != "" {
		for i := range items {
			items[i].On = true
		}
		items = append(items, RepoFilesItem(dir))
	}
	for i, it := range items {
		t.Logf("%2d %v %s (%s)", i+1, it.On, it.Title, it.Source)
	}
	c := ai.NewLocal(ai.LocalConfig{URL: srv, Model: model, Context: 16384})
	c.SetTemperature(0)
	c.SetNoThinking(true)
	if w := os.Getenv("TWINFM_LIVE_WEB"); w != "" {
		web = w // a local clone of this repository
	}
	name := os.Getenv("TWINFM_LIVE_NAME")
	if name == "" {
		name = filepath.Base(strings.TrimSuffix(firstNonEmpty(web, repo), "/"))
	}
	opt := Options{Out: out, Name: name, Items: items, Model: model, RepoWeb: web, Budget: c.InputBudget()}
	if n, err := strconv.Atoi(os.Getenv("TWINFM_LIVE_PARALLEL")); err == nil {
		opt.Parallel = n
	}
	if os.Getenv("TWINFM_LIVE_PDF") != "" {
		opt.PDF = true
	}
	start := time.Now()
	last := ""
	deps := Deps{
		Ask: func(ctx context.Context, system, user string) (string, error) {
			return c.Ask(ai.WithMaxTokens(ctx, ReplyLimit(user)), system, []ai.Turn{{User: true, Text: user}}, "medium", nil)
		},
		AskJSON: func(ctx context.Context, system, user string, schema map[string]any, out any) error {
			return c.AskJSON(ai.WithMaxTokens(ctx, 4096), system, []ai.Turn{{User: true, Text: user}}, "medium", schema, out)
		},
		PDFText: func(p string) (string, error) {
			doc, err := media.OpenPDF(p)
			if err != nil {
				return "", err
			}
			defer doc.Close()
			var sb strings.Builder
			for i := 0; i < doc.Pages(); i++ {
				if t, err := doc.Text(i); err == nil {
					sb.WriteString(t + "\n\n")
				}
			}
			return sb.String(), nil
		},
		Progress: func(s string, done, total int) {
			if s != last {
				last = s
				t.Logf("%6s %d/%d %s", time.Since(start).Round(time.Second), done, total, s)
			}
		},
	}
	res, err := Build(ctx, opt, deps)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s in %s: %d files, %d pieces to check, %d chapters skipped", res.Dir, time.Since(start).Round(time.Second), len(res.Files), res.Problems, res.Skipped)
}

// TestLiveClone clones real repositories with the system's git, as a guide
// from a repository does: TWINFM_LIVE_CLONE=1, TWINFM_LIVE_REPO (default
// github.com/octocat/Hello-World, a few bytes) and its …/tree/test branch.
func TestLiveClone(t *testing.T) {
	if os.Getenv("TWINFM_LIVE_CLONE") == "" {
		t.Skip("TWINFM_LIVE_CLONE not set")
	}
	repo := os.Getenv("TWINFM_LIVE_REPO")
	if repo == "" {
		repo = "https://github.com/octocat/Hello-World"
	}
	addrs := []string{repo}
	if os.Getenv("TWINFM_LIVE_REPO") == "" {
		addrs = append(addrs, repo+"/tree/test")
	}
	for _, a := range addrs {
		if !IsRepo(a) {
			t.Fatalf("%s not taken for a repository", a)
		}
		dir := filepath.Join(t.TempDir(), "repo")
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		err := Clone(ctx, a, dir)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		items, err := CollectFolder(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".git", "shallow")); err != nil {
			t.Errorf("%s: not a shallow clone: %v", a, err)
		}
		t.Logf("%s: %s, %d chapters", a, time.Since(start).Round(time.Millisecond), len(items))
		for _, it := range items {
			t.Logf("  %s (%s)", it.Title, it.Rel)
		}
	}
}

// TestLiveFolder lists the chapters of real documentation folders, as a
// guide from a folder does: TWINFM_LIVE_FOLDER, folders split by the
// system's list separator (":" on Linux, ";" on Windows).
func TestLiveFolder(t *testing.T) {
	v := os.Getenv("TWINFM_LIVE_FOLDER")
	if v == "" {
		t.Skip("TWINFM_LIVE_FOLDER not set")
	}
	for _, dir := range filepath.SplitList(v) {
		items, err := CollectFolder(dir)
		if err != nil {
			t.Errorf("%s: %v", dir, err)
			continue
		}
		on := 0
		for _, it := range items {
			if it.On {
				on++
			}
		}
		t.Logf("%s: %d chapters, %d ticked", dir, len(items), on)
		for i, it := range items {
			if i == 12 {
				t.Logf("  …")
				break
			}
			t.Logf("  [%v] %s (%s)", it.On, it.Title, it.Source)
		}
	}
}
