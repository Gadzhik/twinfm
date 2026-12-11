package semindex

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/ai"
	"twinfm/internal/ai/aitest"
)

func fakeEmbed(calls *int) Embedder {
	return func(_ context.Context, texts []string) ([][]float32, error) {
		*calls += len(texts)
		out := make([][]float32, len(texts))
		for i, t := range texts {
			out[i] = aitest.Vector(t)
		}
		return out, nil
	}
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIndex(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "notes", "zzz.txt"), "zzz zzz buzz fizz jazz")
	write(t, filepath.Join(root, "aaa.md"), "a banana and an apple")
	write(t, filepath.Join(root, "node_modules", "x.txt"), "zzzzzz")
	write(t, filepath.Join(root, "photo.jpg"), "\xff\xd8binary")
	// a docx: its text is read
	zf, _ := os.Create(filepath.Join(root, "letter.docx"))
	zw := zip.NewWriter(zf)
	w, _ := zw.Create("word/document.xml")
	w.Write([]byte(`<w:document><w:p><w:r><w:t>quick quiz</w:t></w:r></w:p></w:document>`))
	zw.Close()
	zf.Close()

	calls := 0
	ix := Open(cache, root, "m")
	if err := ix.Update(context.Background(), fakeEmbed(&calls), nil, "", nil); err != nil {
		t.Fatal(err)
	}
	if len(ix.Files) != 4 || ix.Files["node_modules/x.txt"] != nil {
		t.Fatalf("files %v", ix)
	}
	if len(ix.Files["photo.jpg"].Chunks) != 1 { // its name
		t.Error("photo")
	}
	hits := ix.Search(aitest.Vector("zzz"), 3)
	if hits[0].Rel != "notes/zzz.txt" || !strings.Contains(hits[0].Snippet, "buzz") {
		t.Fatalf("hits %+v", hits)
	}
	if hits := ix.Search(aitest.Vector("quiz quick"), 1); hits[0].Rel != "letter.docx" {
		t.Errorf("docx %+v", hits)
	}

	// kept on disk; only what changed is embedded again
	before := calls
	ix2 := Open(cache, root, "m")
	if len(ix2.Files) != 4 {
		t.Fatalf("reloaded %d", len(ix2.Files))
	}
	later := time.Now().Add(time.Minute)
	write(t, filepath.Join(root, "aaa.md"), "kiwi kiwi")
	os.Chtimes(filepath.Join(root, "aaa.md"), later, later)
	os.Remove(filepath.Join(root, "photo.jpg"))
	if err := ix2.Update(context.Background(), fakeEmbed(&calls), nil, "", nil); err != nil {
		t.Fatal(err)
	}
	if calls-before != 1 || ix2.Files["photo.jpg"] != nil {
		t.Errorf("%d embedded again; photo %v", calls-before, ix2.Files["photo.jpg"])
	}
	// another model: another index
	if len(Open(cache, root, "other").Files) != 0 {
		t.Error("model mixed up")
	}
}

func TestChunks(t *testing.T) {
	c := Chunks("a/b.txt", strings.Repeat("я", ChunkSize*2+5))
	if len(c) != 3 || !strings.HasPrefix(c[2], "File: a/b.txt\n") {
		t.Fatalf("%d chunks", len(c))
	}
	if c := Chunks("x.bin", " "); len(c) != 1 || c[0] != "File: x.bin\n" {
		t.Errorf("%q", c)
	}
	if d, q := Prefixes("text-embedding-nomic-embed-text-v1.5"); d != "search_document: " || q != "search_query: " {
		t.Error("prefixes")
	}
}

// TestLive runs with a real embedding model: TWINFM_LIVE_LOCAL=<url>
// TWINFM_LIVE_EMBED=<model>.
func TestLive(t *testing.T) {
	base, model := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_EMBED")
	if base == "" || model == "" {
		t.Skip("TWINFM_LIVE_LOCAL / TWINFM_LIVE_EMBED not set")
	}
	root := t.TempDir()
	write(t, filepath.Join(root, "договор.txt"), "Договор аренды квартиры. Арендатор обязуется вносить плату до 5 числа каждого месяца.")
	write(t, filepath.Join(root, "trip.md"), "Our summer holiday in Italy: beaches, pasta and the Colosseum in Rome.")
	write(t, filepath.Join(root, "build.go"), "package main\n// compiles the project and runs the unit tests\nfunc main() {}")
	c := ai.NewLocal(ai.LocalConfig{URL: base, Model: model})
	doc, q := Prefixes(model)
	ix := Open(t.TempDir(), root, model)
	if err := ix.Update(context.Background(), c.Embed, nil, doc, nil); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{"оплата аренды жилья": "договор.txt", "vacation by the sea": "trip.md", "how to run tests": "build.go"} {
		v, err := c.Embed(context.Background(), []string{q + query})
		if err != nil {
			t.Fatal(err)
		}
		hits := ix.Search(v[0], 3)
		t.Logf("%q → %s %.2f, %s %.2f", query, hits[0].Rel, hits[0].Score, hits[1].Rel, hits[1].Score)
		if hits[0].Rel != want {
			t.Errorf("%q: %s, want %s", query, hits[0].Rel, want)
		}
	}
}
