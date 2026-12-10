package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// DirHistory remembers which local folders were opened and how often, to
// rank them for quick jumps ("frecency": frequent and recent first), like
// zoxide or autojump.
type DirHistory struct {
	mu    sync.Mutex
	path  string
	Dirs  map[string]*DirStat `json:"dirs"`
	dirty int
}

// DirStat is a folder's visit count and last visit (unix seconds).
type DirStat struct {
	Count float64 `json:"n"`
	Last  int64   `json:"t"`
}

const (
	dirsMaxTotal = 10000 // when the counts add up to more, they all decay
	dirsMax      = 3000  // folders kept at most
)

// DirHistoryPath is the file the history lives in: next to the config.
func (c *Config) DirHistoryPath() string {
	if c.path == "" {
		return filepath.Join(Dir(), "dirs.json")
	}
	return filepath.Join(filepath.Dir(c.path), "dirs.json")
}

// LoadDirHistory reads the history (empty when missing or broken).
func LoadDirHistory(path string) *DirHistory {
	h := &DirHistory{path: path, Dirs: map[string]*DirStat{}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, h)
		if h.Dirs == nil {
			h.Dirs = map[string]*DirStat{}
		}
	}
	return h
}

// Visit records that dir was opened now.
func (h *DirHistory) Visit(dir string) { h.visitAt(dir, time.Now()) }

func (h *DirHistory) visitAt(dir string, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.Dirs[dir]
	if s == nil {
		s = &DirStat{}
		h.Dirs[dir] = s
	}
	s.Count++
	s.Last = now.Unix()
	h.dirty++
	total := 0.0
	for _, d := range h.Dirs {
		total += d.Count
	}
	if total > dirsMaxTotal || len(h.Dirs) > dirsMax {
		h.decay()
	}
	if h.dirty >= 20 {
		h.saveLocked()
	}
}

// decay ages all counts and forgets folders that dropped below one visit
// (the least used ones go first when there are too many).
func (h *DirHistory) decay() {
	for k, d := range h.Dirs {
		d.Count *= 0.9
		if d.Count < 1 {
			delete(h.Dirs, k)
		}
	}
	if len(h.Dirs) > dirsMax {
		keys := make([]string, 0, len(h.Dirs))
		for k := range h.Dirs {
			keys = append(keys, k)
		}
		now := time.Now()
		sort.Slice(keys, func(i, j int) bool { return frecency(h.Dirs[keys[i]], now) < frecency(h.Dirs[keys[j]], now) })
		for _, k := range keys[:len(keys)-dirsMax] {
			delete(h.Dirs, k)
		}
	}
}

// Forget drops a folder (it no longer exists).
func (h *DirHistory) Forget(dir string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.Dirs[dir]; ok {
		delete(h.Dirs, dir)
		h.dirty++
	}
}

// Frecency returns the folder's score (0 if never visited).
func (h *DirHistory) Frecency(dir string, now time.Time) float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return frecency(h.Dirs[dir], now)
}

// frecency weights the count by how recent the last visit was (zoxide's rule).
func frecency(s *DirStat, now time.Time) float64 {
	if s == nil {
		return 0
	}
	age := now.Sub(time.Unix(s.Last, 0))
	switch {
	case age < time.Hour:
		return s.Count * 4
	case age < 24*time.Hour:
		return s.Count * 2
	case age < 7*24*time.Hour:
		return s.Count / 2
	}
	return s.Count / 4
}

// Ranked returns the folders, best first.
func (h *DirHistory) Ranked(now time.Time) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.Dirs))
	for k := range h.Dirs {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		fi, fj := frecency(h.Dirs[out[i]], now), frecency(h.Dirs[out[j]], now)
		if fi != fj {
			return fi > fj
		}
		return out[i] < out[j]
	})
	return out
}

// Save writes the history if it changed.
func (h *DirHistory) Save() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.saveLocked()
}

func (h *DirHistory) saveLocked() error {
	if h.dirty == 0 || h.path == "" {
		return nil
	}
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(h.path), 0o755); err != nil {
		return err
	}
	tmp := h.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, h.path); err != nil {
		return err
	}
	h.dirty = 0
	return nil
}
