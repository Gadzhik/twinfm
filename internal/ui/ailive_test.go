package ui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"twinfm/internal/ai"
	"twinfm/internal/vfs"
)

// TestLiveAIFeatures asks a real local model the questions of the script
// and organize features: TWINFM_LIVE_LOCAL=<url> TWINFM_LIVE_MODEL=<id>,
// TWINFM_LIVE_TIMEOUT for all of it (8m).
func TestLiveAIFeatures(t *testing.T) {
	base, model := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_MODEL")
	if base == "" {
		t.Skip("TWINFM_LIVE_LOCAL not set")
	}
	c := ai.NewLocal(ai.LocalConfig{URL: base, Model: model, Context: 16384})
	limit := 8 * time.Minute // TWINFM_LIVE_TIMEOUT (e.g. 30m) for a slow model on a computer without a graphics card
	if d, err := time.ParseDuration(os.Getenv("TWINFM_LIVE_TIMEOUT")); err == nil {
		limit = d
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()

	t0 := time.Now()
	var s aiScript
	req := "Operating system: Windows\nLanguage: PowerShell (.ps1)\nCurrent folder: C:\\work\n\nTask: list the 10 biggest files in this folder and its subfolders with their sizes in MB"
	if runtime.GOOS != "windows" {
		req = "Operating system: " + runtime.GOOS + "\nLanguage: Bash (.sh)\nCurrent folder: /home/user/work\n\nTask: list the 10 biggest files in this folder and its subfolders with their sizes in MB"
	}
	if err := c.AskJSON(ctx, aiScriptPrompt, []ai.Turn{{User: true, Text: req}}, "high", aiScriptSchema, &s); err != nil {
		t.Fatal(err)
	}
	t.Logf("script in %v: %s risk=%s\n%s\n%s", time.Since(t0).Round(time.Second), s.FileName, s.Risk, s.Script, s.Explanation)
	if s.Script == "" || s.FileName == "" {
		t.Error("empty script")
	}

	dir := t.TempDir()
	for _, n := range []string{"IMG_2023_beach.jpg", "IMG_2024_snow.jpg", "IMG_2024_cat.jpg", "report.docx", "setup.exe"} {
		put(t, filepath.Join(dir, n), []byte("x"))
	}
	old := time.Date(2023, 7, 1, 12, 0, 0, 0, time.Local)
	os.Chtimes(filepath.Join(dir, "IMG_2023_beach.jpg"), old, old)
	listing, have, err := orgListing(vfs.NewLocal(), vfs.FromOS(dir))
	if err != nil {
		t.Fatal(err)
	}
	t0 = time.Now()
	var plan orgPlan
	if err := c.AskJSON(ctx, orgPrompt, []ai.Turn{{User: true, Text: "Folder listing (path, size in bytes, modified):\n" + listing + "\nTask: разложи фотографии по папкам по году из имени\n\n" + textLang("разложи")}}, "high", orgSchema, &plan); err != nil {
		t.Fatal(err)
	}
	t.Logf("plan in %v: %s / %s", time.Since(t0).Round(time.Second), plan.Summary, plan.Note)
	good := 0
	for _, o := range checkPlan(plan.Operations, have, true) {
		t.Logf("  %s  %s", opLine(o), o.problem)
		if o.problem == "" {
			good++
		}
	}
	if good < 4 {
		t.Errorf("only %d usable operations", good)
	}

	// a picture: a red square on white
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			c := color.RGBA{255, 255, 255, 255}
			if x > 64 && x < 192 && y > 64 && y < 192 {
				c = color.RGBA{220, 0, 0, 255}
			}
			img.Set(x, y, c)
		}
	}
	var jb bytes.Buffer
	jpeg.Encode(&jb, img, nil)
	// a model that sees pictures may be another one: TWINFM_LIVE_VISION
	if vm := os.Getenv("TWINFM_LIVE_VISION"); vm != "" {
		c = ai.NewLocal(ai.LocalConfig{URL: base, Model: vm, Context: 16384})
	}
	t0 = time.Now()
	reply, err := c.Ask(ctx, "Answer in one short sentence.", []ai.Turn{{User: true, Text: "What shape and colour is in the picture?", Images: [][]byte{jb.Bytes()}}}, "low", nil)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "multimodal") {
		t.Logf("the model does not see pictures: %v", err)
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("picture in %v: %s", time.Since(t0).Round(time.Second), reply)
	if !strings.Contains(strings.ToLower(reply), "red") {
		t.Error("the picture was not seen")
	}
}
