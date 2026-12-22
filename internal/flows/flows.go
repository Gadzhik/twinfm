// Package flows runs scenarios: a chain of steps done to files, such as
// "the photos, made smaller, without their place, named by the date they
// were taken, into Pictures/{year}, the originals to the trash". A plan is
// made first, so what will happen can be seen before anything does.
package flows

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"twinfm/internal/ops"
	"twinfm/internal/pics"
	"twinfm/internal/vfs"
)

// The kinds of steps.
const (
	Filter   = "filter"   // keep only some files
	Pictures = "pictures" // convert pictures: size, format, turn upright
	Strip    = "strip"    // remove the metadata of JPEG and PNG (place, camera)
	Rename   = "rename"   // name the result by a pattern
	Copy     = "copy"     // write the result into a folder; the original stays
	Move     = "move"     // the result goes into a folder instead of the original
	Pack     = "pack"     // all the results into one zip
	Trash    = "trash"    // the originals to the trash
)

// Kinds lists the steps in the order they are offered.
var Kinds = []string{Filter, Pictures, Strip, Rename, Copy, Move, Pack, Trash}

// Step is one step of a scenario; only the fields of its kind are used.
type Step struct {
	Kind string `json:"kind"`
	// Filter
	Match     string `json:"match,omitempty"`      // masks "*.jpg; *.png"; "" = every file
	MinKB     int64  `json:"min_kb,omitempty"`     // at least so large
	MaxKB     int64  `json:"max_kb,omitempty"`     // at most so large (0: no limit)
	OlderDays int    `json:"older_days,omitempty"` // not changed for so many days
	NewerDays int    `json:"newer_days,omitempty"` // changed in the last so many days
	// Pictures
	MaxW       int    `json:"max_w,omitempty"`
	MaxH       int    `json:"max_h,omitempty"`
	Format     string `json:"format,omitempty"` // "", jpg, png
	Quality    int    `json:"quality,omitempty"`
	AutoOrient bool   `json:"auto_orient,omitempty"`
	// Rename, Pack: a pattern; Copy, Move: a folder (relative ones are
	// under the file's folder); see Expand
	Pattern string `json:"pattern,omitempty"`
}

// Flow is a scenario.
type Flow struct {
	ID    string `json:"id"` // stays when it is renamed: what it took is kept by it
	Name  string `json:"name"`
	Steps []Step `json:"steps"`
	// Watch: a folder whose new files the scenario takes by itself while
	// TwinFM runs ("" = only when run by hand)
	Watch string `json:"watch,omitempty"`
	Auto  bool   `json:"auto,omitempty"`
	// Ask: show the plan and ask before running by hand (always, when it
	// moves or trashes the originals)
	NoAsk bool `json:"no_ask,omitempty"`
}

// Risky: the scenario takes the originals away.
func (f Flow) Risky() bool {
	for _, s := range f.Steps {
		if s.Kind == Move || s.Kind == Trash {
			return true
		}
	}
	return false
}

// CheckError: what is wrong, and at which step (0: the scenario).
type CheckError struct {
	Step int
	Msg  string // one of the fixed sentences below, to be translated
}

func (e *CheckError) Error() string {
	if e.Step == 0 {
		return e.Msg
	}
	return fmt.Sprintf("step %d: %s", e.Step, e.Msg)
}

func bad(step int, msg string) error { return &CheckError{Step: step, Msg: msg} }

// Check says what is wrong with a scenario, or nil.
func (f Flow) Check() error {
	if len(f.Steps) == 0 {
		return bad(0, "No steps.")
	}
	out := false // a step that leaves something
	for i, s := range f.Steps {
		switch s.Kind {
		case Filter, Strip, Trash:
		case Pictures:
			if s.Format != "" && s.Format != "jpg" && s.Format != "png" {
				return bad(i+1, "The format is jpg or png.")
			}
			if s.Quality < 0 || s.Quality > 100 || s.MaxW < 0 || s.MaxH < 0 {
				return bad(i+1, "Sizes and quality must not be negative; quality is up to 100.")
			}
		case Rename:
			if strings.TrimSpace(s.Pattern) == "" || strings.ContainsAny(Expand(s.Pattern, Info{Name: "x.jpg", Ext: "jpg", Time: time.Now(), N: 1}), `/\`) {
				return bad(i+1, "Give a name pattern, without folders.")
			}
		case Copy, Move, Pack:
			if strings.TrimSpace(s.Pattern) == "" {
				return bad(i+1, "Give a folder (or an archive name).")
			}
			out = true
		default:
			return bad(i+1, "Unknown step.")
		}
		if (s.Kind == Move || s.Kind == Trash) && i != len(f.Steps)-1 {
			return bad(i+1, "The originals go away here, so it must be the last step.")
		}
		if s.Kind == Trash {
			out = true
		}
	}
	if !out {
		return bad(0, "No step leaves a result: add Copy, Move, Pack or Trash.")
	}
	if f.Auto && strings.TrimSpace(f.Watch) == "" {
		return bad(0, "Automatic: give the folder to watch.")
	}
	return nil
}

// Info is what a pattern is filled with.
type Info struct {
	Name  string    // the name now, with its extension
	Ext   string    // without the dot, lower case
	Time  time.Time // when the photo was taken, else the file's time
	Taken bool
	N     int // 1, 2… in the run
}

// Expand fills a pattern: {name} (without the extension), {ext}, {date}
// (2026-12-22), {time} (14.30.05), {year}, {month}, {day}, {n} (001), and
// ~ at the start for the home folder.
func Expand(pattern string, in Info) string {
	base := strings.TrimSuffix(in.Name, filepath.Ext(in.Name))
	ext := in.Ext
	if ext == "" {
		ext = "no-extension"
	}
	t := in.Time
	s := strings.NewReplacer("{name}", base, "{ext}", ext, "{date}", t.Format("2006-01-02"), "{time}", t.Format("15.04.05"),
		"{year}", t.Format("2006"), "{month}", t.Format("01"), "{day}", t.Format("02"), "{n}", fmt.Sprintf("%03d", in.N)).Replace(pattern)
	if strings.HasPrefix(s, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			s = filepath.Join(home, s[1:])
		}
	}
	return s
}

// item is one file going through the scenario.
type item struct {
	orig    string      // the original
	fi      os.FileInfo // of the original
	data    string      // the file with the content now (the original, or a temporary one)
	name    string      // the result's name
	info    Info
	gone    bool     // the original was moved or trashed
	left    int      // left out by this step
	dated   bool     // the date taken was looked for
	outs    []string // what was written
	actions []Act    // the plan
	err     error
}

// Act is one thing done to a file: What is one of the fixed phrases
// (to be translated), Arg a path, a name or sizes.
type Act struct {
	What, Arg string
}

// The phrases of Act.
const (
	ActConvert   = "convert the picture"
	ActNoPicture = "not a picture: left as it is"
	ActStrip     = "remove the metadata (place, camera, dates inside)"
	ActNoStrip   = "metadata: only JPEG and PNG are cleaned; left as it is"
	ActName      = "name it"
	ActCopy      = "copy to"
	ActMove      = "move to"
	ActReplace   = "replace the original (it goes to the trash)"
	ActStays     = "stays as it is"
	ActTrash     = "the original to the trash"
	ActPack      = "into the archive"
)

// Result of one file.
type Result struct {
	File    string
	Actions []Act    // what is (or was) done, in order
	Outs    []string // the files written
	Err     error
	Skipped int // the filter step that left it out (0: it was not)
}

// Report of a run (or of a plan).
type Report struct {
	Files []Result
	Packs []string // the zips written
}

// Options of a run.
type Options struct {
	DryRun bool
	// Trash puts a file in the trash; it must not delete it for good.
	Trash func(string) error
	Tmp   string // folder for the work; "" = the system's
}

func ext(name string) string {
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
}

// takenTime: the date a photo was taken, from its EXIF.
func takenTime(p string) (time.Time, bool) {
	if e := ext(p); e != "jpg" && e != "jpeg" {
		return time.Time{}, false
	}
	f, err := os.Open(p)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	x, err := pics.ReadExif(io.LimitReader(f, 1<<20))
	if err != nil || x == nil || x.Taken.IsZero() {
		return time.Time{}, false
	}
	return x.Taken, true
}

// freeName gives dir/name, or "name (2).ext" if that is taken (on disk
// or in this run).
func freeName(dir, name string, taken map[string]bool) string {
	p := filepath.Join(dir, name)
	e := filepath.Ext(name)
	base := strings.TrimSuffix(name, e)
	for i := 2; ; i++ {
		if _, err := os.Lstat(p); err != nil && !taken[p] {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, e))
	}
}

func folderFor(pattern string, it *item) string {
	d := Expand(pattern, it.info)
	if !filepath.IsAbs(d) {
		d = filepath.Join(filepath.Dir(it.orig), d)
	}
	return filepath.Clean(d)
}

func keep(s Step, it *item, now time.Time) bool {
	if s.Match != "" && !ops.MatchGlob(s.Match, it.name) {
		return false
	}
	size := it.fi.Size()
	if s.MinKB > 0 && size < s.MinKB<<10 || s.MaxKB > 0 && size > s.MaxKB<<10 {
		return false
	}
	age := now.Sub(it.fi.ModTime())
	if s.OlderDays > 0 && age < time.Duration(s.OlderDays)*24*time.Hour {
		return false
	}
	if s.NewerDays > 0 && age > time.Duration(s.NewerDays)*24*time.Hour {
		return false
	}
	return true
}

// Run does the scenario to the files (or, with DryRun, only says what it
// would do). A file that fails stops for itself only; the original is
// never changed in place, and goes away only by Move or Trash, after the
// results are written.
func Run(ctx context.Context, f Flow, files []string, o Options) (*Report, error) {
	if err := f.Check(); err != nil {
		return nil, err
	}
	if o.Trash == nil {
		return nil, errors.New("no trash")
	}
	work, err := os.MkdirTemp(o.Tmp, "twinfm-flow-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	now := time.Now()
	rep := &Report{}
	var items []*item
	sort.Strings(files)
	for _, p := range files {
		fi, err := os.Stat(p)
		if err != nil {
			rep.Files = append(rep.Files, Result{File: p, Err: err})
			continue
		}
		if !fi.Mode().IsRegular() {
			continue // folders are not entered
		}
		it := &item{orig: p, fi: fi, data: p, name: filepath.Base(p)}
		it.info = Info{Name: it.name, Ext: ext(it.name), Time: fi.ModTime()}
		items = append(items, it)
	}
	taken := map[string]bool{}
	n := 0
	var live []*item // those still in the run
	for _, it := range items {
		live = append(live, it)
	}
	for si, s := range f.Steps {
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		if s.Kind == Pack {
			if err := pack(ctx, s, live, rep, taken, work, o.DryRun); err != nil {
				return rep, err
			}
			continue
		}
		var next []*item
		for _, it := range live {
			if it.err != nil {
				continue
			}
			if s.Kind == Filter {
				if keep(s, it, now) {
					next = append(next, it)
				} else {
					it.left = si + 1
					it.err = errLeftOut
				}
				continue
			}
			if s.Kind == Rename && it.info.N == 0 {
				n++
				it.info.N = n
			}
			if !it.dated { // read only for the files the filters let through
				it.dated = true
				if t, ok := takenTime(it.orig); ok {
					it.info.Time, it.info.Taken = t, true
				}
			}
			it.err = do(s, it, work, taken, o)
			next = append(next, it)
		}
		live = next
	}
	for _, it := range items {
		r := Result{File: it.orig, Actions: it.actions, Outs: it.outs}
		switch {
		case it.err == errLeftOut:
			r.Skipped = it.left
		case it.err != nil:
			r.Err = it.err
		}
		rep.Files = append(rep.Files, r)
	}
	return rep, nil
}

var errLeftOut = errors.New("left out")

func do(s Step, it *item, work string, taken map[string]bool, o Options) error {
	switch s.Kind {
	case Pictures:
		if !pics.IsPicture(it.name) {
			it.actions = append(it.actions, Act{What: ActNoPicture})
			return nil
		}
		e := s.Format
		if e == "" {
			e = it.info.Ext
			if e == "jpeg" {
				e = "jpg"
			}
			if e != "jpg" && e != "png" && e != "gif" && e != "bmp" {
				e = "jpg" // webp, heic… are written as JPEG
			}
		}
		newName := strings.TrimSuffix(it.name, filepath.Ext(it.name)) + "." + e
		var args []string
		if s.MaxW > 0 || s.MaxH > 0 {
			args = append(args, fmt.Sprintf("≤ %s×%s", dim(s.MaxW), dim(s.MaxH)))
		}
		args = append(args, strings.ToUpper(e))
		it.actions = append(it.actions, Act{What: ActConvert, Arg: strings.Join(args, ", ")})
		if !o.DryRun {
			in, err := os.Open(it.data)
			if err != nil {
				return err
			}
			res, err := pics.Convert(in, pics.Options{MaxW: s.MaxW, MaxH: s.MaxH, Format: e, Quality: s.Quality, AutoOrient: s.AutoOrient})
			in.Close()
			if err != nil {
				return err
			}
			tmp := filepath.Join(work, fmt.Sprintf("%p.%s", it, e))
			if err := os.WriteFile(tmp, res.Data, 0o600); err != nil {
				return err
			}
			it.data = tmp
		}
		it.name = newName
		it.info.Name, it.info.Ext = newName, e
	case Strip:
		if !pics.CanStrip(it.name) {
			it.actions = append(it.actions, Act{What: ActNoStrip})
			return nil
		}
		it.actions = append(it.actions, Act{What: ActStrip})
		if !o.DryRun {
			in, err := os.Open(it.data)
			if err != nil {
				return err
			}
			defer in.Close()
			tmp := filepath.Join(work, fmt.Sprintf("%p-s%s", it, filepath.Ext(it.name)))
			out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}
			if err := pics.Strip(in, out); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			it.data = tmp
		}
	case Rename:
		name := Expand(s.Pattern, it.info)
		if !strings.Contains(s.Pattern, "{ext}") { // the extension stays, whatever dots the name has
			name += filepath.Ext(it.name)
		}
		if name == "" || name == "." || name == ".." {
			return errors.New("the pattern gives no name")
		}
		it.actions = append(it.actions, Act{What: ActName, Arg: name})
		it.name = name
		it.info.Name = name
	case Copy, Move:
		dir := folderFor(s.Pattern, it)
		if s.Kind == Move && !it.gone && filepath.Join(dir, it.name) == it.orig {
			// the same place and name: the result takes the original's place
			if it.data == it.orig {
				it.actions = append(it.actions, Act{What: ActStays})
				return nil
			}
			it.actions = append(it.actions, Act{What: ActReplace})
			if !o.DryRun {
				tmp := freeName(dir, "."+it.name+".twinfm-new", taken)
				if err := writeTo(it.data, tmp, it.fi); err != nil {
					return err
				}
				if err := o.Trash(it.orig); err != nil {
					os.Remove(tmp)
					return err
				}
				if err := os.Rename(tmp, it.orig); err != nil {
					return fmt.Errorf("the original is in the trash, the result is %s: %w", tmp, err)
				}
			}
			it.gone = true
			it.outs = append(it.outs, it.orig)
			return nil
		}
		dst := freeName(dir, it.name, taken)
		taken[dst] = true
		if s.Kind == Copy || it.gone {
			it.actions = append(it.actions, Act{What: ActCopy, Arg: dst})
			if !o.DryRun {
				if err := writeTo(it.data, dst, it.fi); err != nil {
					return err
				}
			}
		} else {
			it.actions = append(it.actions, Act{What: ActMove, Arg: dst})
			if !o.DryRun {
				if it.data == it.orig { // unchanged: the original itself goes there
					if err := moveFile(it.orig, dst, it.fi); err != nil {
						return err
					}
				} else {
					if err := writeTo(it.data, dst, it.fi); err != nil {
						return err
					}
					if err := o.Trash(it.orig); err != nil {
						return fmt.Errorf("written to %s, but the original stays: %w", dst, err)
					}
				}
			}
			it.gone = true
		}
		it.outs = append(it.outs, dst)
	case Trash:
		if it.gone {
			return nil
		}
		it.actions = append(it.actions, Act{What: ActTrash})
		if !o.DryRun {
			if err := o.Trash(it.orig); err != nil {
				return err
			}
		}
		it.gone = true
	}
	return nil
}

// writeTo writes a file through a temporary name, keeping the time.
func writeTo(src, dst string, fi os.FileInfo) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".twinfm-part-*")
	if err != nil {
		return err
	}
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	os.Chmod(tmp.Name(), fi.Mode().Perm()|0o200)
	os.Chtimes(tmp.Name(), time.Now(), fi.ModTime())
	if _, err := os.Lstat(dst); err == nil { // taken meanwhile: never overwritten
		os.Remove(tmp.Name())
		return fmt.Errorf("%s appeared meanwhile", dst)
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// moveFile renames, or copies and removes across disks.
func moveFile(src, dst string, fi os.FileInfo) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s appeared meanwhile", dst)
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := writeTo(src, dst, fi); err != nil {
		return err
	}
	return os.Remove(src)
}

func pack(ctx context.Context, s Step, live []*item, rep *Report, taken map[string]bool, work string, dry bool) error {
	var its []*item
	for _, it := range live {
		if it.err == nil {
			its = append(its, it)
		}
	}
	if len(its) == 0 {
		return nil
	}
	first := its[0]
	in := Info{Name: "archive", Time: time.Now(), N: 1}
	p := Expand(s.Pattern, in)
	if !filepath.IsAbs(p) {
		p = filepath.Join(filepath.Dir(first.orig), p)
	}
	if !strings.HasSuffix(strings.ToLower(p), ".zip") {
		p += ".zip"
	}
	p = freeName(filepath.Dir(p), filepath.Base(p), taken)
	taken[p] = true
	for _, it := range its {
		it.actions = append(it.actions, Act{What: ActPack, Arg: p})
		it.outs = append(it.outs, p)
	}
	rep.Packs = append(rep.Packs, p)
	if dry {
		return nil
	}
	// the results under their names, gathered in a folder of the work
	dir, err := os.MkdirTemp(work, "pack-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	names := map[string]bool{}
	var items []ops.Item
	local := vfs.NewLocal()
	for _, it := range its {
		dst := freeName(dir, it.name, names)
		names[dst] = true
		if err := writeTo(it.data, dst, it.fi); err != nil {
			return err
		}
		e, err := local.Stat(vfs.FromOS(dst))
		if err != nil {
			return err
		}
		items = append(items, ops.Item{Path: vfs.FromOS(dst), Entry: e})
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return ops.Pack(ctx, local, items, local, vfs.FromOS(p), nil)
}

// partial names files still being written: downloads, editors' saves.
var partial = []string{".part", ".crdownload", ".download", ".tmp", ".partial", ".opdownload", "~"}

// Settle: a file changed more recently may be still being written.
var Settle = 30 * time.Second

// Sig tells a file's state: a file taken once is not taken again unless
// it changes.
func Sig(fi os.FileInfo) string {
	return fmt.Sprintf("%d-%d", fi.Size(), fi.ModTime().UnixNano())
}

// New lists the files of a folder (not of its subfolders) a scenario
// watching it would take now: not hidden, not still being written (a
// download's .part, or changed in the last Settle), not taken already.
func New(dir string, done map[string]string, now time.Time) ([]string, error) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") {
			continue
		}
		low := strings.ToLower(name)
		part := false
		for _, x := range partial {
			if strings.HasSuffix(low, x) {
				part = true
			}
		}
		fi, err := e.Info()
		if part || err != nil || now.Sub(fi.ModTime()) < Settle {
			continue
		}
		p := filepath.Join(dir, name)
		if done[p] == Sig(fi) {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func dim(n int) string {
	if n <= 0 {
		return "…"
	}
	return fmt.Sprint(n)
}
