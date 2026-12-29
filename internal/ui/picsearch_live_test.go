package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"twinfm/internal/ai"
	"twinfm/internal/photodesc"
)

// TestLivePictures describes the pictures of TWINFM_LIVE_PICS with the
// model TWINFM_LIVE_MODEL of the server TWINFM_LIVE_LOCAL, in Russian too,
// and logs the words and the time each took.
func TestLivePictures(t *testing.T) {
	dir, model, url := os.Getenv("TWINFM_LIVE_PICS"), os.Getenv("TWINFM_LIVE_MODEL"), os.Getenv("TWINFM_LIVE_LOCAL")
	if dir == "" || model == "" || url == "" {
		t.Skip("set TWINFM_LIVE_PICS, TWINFM_LIVE_MODEL and TWINFM_LIVE_LOCAL")
	}
	c := ai.NewLocal(ai.LocalConfig{URL: url, Model: model})
	c.SetNoThinking(true)
	ix := photodesc.Open(t.TempDir(), dir)
	todo, _, _ := ix.Pending()
	for _, rel := range todo {
		start := time.Now()
		full := filepath.Join(dir, rel)
		text, err := describePicture(context.Background(), c, full, picPromptFor("Russian"))
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		st, _ := os.Stat(full)
		ix.Set(rel, photodesc.Desc{Size: st.Size(), Mod: st.ModTime(), Model: model, Text: text})
		t.Logf("%s (%s):\n%s\n", rel, time.Since(start).Round(100*time.Millisecond), text)
	}
	for _, q := range []string{"кот", "волны", "цветы луг", "автомобиль", "космос звёзды", "облака", "глаз", "машина ночью"} {
		hits, all := ix.Search(q, "")
		var names []string
		for _, h := range hits {
			names = append(names, h.Rel)
		}
		t.Logf("%q all=%v: %v", q, all, names)
	}
}
