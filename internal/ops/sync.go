package ops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"twinfm/internal/vfs"
)

// SyncState describes how an entry differs between the two trees.
type SyncState int

const (
	SyncEqual SyncState = iota
	SyncLeftOnly
	SyncRightOnly
	SyncLeftNewer
	SyncRightNewer
	SyncDiffers // same time, different size/content
)

func (s SyncState) String() string {
	return [...]string{"equal", "left only", "right only", "left newer", "right newer", "differs"}[s]
}

// SyncAction is what will be done with an item.
type SyncAction int

const (
	ActNone SyncAction = iota
	ActCopyRight
	ActCopyLeft
	ActDeleteRight
	ActDeleteLeft
)

// Symbol is a compact marker for the UI.
func (a SyncAction) Symbol() string {
	return [...]string{"=", "→", "←", "✕→", "←✕"}[a]
}

// SyncMode selects the default actions.
type SyncMode int

const (
	SyncToRight SyncMode = iota // copy new/changed left files to the right
	SyncToLeft
	SyncBoth   // newer wins, missing files copied to the other side
	SyncMirror // make right identical to left (deletes extras on the right)
)

// SyncItem is one compared path (relative, slash-separated).
type SyncItem struct {
	Rel    string
	IsDir  bool
	Left   *vfs.Entry
	Right  *vfs.Entry
	State  SyncState
	Action SyncAction
}

// SyncOptions controls the comparison.
type SyncOptions struct {
	Mode      SyncMode
	ByContent bool   // compare file contents (SHA-256) when sizes match
	Mask      string // glob filter for files, "" = all
	Subdirs   bool
	ShowEqual bool
	TimeSlack time.Duration // default 2s (FAT/FTP precision)
}

// ErrSyncNested: one folder of a sync is inside the other. The outer one
// holds the inner as a folder the other side lacks, so a mirror would
// delete the inner one, its own source, and a copy would copy a folder
// into itself.
var ErrSyncNested = errors.New("one folder is inside the other: synchronize folders side by side")

func syncNested(lf vfs.FS, lroot string, rf vfs.FS, rroot string) error {
	if lf.ID() != rf.ID() {
		return nil
	}
	if vfs.Below(lf, lroot, rroot) || vfs.Below(lf, rroot, lroot) {
		return fmt.Errorf("%w (%s, %s)", ErrSyncNested, lroot, rroot)
	}
	return nil
}

// SyncCompare compares two directory trees.
func SyncCompare(ctx context.Context, lf vfs.FS, lroot string, rf vfs.FS, rroot string, o SyncOptions, pr *Progress) ([]SyncItem, error) {
	if err := syncNested(lf, lroot, rf, rroot); err != nil {
		return nil, err
	}
	if o.TimeSlack == 0 {
		o.TimeSlack = 2 * time.Second
	}
	var out []SyncItem
	var walk func(rel string) error
	walk = func(rel string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		list := func(f vfs.FS, root string) map[string]vfs.Entry {
			m := map[string]vfs.Entry{}
			p := root
			if rel != "" {
				p = f.Join(root, rel)
			}
			es, err := f.List(p)
			if err != nil {
				return m
			}
			for _, e := range es {
				m[e.Name] = e
			}
			return m
		}
		lm, rm := list(lf, lroot), list(rf, rroot)
		// Photos on one side and photos on the other are one folder where
		// names ignore case: else a mirror copies onto it and then removes
		// it as one in excess, and a two-way sync writes one file over the
		// other. The name kept is one that also reaches the other side.
		if vfs.FoldsCase(rf) {
			pairCase(lm, rm)
		} else if vfs.FoldsCase(lf) {
			pairCase(rm, lm)
		}
		names := map[string]bool{}
		for n := range lm {
			names[n] = true
		}
		for n := range rm {
			names[n] = true
		}
		sorted := make([]string, 0, len(names))
		for n := range names {
			sorted = append(sorted, n)
		}
		sort.Strings(sorted)
		for _, n := range sorted {
			l, lok := lm[n]
			r, rok := rm[n]
			childRel := n
			if rel != "" {
				childRel = rel + "/" + n
			}
			isDir := (lok && l.IsDir) || (rok && r.IsDir)
			if lok && rok && l.IsDir != r.IsDir {
				continue // file vs directory conflict: skip, user must resolve manually
			}
			if !isDir && !MatchGlob(o.Mask, n) {
				continue
			}
			if pr != nil {
				pr.SetCurrent(childRel)
				pr.DoneFiles.Add(1)
			}
			it := SyncItem{Rel: childRel, IsDir: isDir}
			if lok {
				e := l
				it.Left = &e
			}
			if rok {
				e := r
				it.Right = &e
			}
			switch {
			case lok && !rok:
				it.State = SyncLeftOnly
			case rok && !lok:
				it.State = SyncRightOnly
			case isDir:
				it.State = SyncEqual
			default:
				it.State = compareFiles(ctx, lf, lf.Join(lroot, childRel), l, rf, rf.Join(rroot, childRel), r, o)
			}
			if isDir && lok && rok {
				// directories present on both sides: only descend
				if o.Subdirs {
					if err := walk(childRel); err != nil {
						return err
					}
				}
				continue
			}
			it.Action = defaultAction(it.State, o.Mode)
			if it.State != SyncEqual || o.ShowEqual {
				out = append(out, it)
			}
			if isDir && !o.Subdirs {
				continue
			}
		}
		return nil
	}
	err := walk("")
	return out, err
}

// pairCase files the entries of other that only differ in case from one
// of keep's (and match none exactly) under keep's name.
func pairCase(keep, other map[string]vfs.Entry) {
	var odd []string
	for n := range other {
		if _, ok := keep[n]; !ok {
			odd = append(odd, n)
		}
	}
	sort.Strings(odd)
	for _, o := range odd {
		for n := range keep {
			if _, taken := other[n]; !taken && strings.EqualFold(n, o) {
				other[n] = other[o]
				delete(other, o)
				break
			}
		}
	}
}

func compareFiles(ctx context.Context, lf vfs.FS, lp string, l vfs.Entry, rf vfs.FS, rp string, r vfs.Entry, o SyncOptions) SyncState {
	dt := l.ModTime.Sub(r.ModTime)
	if l.Size == r.Size {
		if o.ByContent {
			if sameContent(ctx, lf, lp, rf, rp) {
				return SyncEqual
			}
		} else if dt <= o.TimeSlack && dt >= -o.TimeSlack {
			return SyncEqual
		}
	}
	switch {
	case dt > o.TimeSlack:
		return SyncLeftNewer
	case dt < -o.TimeSlack:
		return SyncRightNewer
	}
	return SyncDiffers
}

func sameContent(ctx context.Context, lf vfs.FS, lp string, rf vfs.FS, rp string) bool {
	sum := func(f vfs.FS, p string) []byte {
		r, err := f.Open(p)
		if err != nil {
			return nil
		}
		defer r.Close()
		h := sha256.New()
		if _, err := io.Copy(h, ctxReader{ctx, r, &Progress{}}); err != nil {
			return nil
		}
		return h.Sum(nil)
	}
	a, b := sum(lf, lp), sum(rf, rp)
	return a != nil && b != nil && bytes.Equal(a, b)
}

func defaultAction(s SyncState, m SyncMode) SyncAction {
	switch m {
	case SyncToRight:
		if s == SyncLeftOnly || s == SyncLeftNewer || s == SyncDiffers {
			return ActCopyRight
		}
	case SyncToLeft:
		if s == SyncRightOnly || s == SyncRightNewer || s == SyncDiffers {
			return ActCopyLeft
		}
	case SyncBoth:
		switch s {
		case SyncLeftOnly, SyncLeftNewer:
			return ActCopyRight
		case SyncRightOnly, SyncRightNewer:
			return ActCopyLeft
		}
	case SyncMirror:
		switch s {
		case SyncLeftOnly, SyncLeftNewer, SyncRightNewer, SyncDiffers:
			return ActCopyRight
		case SyncRightOnly:
			return ActDeleteRight
		}
	}
	return ActNone
}

// NextAction cycles through the actions that make sense for an item.
func NextAction(it SyncItem) SyncAction {
	var opts []SyncAction
	switch {
	case it.Left != nil && it.Right != nil:
		opts = []SyncAction{ActNone, ActCopyRight, ActCopyLeft}
	case it.Left != nil:
		opts = []SyncAction{ActNone, ActCopyRight, ActDeleteLeft}
	default:
		opts = []SyncAction{ActNone, ActCopyLeft, ActDeleteRight}
	}
	for i, a := range opts {
		if a == it.Action {
			return opts[(i+1)%len(opts)]
		}
	}
	return opts[0]
}

// SyncRun executes the chosen actions.
func SyncRun(ctx context.Context, lf vfs.FS, lroot string, rf vfs.FS, rroot string, items []SyncItem, pr *Progress) error {
	if pr == nil {
		pr = &Progress{}
	}
	pr.Start()
	for _, it := range items {
		switch it.Action {
		case ActCopyRight:
			pr.TotalBytes.Add(sizeOf(it.Left))
			pr.TotalFiles.Add(1)
		case ActCopyLeft:
			pr.TotalBytes.Add(sizeOf(it.Right))
			pr.TotalFiles.Add(1)
		case ActDeleteLeft, ActDeleteRight:
			pr.TotalFiles.Add(1)
		}
	}
	for _, it := range items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var err error
		switch it.Action {
		case ActCopyRight:
			err = syncCopy(ctx, lf, lroot, rf, rroot, it.Rel, *it.Left, pr)
		case ActCopyLeft:
			err = syncCopy(ctx, rf, rroot, lf, lroot, it.Rel, *it.Right, pr)
		case ActDeleteRight:
			pr.SetCurrent(it.Rel)
			err = vfs.RemoveAll(rf, rf.Join(rroot, it.Rel))
			pr.DoneFiles.Add(1)
		case ActDeleteLeft:
			pr.SetCurrent(it.Rel)
			err = vfs.RemoveAll(lf, lf.Join(lroot, it.Rel))
			pr.DoneFiles.Add(1)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func sizeOf(e *vfs.Entry) int64 {
	if e == nil || e.IsDir {
		return 0
	}
	return e.Size
}

func syncCopy(ctx context.Context, sf vfs.FS, sroot string, df vfs.FS, droot string, rel string, e vfs.Entry, pr *Progress) error {
	dstDir := droot
	if i := strings.LastIndex(rel, "/"); i >= 0 {
		dstDir = df.Join(droot, rel[:i])
		if err := vfs.MkdirAll(df, dstDir); err != nil {
			return err
		}
	}
	c := &Copier{Src: sf, Dst: df, Progress: pr} // overwrite: the user already decided
	return c.runNoMeasure(ctx, []Item{{Path: sf.Join(sroot, rel), Entry: e}}, dstDir)
}
