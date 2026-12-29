package ui

import (
	"encoding/json"
	"image"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"twinfm/internal/ai/aitest"
)

func noisePNG(t *testing.T, p string, seed int64) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 120, 120))
	rand.New(rand.NewSource(seed)).Read(img.Pix)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	png.Encode(f, img)
	f.Close()
}

// Ctrl+Alt+I with a local model that sees pictures: each picture is sent
// once (small, as JPEG), the descriptions are kept, and words find them;
// opened again, nothing is sent. With Claude chosen, nothing is sent.
func TestPictureSearch(t *testing.T) {
	cache := t.TempDir()
	old := picCacheDir
	picCacheDir = func() string { return cache }
	defer func() { picCacheDir = old }()
	dir := t.TempDir()
	noisePNG(t, filepath.Join(dir, "IMG_1.png"), 1)
	noisePNG(t, filepath.Join(dir, "IMG_2.png"), 2)
	past := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(dir, "IMG_1.png"), past, past)

	var calls atomic.Int32
	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.LMStudio = true
	srv.Reply = func(aitest.Request) (string, string, int) {
		if calls.Add(1) == 1 { // the newest first: IMG_2
			return "Sunset over the sea with a small boat. Закат над морем, маленькая лодка.", "", 0
		}
		return "A grey cat sleeps on a red sofa. Серый кот спит на красном диване.", "", 0
	}
	a := duApp(t, dir)
	defer func() { aiName = "Claude" }()

	uiDoWait(func() { a.runAction("search_pictures") }) // Claude: refused, nothing sent
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "never leave the computer") })
	tapButton(t, a, "OK")
	if calls.Load() != 0 {
		t.Fatal("sent with Claude chosen")
	}

	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API()
	open := func() *picView {
		uiDoWait(func() { a.runAction("search_pictures") })
		var v *picView
		waitFor(t, func() bool {
			uiDoWait(func() {
				for _, p := range a.panels {
					if f := p.doc; f != nil && v == nil {
						v, _ = f.owner.(*picView)
					}
				}
			})
			busy := true
			if v != nil {
				uiDoWait(func() { busy = v.busy })
			}
			return v != nil && !busy
		})
		return v
	}
	v := open()
	if calls.Load() != 2 || v.ix.Len() != 2 {
		t.Fatal(calls.Load(), v.ix.Len())
	}
	reqs := srv.Requests()
	body, _ := json.Marshal(reqs[0].Body)
	if !strings.Contains(string(body), "image/jpeg") || !strings.Contains(string(body), "Describe this picture") {
		t.Fatal("not a small JPEG, or not the prompt:", string(body)[:300])
	}
	if !strings.Contains(picPromptFor("Russian"), "then the same in Russian") || strings.Contains(picPromptFor("English"), "twice") {
		t.Fatal("languages")
	}
	uiDoWait(func() { v.query.SetText("кот диван"); v.search() })
	var hits []string
	uiDoWait(func() {
		for _, h := range v.hits {
			hits = append(hits, h.Rel)
		}
	})
	if len(hits) != 1 || hits[0] != "IMG_1.png" {
		t.Fatal(hits)
	}
	uiDoWait(func() { v.frame.Close() })
	open()
	if calls.Load() != 2 {
		t.Fatal("described again:", calls.Load())
	}
}
