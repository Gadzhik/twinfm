package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"twinfm/internal/ai"
	"twinfm/internal/vfs"
)

// TestLiveCompare puts one local model through TwinFM's AI tasks and
// scores each by what the code checks: TWINFM_LIVE_LOCAL=<url>
// TWINFM_LIVE_MODEL=<id> [TWINFM_LIVE_SEES=1]. The result line starts
// with "RESULT" (for a table of several models).
func TestLiveCompare(t *testing.T) {
	base, model := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_MODEL")
	if base == "" || model == "" {
		t.Skip("TWINFM_LIVE_LOCAL / TWINFM_LIVE_MODEL not set")
	}
	c := ai.NewLocal(ai.LocalConfig{URL: base, Model: model, Context: 16384})
	// TWINFM_LIVE_NOTHINK=1: ask a reasoning model to answer at once
	noThink := os.Getenv("TWINFM_LIVE_NOTHINK") != ""
	c.SetNoThinking(noThink)
	var thoughts atomic.Int32 // tasks in which the model still thought
	c.OnThinking = func() { thoughts.Add(1) }
	type res struct {
		name string
		ok   bool
		d    time.Duration
		info string
	}
	var rs []res
	run := func(name string, f func(ctx context.Context) (bool, string)) {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
		defer cancel()
		t0 := time.Now()
		ok, info := f(ctx)
		r := res{name, ok, time.Since(t0).Round(time.Second), info}
		rs = append(rs, r)
		t.Logf("%s ok=%v %v: %s", name, ok, r.d, info)
	}
	cyrillic := func(s string) bool {
		n := 0
		for _, r := range s {
			if unicode.Is(unicode.Cyrillic, r) {
				n++
			}
		}
		return n > len([]rune(s))/4
	}
	// load the model first, so that its loading is not counted
	run("load", func(ctx context.Context) (bool, string) {
		got, err := c.Ask(ctx, "Answer with one word.", []ai.Turn{{User: true, Text: "Say ok."}}, "low", nil)
		return err == nil, fmt.Sprint(strings.TrimSpace(got), err)
	})
	run("summary", func(ctx context.Context) (bool, string) {
		text := "# Garden planner\n\nA small web app to plan vegetable beds: draw beds on a grid, pick plants, and get watering reminders by e-mail. Runs with `npm start`; data is kept in SQLite. Licence: MIT."
		got, err := c.Ask(ctx, fmt.Sprintf(summaryPrompt, "Russian", todayISO()), []ai.Turn{{User: true, Text: "README.md:\n" + text}}, "low", nil)
		got = strings.TrimSpace(got)
		ok := err == nil && cyrillic(got) && len([]rune(got)) < 700 && !strings.Contains(got, "<think") &&
			(strings.Contains(strings.ToLower(got), "гряд") || strings.Contains(strings.ToLower(got), "огород") || strings.Contains(strings.ToLower(got), "сад"))
		return ok, fmt.Sprintf("%q %v", got, err)
	})
	run("command", func(ctx context.Context) (bool, string) {
		var out aiCommand
		req := "Operating system: linux\nShell: bash\nCurrent folder: /home/user/work\n\nTask: покажи 5 самых больших файлов в этой папке и подпапках\n\n" + textLang("покажи")
		err := c.AskJSON(ctx, aiCommandPrompt, []ai.Turn{{User: true, Text: req}}, "medium", aiCommandSchema, &out)
		cmd := out.Command
		ok := err == nil && cmd != "" && scriptSyntaxError(".sh", cmd) == "" && out.Risk == "read_only" &&
			(strings.Contains(cmd, "du ") || strings.Contains(cmd, "find ") || strings.Contains(cmd, "ls ")) && strings.Contains(cmd, "5") && cyrillic(out.Explanation)
		return ok, fmt.Sprintf("%q risk=%s %v", cmd, out.Risk, err)
	})
	run("script", func(ctx context.Context) (bool, string) {
		var s aiScript
		req := "Operating system: linux\nLanguage: Bash (.sh)\nCurrent folder: /home/user/work\n\nTask: найди все файлы .log старше 30 дней в этой папке и подпапках и покажи их список с размерами, ничего не удаляя\n\n" + textLang("найди")
		err := c.AskJSON(ctx, aiScriptPrompt, []ai.Turn{{User: true, Text: req}}, "high", aiScriptSchema, &s)
		syn := scriptSyntaxError(".sh", s.Script)
		ok := err == nil && s.Script != "" && syn == "" && s.Risk == "read_only" && strings.Contains(s.Script, "30") &&
			!strings.Contains(s.Script, "rm ") && !strings.Contains(s.Script, "-delete")
		return ok, fmt.Sprintf("risk=%s syntax=%q lines=%d %v", s.Risk, syn, strings.Count(s.Script, "\n"), err)
	})
	run("organize", func(ctx context.Context) (bool, string) {
		dir := t.TempDir()
		for _, n := range []string{"IMG_2023_beach.jpg", "IMG_2024_snow.jpg", "IMG_2024_cat.jpg", "report.docx", "setup.exe"} {
			put(t, filepath.Join(dir, n), []byte("x"))
		}
		listing, have, err := orgListing(vfs.NewLocal(), vfs.FromOS(dir))
		if err != nil {
			return false, err.Error()
		}
		var plan orgPlan
		err = c.AskJSON(ctx, orgPrompt, []ai.Turn{{User: true, Text: "Folder listing (path, size in bytes, modified):\n" + listing + "\nTask: разложи фотографии по папкам по году из имени, остальное не трогай\n\n" + textLang("разложи")}}, "high", orgSchema, &plan)
		if err != nil {
			return false, err.Error()
		}
		moved := map[string]string{}
		bad := 0
		for _, o := range checkPlan(plan.Operations, have, true) {
			if o.problem != "" {
				bad++
				continue
			}
			if o.Op == "move" {
				moved[o.From] = o.To
			}
			if o.Op != "mkdir" && o.Op != "move" || o.Op == "move" && !strings.HasPrefix(o.From, "IMG_") {
				bad++ // touched what it should not
			}
		}
		ok := strings.HasPrefix(moved["IMG_2023_beach.jpg"], "2023/") && strings.HasPrefix(moved["IMG_2024_snow.jpg"], "2024/") &&
			strings.HasPrefix(moved["IMG_2024_cat.jpg"], "2024/") && bad == 0
		return ok, fmt.Sprintf("moves %v, bad %d", moved, bad)
	})
	run("rename", func(ctx context.Context) (bool, string) {
		names := []string{"Holiday Photo 1.JPG", "Holiday Photo 2.JPG", "notes.txt"}
		var es []vfs.Entry
		for _, n := range names {
			es = append(es, vfs.Entry{Name: n, Size: 100, ModTime: time.Date(2024, 5, 1, 10, 0, 0, 0, time.Local)})
		}
		var out aiRename
		err := c.AskJSON(ctx, aiRenamePrompt, []ai.Turn{{User: true, Text: aiRenameMaterial(es, "фотографии: строчными буквами, пробелы заменить на дефисы; остальные не трогать")}}, "medium", aiRenameSchema, &out)
		got := applyAIRename(es, out)
		ok := err == nil && len(got) == 3 && got[0] == "holiday-photo-1.jpg" && got[1] == "holiday-photo-2.jpg" && got[2] == "notes.txt"
		return ok, fmt.Sprintf("%q %v", got, err)
	})
	if os.Getenv("TWINFM_LIVE_SEES") != "" {
		run("picture", func(ctx context.Context) (bool, string) {
			img := image.NewRGBA(image.Rect(0, 0, 256, 256))
			for y := 0; y < 256; y++ {
				for x := 0; x < 256; x++ {
					col := color.RGBA{255, 255, 255, 255}
					if x > 64 && x < 192 && y > 64 && y < 192 {
						col = color.RGBA{220, 0, 0, 255}
					}
					img.Set(x, y, col)
				}
			}
			var jb bytes.Buffer
			jpeg.Encode(&jb, img, nil)
			got, err := c.Ask(ctx, "Answer in one short sentence, in Russian.", []ai.Turn{{User: true, Text: "Что изображено на картинке: какая фигура и какого цвета?", Images: [][]byte{jb.Bytes()}}}, "low", nil)
			l := strings.ToLower(got)
			ok := err == nil && strings.Contains(l, "красн") && (strings.Contains(l, "квадрат") || strings.Contains(l, "прямоуг"))
			return ok, fmt.Sprintf("%q %v", strings.TrimSpace(got), err)
		})
	}
	var line strings.Builder
	passed, total := 0, time.Duration(0)
	for _, r := range rs[1:] {
		mark := "-"
		if r.ok {
			mark = "+"
			passed++
		}
		total += r.d
		fmt.Fprintf(&line, " %s%s %v", mark, r.name, r.d)
	}
	if noThink {
		model += fmt.Sprintf(" (no thinking asked; thought in %d answers)", thoughts.Load())
	}
	t.Logf("RESULT %s | %d/%d | load %v | tasks %v |%s", model, passed, len(rs)-1, rs[0].d, total, line.String())
}
