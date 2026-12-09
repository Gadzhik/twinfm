package ui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"twinfm/internal/config"
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// The Fyne test driver runs "UI thread" code at once on the calling
// goroutine, so the app's background loaders would touch widgets in
// parallel. Serialize them with a lock that the goroutine holding it may
// take again (code run on the UI thread may itself call uiDo).
var (
	testUIMu    sync.Mutex
	testUIOwner atomic.Int64
)

func goroutineID() int64 {
	var buf [64]byte
	s := string(buf[:runtime.Stack(buf[:], false)]) // "goroutine 123 [..."
	s = strings.TrimPrefix(s, "goroutine ")
	id, _ := strconv.ParseInt(s[:strings.IndexByte(s, ' ')], 10, 64)
	return id
}

func init() {
	uiDo = func(f func()) {
		id := goroutineID()
		if testUIOwner.Load() == id {
			f()
			return
		}
		testUIMu.Lock()
		testUIOwner.Store(id)
		defer func() { testUIOwner.Store(0); testUIMu.Unlock() }()
		f()
	}
	uiDoWait = uiDo
}

func TestJobQueue(t *testing.T) {
	fa := test.NewTempApp(t)
	src, dst := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("aaa"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(src)}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dst)}}}
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show(); a.panels[0].focus() })
	l := a.panels[0]
	waitLoaded(t, l)

	gate := make(chan struct{})
	var order []string
	block := func(name string, wait bool) func(ctx context.Context, pr *ops.Progress) error {
		return func(ctx context.Context, pr *ops.Progress) error {
			uiDoWait(func() { order = append(order, name+" start") })
			if wait {
				select {
				case <-gate:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			uiDoWait(func() { order = append(order, name+" end") })
			return nil
		}
	}
	state := func(i int) jobState {
		var s jobState
		uiDoWait(func() { s = a.jobs.list[i].state })
		return s
	}
	uiDoWait(func() {
		a.queueJob("one", block("one", true), nil)
		a.queueJob("two", block("two", false), nil)
		a.queueJob("three", block("three", false), nil)
	})
	waitFor(t, func() bool { return state(0) == jobRunning })
	if state(1) != jobQueued || state(2) != jobQueued {
		t.Fatal("queued jobs started together")
	}
	// reorder: three before two; cancel nothing yet
	uiDoWait(func() { a.jobs.move(a.jobs.list[2], -1) })
	var names []string
	uiDoWait(func() {
		for _, j := range a.jobs.list {
			names = append(names, j.title)
		}
	})
	if names[1] != "three" {
		t.Fatalf("order %v", names)
	}
	// indicator shows the counts
	var ind string
	uiDoWait(func() { a.jobs.refresh(); ind = a.jobs.indicator.Text })
	if ind != "1 running, 2 queued · 0%" {
		t.Fatalf("indicator %q", ind)
	}
	// Ctrl+J opens the list in the other panel
	uiDoWait(func() { a.toggleJobs() })
	if a.panels[1].doc == nil || a.jobs.view == nil {
		t.Fatal("jobs view not shown")
	}
	close(gate)
	waitFor(t, func() bool {
		r, q := 0, 0
		uiDoWait(func() { r, q = a.jobs.activeCount() })
		return r+q == 0
	})
	want := []string{"one start", "one end", "three start", "three end", "two start", "two end"}
	for i, w := range want {
		if i >= len(order) || order[i] != w {
			t.Fatalf("order %v", order)
		}
	}
	uiDoWait(func() { a.jobs.clearFinished() })
	if len(a.jobs.list) != 0 {
		t.Fatal("finished jobs not cleared")
	}
	key(a, fyne.KeyEscape) // closes the list (it has the focus)
	if a.jobs.view != nil {
		t.Fatal("Esc did not close the list")
	}

	// F5 → F2 queues a real copy
	uiDoWait(func() { l.focus() })
	waitLoaded(t, l)
	uiDoWait(func() {
		for i, it := range l.tab().items {
			if it.Name == "a.txt" {
				l.setCursor(i)
			}
		}
	})
	key(a, fyne.KeyF5)
	key(a, fyne.KeyF2)
	waitFor(t, func() bool {
		b, err := os.ReadFile(filepath.Join(dst, "a.txt"))
		return err == nil && string(b) == "aaa"
	})
	var queued bool
	uiDoWait(func() { queued = len(a.jobs.list) == 1 && a.jobs.list[0].queued })
	if !queued {
		t.Fatal("F2 did not queue the copy")
	}
}

func TestJobCancelQueued(t *testing.T) {
	fa := test.NewTempApp(t)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg) })
	gate := make(chan struct{})
	ran := false
	uiDoWait(func() {
		a.queueJob("block", func(ctx context.Context, pr *ops.Progress) error {
			select {
			case <-gate:
			case <-ctx.Done():
			}
			return ctx.Err()
		}, nil)
		a.queueJob("never", func(ctx context.Context, pr *ops.Progress) error { ran = true; return nil }, nil)
		a.jobs.cancelJob(a.jobs.list[1])
		a.jobs.cancelJob(a.jobs.list[0])
	})
	waitFor(t, func() bool {
		var s jobState
		uiDoWait(func() { s = a.jobs.list[0].state })
		return s == jobCancelled
	})
	close(gate)
	if ran {
		t.Fatal("cancelled queued job ran")
	}
}

// The delayed progress dialog must not cover a conflict question: it would
// hide it and take the keys meant for it.
func TestConflictQuestionStaysOnTop(t *testing.T) {
	fa := test.NewTempApp(t)
	src, dst := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("new"), 0o644)
	os.WriteFile(filepath.Join(dst, "a.txt"), []byte("old"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(src)}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dst)}}}
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show(); a.panels[0].focus() })
	l := a.panels[0]
	waitLoaded(t, l)
	waitLoaded(t, a.panels[1])
	uiDoWait(func() {
		for i, it := range l.tab().items {
			if it.Name == "a.txt" {
				l.setCursor(i)
			}
		}
	})
	key(a, fyne.KeyF5)
	key(a, fyne.KeyReturn) // confirm the target: the copy starts and asks
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = a.asking })
		return n == 1
	})
	time.Sleep(700 * time.Millisecond) // past the progress dialog's delay
	var shown, onQuestion bool
	uiDoWait(func() {
		j := a.jobs.list[len(a.jobs.list)-1]
		shown = j.dlgShown
		onQuestion = a.win.Canvas().Focused() != j.dlgKeys()
	})
	if shown || !onQuestion {
		t.Fatalf("progress dialog over the question: shown=%v, question has keys=%v", shown, onQuestion)
	}
	typeRune(a, 'o') // overwrite
	waitFor(t, func() bool {
		b, _ := os.ReadFile(filepath.Join(dst, "a.txt"))
		return string(b) == "new"
	})
	var n int
	uiDoWait(func() { n = a.asking })
	if n != 0 {
		t.Fatalf("asking=%d after the answer", n)
	}
}

// Cancelling a job (progress dialog, Ctrl+J) while it asks closes the question.
func TestCancelWhileAsking(t *testing.T) {
	fa := test.NewTempApp(t)
	src, dst := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("new"), 0o644)
	os.WriteFile(filepath.Join(dst, "a.txt"), []byte("old"), 0o644)
	cfg := config.LoadFrom(filepath.Join(t.TempDir(), "c.json"))
	cfg.Left = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(src)}}}
	cfg.Right = config.PanelState{Tabs: []config.TabState{{Path: vfs.FromOS(dst)}}}
	var a *App
	uiDoWait(func() { a = newApp(fa, cfg); a.win.Show(); a.panels[0].focus() })
	l := a.panels[0]
	waitLoaded(t, l)
	waitLoaded(t, a.panels[1])
	uiDoWait(func() {
		for i, it := range l.tab().items {
			if it.Name == "a.txt" {
				l.setCursor(i)
			}
		}
	})
	key(a, fyne.KeyF5)
	key(a, fyne.KeyReturn)
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = a.asking })
		return n == 1
	})
	var j *job
	uiDoWait(func() { j = a.jobs.list[len(a.jobs.list)-1]; a.jobs.cancelJob(j) })
	waitFor(t, func() bool {
		var n int
		var st jobState
		uiDoWait(func() { n, st = a.asking, j.state })
		return n == 0 && st == jobCancelled
	})
	if b, _ := os.ReadFile(filepath.Join(dst, "a.txt")); string(b) != "old" {
		t.Fatalf("target changed: %q", b)
	}
}
