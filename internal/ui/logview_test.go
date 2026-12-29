package ui

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/vfs"
)

func TestLogLevel(t *testing.T) {
	for s, want := range map[string]int{
		"2026-12-10 ERROR db: timeout":    logError,
		"panic: runtime error":            logError,
		"Dec 10 sshd[1]: Failed password": logError,
		"W1210 warning: disk 91%":         logWarn,
		"[debug] cache hit":               logDebug,
		"GET /index.html 200":             logNormal,
		"terrorist movie review":          logNormal, // whole words only
	} {
		if got := logLevel(s); got != want {
			t.Errorf("%q: %d, want %d", s, got, want)
		}
	}
}

func TestFollowLog(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "app.log")
	put(t, p, []byte("start\nINFO ready\n"))
	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "app.log")
	var v *logView
	uiDoWait(func() { a.followLog(); v = a.panels[1].doc.owner.(*logView); v.every = 20 * time.Millisecond })
	texts := func() []string {
		var out []string
		uiDoWait(func() {
			for _, i := range v.shown {
				out = append(out, v.lines[i].text)
			}
		})
		return out
	}
	waitLines := func(want ...string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if strings.Join(texts(), "|") == strings.Join(want, "|") {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("lines %q, want %q", texts(), want)
	}
	appendLog := func(s string) {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(s)
		f.Close()
	}
	waitLines("start", "INFO ready")

	// a line without its end waits for it
	appendLog("ERROR disk full\nWARN slo")
	waitLines("start", "INFO ready", "ERROR disk full")
	appendLog("w\n")
	waitLines("start", "INFO ready", "ERROR disk full", "WARN slow")
	var errs, warns int
	uiDoWait(func() { errs, warns = v.errs, v.warns })
	if errs != 1 || warns != 1 {
		t.Errorf("errors %d warnings %d", errs, warns)
	}

	// filter: substring, then regular expression
	uiDoWait(func() { v.filterE.SetText("disk") })
	waitLines("ERROR disk full")
	uiDoWait(func() { v.filterE.SetText("^(start|warn)"); v.useRe = true; v.compile(); v.refilter() })
	waitLines("start", "WARN slow")
	uiDoWait(func() { v.useRe = false; v.filterE.SetText("") })

	// paused: lines wait and come on resume
	uiDoWait(v.togglePause)
	appendLog("later\n")
	time.Sleep(100 * time.Millisecond)
	waitLines("start", "INFO ready", "ERROR disk full", "WARN slow")
	uiDoWait(v.togglePause)
	waitLines("start", "INFO ready", "ERROR disk full", "WARN slow", "later")

	// truncated (logrotate copytruncate): read again from the start
	uiDoWait(v.clear)
	os.WriteFile(p, []byte("fresh\n"), 0o644)
	waitLines("— the file was truncated or rotated: reading it from the start —", "fresh")

	// the lines go to Claude in a conversation
	var ask *askView
	uiDoWait(func() { ask = v.askClaude() })
	if ask == nil || !strings.Contains(ask.context, "fresh") || !strings.Contains(ask.context, "<log source=") {
		t.Fatalf("ask material %+v", ask)
	}

	// gone and back
	uiDoWait(func() { ask.frame.Close(); v.clear() })
	os.Remove(p)
	waitLines("— the file is gone; waiting for it to come back —")
	put(t, p, []byte("again\n"))
	waitLines("— the file is gone; waiting for it to come back —", "— the file is back —", "again")
	uiDoWait(v.frame.Close)
}

func TestFollowLogTail(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "big.log")
	var sb strings.Builder
	for sb.Len() < logTail+5000 {
		sb.WriteString("INFO a line of the log that fills it up\n")
	}
	sb.WriteString("LAST\n")
	put(t, p, []byte(sb.String()))
	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "big.log")
	var v *logView
	uiDoWait(func() { a.followLog(); v = a.panels[1].doc.owner.(*logView) })
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = len(v.lines) })
		return n > 0
	})
	uiDoWait(func() {
		first, last := v.lines[0], v.lines[len(v.lines)-1]
		if first.level != logMark || !strings.Contains(first.text, "are not shown") {
			t.Errorf("first line %+v", first)
		}
		if v.lines[1].text != "INFO a line of the log that fills it up" {
			t.Errorf("a cut line at the start: %q", v.lines[1].text)
		}
		if last.text != "LAST" {
			t.Errorf("last line %q", last.text)
		}
		v.frame.Close()
	})
}

func TestNewLogLine(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[1mBertModel\x1b[0m LOAD\r": "BertModel LOAD",
		"\x1b[31mERROR\x1b[0m\tboom":     "ERROR    boom",
		"plain":                          "plain",
		"\x1b]0;title\x07after":          "after",
	} {
		if got := newLogLine(in).text; got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
	if newLogLine("\x1b[31mERROR\x1b[0m boom").level != logError {
		t.Error("coloured error not seen")
	}
}

// vanishingFS answers Stat for a file that Open no longer finds: on
// Windows a file being deleted does that.
type vanishingFS struct{ vfs.FS }

func (vanishingFS) Stat(string) (vfs.Entry, error) { return vfs.Entry{Name: "app.log", Size: 10}, nil }
func (vanishingFS) Open(p string) (io.ReadCloser, error) {
	return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
}

// A log file removed while it was read says "gone" once, not an open error.
func TestLogGoneBetweenStatAndOpen(t *testing.T) {
	s := &logSrc{fs: vanishingFS{}, path: "app.log", off: 5}
	got, err := s.poll(false)
	if !errors.Is(err, errLogGone) || len(got) != 0 {
		t.Fatalf("got %v, %v; want the file gone", got, err)
	}
	if got, err := s.poll(false); err != nil || len(got) != 0 {
		t.Fatalf("said again: %v, %v", got, err)
	}
}
