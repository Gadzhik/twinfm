// Package ops implements file operations that work across any vfs.FS.
package ops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"twinfm/internal/tags"
	"twinfm/internal/vfs"
)

// Conflict resolution choices.
type Resolution int

const (
	Overwrite Resolution = iota
	Skip
	OverwriteAll
	SkipAll
	Cancel
	RenameNew // keep both: write under a new name
)

// ConflictFunc is asked what to do when the destination exists.
type ConflictFunc func(dst string, src, existing vfs.Entry) Resolution

// Progress tracks a running operation. Fields are updated atomically.
type Progress struct {
	// Totals and counters are written by the operation and read by the UI
	// at the same time: all atomic.
	TotalBytes atomic.Int64
	DoneBytes  atomic.Int64
	TotalFiles atomic.Int64
	DoneFiles  atomic.Int64
	current    atomic.Value // string
	Started    time.Time    // set with Start once the operation runs (guarded by pauseMu)

	pauseMu     sync.Mutex
	paused      bool
	pausedAt    time.Time
	pausedTotal time.Duration
}

// Start records the time the operation started.
func (p *Progress) Start() {
	p.pauseMu.Lock()
	p.Started = time.Now()
	p.pauseMu.Unlock()
}

// Pause makes the operation wait at the next block of data.
func (p *Progress) Pause() {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()
	if !p.paused {
		p.paused, p.pausedAt = true, time.Now()
	}
}

// Resume continues a paused operation.
func (p *Progress) Resume() {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()
	if p.paused {
		p.paused = false
		p.pausedTotal += time.Since(p.pausedAt)
	}
}

func (p *Progress) Paused() bool {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()
	return p.paused
}

// Wait blocks while the operation is paused; it returns the context error
// if it is cancelled meanwhile.
func (p *Progress) Wait(ctx context.Context) error {
	for p != nil && p.Paused() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return ctx.Err()
}

// elapsed is the running time without pauses.
func (p *Progress) elapsed() time.Duration {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()
	d := time.Since(p.Started) - p.pausedTotal
	if p.paused {
		d -= time.Since(p.pausedAt)
	}
	return d
}

func (p *Progress) SetCurrent(s string) { p.current.Store(s) }
func (p *Progress) Current() string {
	if v, ok := p.current.Load().(string); ok {
		return v
	}
	return ""
}

// Fraction returns progress in [0,1].
func (p *Progress) Fraction() float64 {
	if tb := p.TotalBytes.Load(); tb > 0 {
		return float64(p.DoneBytes.Load()) / float64(tb)
	}
	if tf := p.TotalFiles.Load(); tf > 0 {
		return float64(p.DoneFiles.Load()) / float64(tf)
	}
	return 0
}

// Speed returns bytes/second.
func (p *Progress) Speed() float64 {
	el := p.elapsed().Seconds()
	if el <= 0 {
		return 0
	}
	return float64(p.DoneBytes.Load()) / el
}

// Item is a source entry to copy.
type Item struct {
	Path  string
	Entry vfs.Entry
}

// Measure computes total size and file count for the items.
func Measure(ctx context.Context, f vfs.FS, items []Item) (bytes, files int64) {
	for _, it := range items {
		if ctx.Err() != nil {
			return
		}
		if it.Entry.IsDir && !it.Entry.IsLink {
			_ = vfs.Walk(f, it.Path, func(_ string, e vfs.Entry) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if !e.IsDir {
					bytes += e.Size
					files++
				}
				return nil
			})
		} else {
			bytes += it.Entry.Size
			files++
		}
	}
	return
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
	p   *Progress
}

func (c ctxReader) Read(b []byte) (int, error) {
	if err := c.p.Wait(c.ctx); err != nil {
		return 0, err
	}
	n, err := c.r.Read(b)
	c.p.DoneBytes.Add(int64(n))
	return n, err
}

// Copier copies or moves items between file systems.
type Copier struct {
	Src, Dst   vfs.FS
	Move       bool
	OnConflict ConflictFunc
	Progress   *Progress
	sticky     Resolution
	hasSticky  bool
	// skipped counts what was left where it was (skipped on a conflict),
	// so a move does not remove the folder that still holds it
	skipped int
	// Log, when set, hears each change made, for undo: in that order
	Log func(Done)
}

// What a Done reports.
const (
	DoneRename = "rename" // From renamed to To (a whole tree, on a move)
	DoneDir    = "dir"    // the folder To made
	DoneFile   = "file"   // From copied to To (and removed, on a move)
	DoneRmdir  = "rmdir"  // the folder From removed after its files moved
)

// Done is one change a Copier made. Replaced: To was there before and is
// written over. Kept: the original From is still there (a copy, or a move
// whose original could not be removed).
type Done struct {
	Op       string
	From, To string
	Replaced bool
	Kept     bool
}

func (c *Copier) log(d Done) {
	if c.Log != nil {
		c.Log(d)
	}
}

// Run copies items into dstDir. If len(items)==1 and newName != "", the item
// is written under that name (copy-as / rename on move).
func (c *Copier) Run(ctx context.Context, items []Item, dstDir, newName string) error {
	if c.Dst.ReadOnly() {
		return vfs.ErrReadOnly
	}
	if c.Progress == nil {
		c.Progress = &Progress{}
	}
	c.Progress.Start()
	// Fast path: move within the same FS by rename.
	if c.Move && c.Src.ID() == c.Dst.ID() {
		var rest []Item
		for _, it := range items {
			name := it.Entry.Name
			if newName != "" && len(items) == 1 {
				name = newName
			}
			dst := c.Dst.Join(dstDir, name)
			if dst == it.Path {
				continue
			}
			// the same file in other case (c:/data for C:/Data): a rename
			// changes only the case; never a copy over itself
			if vfs.SamePath(c.Dst, dst, it.Path) {
				if err := c.Src.Rename(it.Path, dst); err != nil {
					return err
				}
				c.log(Done{Op: DoneRename, From: it.Path, To: dst})
				c.Progress.DoneFiles.Add(1)
				continue
			}
			if vfs.Below(c.Dst, dst, it.Path) {
				return fmt.Errorf("cannot move the folder %s into itself", it.Path)
			}
			if _, err := c.Dst.Stat(dst); err == nil {
				rest = append(rest, it)
				continue
			}
			if err := c.Src.Rename(it.Path, dst); err != nil {
				rest = append(rest, it)
				continue
			}
			c.log(Done{Op: DoneRename, From: it.Path, To: dst})
			c.Progress.DoneFiles.Add(1)
		}
		items = rest
		if len(items) == 0 {
			return nil
		}
	}
	tb, tf := Measure(ctx, c.Src, items)
	c.Progress.TotalBytes.Store(tb)
	c.Progress.TotalFiles.Store(tf)
	for _, it := range items {
		name := it.Entry.Name
		if newName != "" && len(items) == 1 {
			name = newName
		}
		if err := safeName(name); err != nil {
			return err
		}
		dst := c.Dst.Join(dstDir, name)
		if c.Src.ID() == c.Dst.ID() && vfs.SamePath(c.Dst, dst, it.Path) {
			return fmt.Errorf("%s is already in %s: the source and target folders are the same.\n"+
				"Open another folder in the other panel, or type a new name to make a copy", name, dstDir)
		}
		if c.Src.ID() == c.Dst.ID() && vfs.Below(c.Dst, dst, it.Path) {
			return fmt.Errorf("cannot copy the folder %s into itself", it.Path)
		}
		if err := c.copyOne(ctx, it.Path, it.Entry, dst); err != nil {
			if errors.Is(err, errCancelled) {
				return context.Canceled
			}
			return err
		}
	}
	return nil
}

var errCancelled = errors.New("cancelled")

// safeName refuses a name that would put a file elsewhere than in the
// folder it is copied into: "..", or one with a separator ("..\x" from a
// zip or from a Linux server, where a backslash is a plain character;
// "C:" on Windows).
func safeName(n string) error {
	if n == "" || n == "." || n == ".." || strings.ContainsAny(n, `/\`) || (runtime.GOOS == "windows" && strings.Contains(n, ":")) {
		return fmt.Errorf("%q cannot be a file's name here: it points to another folder. The copy stopped there", n)
	}
	return nil
}

var errSkipped = errors.New("skipped")

func (c *Copier) resolve(dst string, src vfs.Entry) (Resolution, error) {
	existing, err := c.Dst.Stat(dst)
	if err != nil {
		return Overwrite, nil // no conflict
	}
	if existing.IsDir && src.IsDir {
		return Overwrite, nil // merge directories
	}
	if c.hasSticky {
		return c.sticky, nil
	}
	if c.OnConflict == nil {
		return Overwrite, nil
	}
	r := c.OnConflict(dst, src, existing)
	switch r {
	case OverwriteAll:
		c.sticky, c.hasSticky = Overwrite, true
		r = Overwrite
	case SkipAll:
		c.sticky, c.hasSticky = Skip, true
		r = Skip
	case Cancel:
		return r, errCancelled
	}
	return r, nil
}

// UniqueName returns a non-existing name like "file (2).txt".
func UniqueName(f vfs.FS, dir, name string) string {
	ext := ""
	base := name
	if i := strings.LastIndex(name, "."); i > 0 {
		base, ext = name[:i], name[i:]
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("%s (%d)%s", base, n, ext)
		if _, err := f.Stat(f.Join(dir, cand)); err != nil {
			return cand
		}
	}
}

func (c *Copier) copyOne(ctx context.Context, src string, e vfs.Entry, dst string) error {
	if ctx.Err() != nil {
		return errCancelled
	}
	r, err := c.resolve(dst, e)
	if err != nil {
		return err
	}
	switch r {
	case Skip:
		c.skipped++
		if !e.IsDir {
			c.Progress.DoneBytes.Add(e.Size)
			c.Progress.DoneFiles.Add(1)
		}
		return nil
	case RenameNew:
		dst = c.Dst.Join(c.Dst.Parent(dst), UniqueName(c.Dst, c.Dst.Parent(dst), vfs.Base(dst)))
	}
	old, statErr := c.Dst.Stat(dst)
	existed := statErr == nil
	// a file and a folder never take each other's place: written over, the
	// folder and all in it would be gone (an archive or a WebDAV server
	// removes a whole folder at once)
	if existed && old.IsDir && !old.IsLink && !(e.IsDir && !e.IsLink) {
		return fmt.Errorf("%s is a folder: a file of the same name cannot replace it", dst)
	}
	if existed && !(old.IsDir && !old.IsLink) && e.IsDir && !e.IsLink {
		return fmt.Errorf("%s is a file: a folder of the same name cannot replace it", dst)
	}
	if e.IsDir && !e.IsLink {
		if err := vfs.MkdirAll(c.Dst, dst); err != nil {
			return err
		}
		if !existed {
			c.log(Done{Op: DoneDir, To: dst})
		}
		c.keepTags(src, dst)
		children, err := c.Src.List(src)
		if err != nil {
			return err
		}
		skipped := c.skipped
		for _, ch := range children {
			if err := safeName(ch.Name); err != nil {
				return err
			}
			if err := c.copyOne(ctx, c.Src.Join(src, ch.Name), ch, c.Dst.Join(dst, ch.Name)); err != nil {
				return err
			}
		}
		// a folder still holding a skipped file stays: an archive or a
		// WebDAV server would remove it with that file
		if c.Move && c.skipped == skipped {
			if err := c.Src.Remove(src); err != nil {
				return err
			}
			c.log(Done{Op: DoneRmdir, From: src})
		}
		return nil
	}
	c.Progress.SetCurrent(src)
	if err := c.copyFile(ctx, src, e, dst); err != nil {
		return err
	}
	c.Progress.DoneFiles.Add(1)
	if c.Move {
		if err := c.Src.Remove(src); err != nil {
			// copied, but the original stays: undo would remove the copy
			c.log(Done{Op: DoneFile, From: src, To: dst, Replaced: existed, Kept: true})
			return err
		}
	}
	c.log(Done{Op: DoneFile, From: src, To: dst, Replaced: existed, Kept: !c.Move})
	return nil
}

func (c *Copier) copyFile(ctx context.Context, src string, e vfs.Entry, dst string) error {
	in, err := c.Src.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// A file replaced is written beside it first and takes its place only
	// when whole: stopped or failed, the old one is still there.
	target := dst
	if _, err := c.Dst.Stat(dst); err == nil {
		target = c.Dst.Join(vfs.SlashParent(dst), "."+vfs.Base(dst)+".twinfm-part")
	}
	out, err := c.Dst.Create(target)
	if err != nil && target != dst {
		target = dst // where no file beside it can be made: as before
		out, err = c.Dst.Create(target)
	}
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	_, err = io.CopyBuffer(out, ctxReader{ctx, in, c.Progress}, buf)
	cerr := out.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		_ = c.Dst.Remove(target) // don't leave partial files
		if ctx.Err() != nil {
			return errCancelled
		}
		return err
	}
	if target != dst {
		if err := c.Dst.Rename(target, dst); err != nil {
			// a remote rename may refuse an existing name: then make room
			if rerr := c.Dst.Remove(dst); rerr != nil {
				_ = c.Dst.Remove(target)
				return err
			}
			if err := c.Dst.Rename(target, dst); err != nil {
				return fmt.Errorf("%w (the copy is kept as %s)", err, target)
			}
		}
	}
	c.keepTags(src, dst) // before the time: on Windows the tags' stream changes it
	// preserve modification time and permissions on local destinations
	if lp, ok := c.Dst.(vfs.LocalPather); ok && !e.ModTime.IsZero() {
		_ = os.Chtimes(lp.LocalPath(dst), e.ModTime, e.ModTime)
		if e.Mode.Perm() != 0 {
			_ = os.Chmod(lp.LocalPath(dst), e.Mode.Perm())
		}
	}
	return nil
}

// runNoMeasure copies items into dstDir keeping the caller's progress totals.
func (c *Copier) runNoMeasure(ctx context.Context, items []Item, dstDir string) error {
	if c.Dst.ReadOnly() {
		return vfs.ErrReadOnly
	}
	for _, it := range items {
		if err := c.copyOne(ctx, it.Path, it.Entry, c.Dst.Join(dstDir, it.Entry.Name)); err != nil {
			if errors.Is(err, errCancelled) {
				return context.Canceled
			}
			return err
		}
	}
	return nil
}

// keepTags gives a copy on this computer the tags (words, colours) of the
// original on this computer.
func (c *Copier) keepTags(src, dst string) {
	sp, ok1 := c.Src.(vfs.LocalPather)
	dp, ok2 := c.Dst.(vfs.LocalPather)
	if ok1 && ok2 {
		tags.Copy(sp.LocalPath(src), dp.LocalPath(dst))
	}
}
