package knowledge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAndPick(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, Readme, "# How this folder works\nsherlock maigret")
	write(t, dir, "osint-rules.md", "---\nuse: rules\nfor: osint\n---\nAlways give the source of each fact.\n")
	write(t, dir, "rename-rules.md", "---\nuse: rules\nfor: rename\n---\nUse dashes, not spaces.\n")
	write(t, dir, "tools.md", "---\nfor: osint\n---\n# Tools\n\n## Sherlock\nSherlock reports TikTok for any name.\n\n## Exiftool\nexiftool reads the GPS position of a photo.\n\n```\n# not a heading\n```\n")
	write(t, dir, "all.md", "Номер телефона: страна и оператор берутся из плана нумерации.\n")
	write(t, dir, "big.md", strings.Repeat("x", MaxFile+1))
	write(t, dir, "notes.txt", "sherlock")
	chunks, notes := Load(dir)
	if len(notes) != 1 || !strings.Contains(notes[0], "big.md") {
		t.Fatalf("notes %q", notes)
	}
	var srcs []string
	for _, c := range chunks {
		srcs = append(srcs, c.Source)
	}
	want := "all.md|osint-rules.md|rename-rules.md|tools.md § Tools|tools.md § Tools › Sherlock|tools.md § Tools › Exiftool"
	if strings.Join(srcs, "|") != want {
		t.Fatalf("sources\n%s\nwant\n%s", strings.Join(srcs, "|"), want)
	}
	if !strings.Contains(chunks[5].Text, "# not a heading") {
		t.Error("a code block's # cut the section")
	}

	p := Pick(context.Background(), chunks, []string{"osint", "username"}, "Is the Sherlock list for this user name right?", nil)
	if got := strings.Join(p.Sources(), "|"); got != "osint-rules.md|tools.md § Tools › Sherlock" {
		t.Errorf("picked %s", got)
	}
	pr := p.Prompt()
	if !strings.Contains(pr, "Always give the source") || strings.Contains(pr, "dashes") || strings.Contains(pr, "plan") {
		t.Errorf("prompt:\n%s", pr)
	}
	// Russian words meet their other forms; a file for every work goes to rename too
	p = Pick(context.Background(), chunks, []string{"rename"}, "чей это номер? оператора", nil)
	if got := strings.Join(p.Sources(), "|"); got != "rename-rules.md|all.md" {
		t.Errorf("picked %s", got)
	}
	// nothing for the work: nothing added
	if pr := Pick(context.Background(), nil, []string{"osint"}, "x", nil).Prompt(); pr != "" {
		t.Errorf("empty prompt %q", pr)
	}
}

func TestMeaning(t *testing.T) {
	chunks := []Chunk{{Source: "a", Text: "cats and dogs"}, {Source: "b", Text: "weather today"}, {Source: "c", Text: "photo location"}}
	calls := 0
	emb := &Embedder{Model: "m", QueryPre: "q: ", Embed: func(_ context.Context, ts []string) ([][]float32, error) {
		calls++
		out := make([][]float32, len(ts))
		for i, s := range ts {
			switch {
			case strings.Contains(s, "photo"), strings.HasPrefix(s, "q: "):
				out[i] = []float32{1, 0}
			default:
				out[i] = []float32{0, 1}
			}
		}
		return out, nil
	}}
	// no word in common, the meaning finds "c" first
	p := Pick(context.Background(), chunks, nil, "where was the picture taken", emb)
	if p.ByMeans != "words and meaning" || len(p.Refs) == 0 || p.Refs[0].Source != "c" {
		t.Fatalf("picked %v by %s", p.Sources(), p.ByMeans)
	}
	// the pieces' vectors are kept: only the question goes again
	n := 0
	emb2 := *emb
	emb2.Embed = func(ctx context.Context, ts []string) ([][]float32, error) { n = len(ts); return emb.Embed(ctx, ts) }
	Pick(context.Background(), chunks, nil, "again", &emb2)
	if n != 1 {
		t.Errorf("%d texts embedded again", n)
	}
	// a failing model: words alone, and why
	bad := &Embedder{Model: "x", Embed: func(context.Context, []string) ([][]float32, error) { return nil, errors.New("down") }}
	p = Pick(context.Background(), chunks, nil, "photo", bad)
	if p.ByMeans != "words" || p.Err == nil || len(p.Refs) != 1 || p.Refs[0].Source != "c" {
		t.Errorf("fallback: %v %s %v", p.Sources(), p.ByMeans, p.Err)
	}
}

func TestBudgets(t *testing.T) {
	var chunks []Chunk
	for i := 0; i < 3; i++ {
		chunks = append(chunks, Chunk{Source: "r", Text: strings.Repeat("a", RulesBudget/2), Rules: true})
	}
	for i := 0; i < 10; i++ {
		chunks = append(chunks, Chunk{Source: "x", Text: "word " + strings.Repeat("b", 900)})
	}
	p := Pick(context.Background(), chunks, nil, "word", nil)
	if len(p.Rules) != 2 || p.Left != 1 || len(p.Refs) != MaxRefs {
		t.Errorf("%d rules, %d left, %d refs", len(p.Rules), p.Left, len(p.Refs))
	}
	long := strings.Repeat("слово ", 600)
	for _, s := range split(long, ChunkSize) {
		if n := len([]rune(s)); n > ChunkSize {
			t.Errorf("piece of %d", n)
		}
	}
}
