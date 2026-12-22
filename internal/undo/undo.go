// Package undo keeps the file operations of a session (renames, moves,
// copies, new folders, the trash) and takes them back. Each step is
// looked at before it is reversed, and nothing is ever written over: a
// step that cannot be taken back safely is left as it is and said so.
package undo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"twinfm/internal/ops"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

// Op is what a step did.
type Op string

const (
	Renamed Op = "renamed" // From renamed To; undone To → From
	Moved   Op = "moved"   // From (a file or a whole folder) moved to To; undone To → From
	Copied  Op = "copied"  // the file From copied to To; undone: the copy removed
	Made    Op = "made"    // the folder To made; undone: removed when empty
	Removed Op = "removed" // the folder From removed after its files moved; undone: made again
	Trashed Op = "trashed" // From sent to the trash; undone: brought back
)

// Step is one change, with local paths.
type Step struct {
	Op       Op
	From, To string
	// Replaced: To was there before and was written over by this step;
	// its earlier content is gone
	Replaced bool
	// Size and Mod of the copy just after it was made: a copy changed
	// since is not removed
	Size  int64
	Mod   time.Time
	Trash platform.Trashed
}

// Kind is what the user did.
type Kind string

const (
	KindRename Kind = "rename"
	KindBatch  Kind = "batch rename"
	KindMove   Kind = "move"
	KindCopy   Kind = "copy"
	KindMkdir  Kind = "new folder"
	KindTrash  Kind = "trash"
)

// Record is one operation: Items is what the user chose, Where the folder
// it went to ("" when none).
type Record struct {
	Kind  Kind
	Items int
	Name  string // the item, when there is one
	Where string
	Steps []Step
	At    time.Time
}

// Lost lists the files the operation wrote over: undo cannot bring their
// earlier content back.
func (r Record) Lost() []string {
	var out []string
	for _, s := range r.Steps {
		if s.Replaced {
			out = append(out, s.To)
		}
	}
	return out
}

// Journal is the list of operations, the newest last.
type Journal struct {
	mu   sync.Mutex
	recs []Record
}

// Max is how many operations are kept.
const Max = 100

// Add keeps an operation that changed something.
func (j *Journal) Add(r Record) {
	if len(r.Steps) == 0 {
		return
	}
	if r.At.IsZero() {
		r.At = time.Now()
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.recs = append(j.recs, r)
	if len(j.recs) > Max {
		j.recs = j.recs[len(j.recs)-Max:]
	}
}

// Last is the newest operation.
func (j *Journal) Last() (Record, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.recs) == 0 {
		return Record{}, false
	}
	return j.recs[len(j.recs)-1], true
}

// Take removes the newest operation and gives it, to be undone.
func (j *Journal) Take() (Record, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.recs) == 0 {
		return Record{}, false
	}
	r := j.recs[len(j.recs)-1]
	j.recs = j.recs[:len(j.recs)-1]
	return r, true
}

// Len is how many operations can be undone.
func (j *Journal) Len() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.recs)
}

// Reason tells why a step was left as it is.
type Reason string

const (
	Occupied   Reason = "occupied"    // something is at its old place again
	Gone       Reason = "gone"        // it is no longer where the operation put it
	Changed    Reason = "changed"     // the copy was changed since
	NoOriginal Reason = "no original" // the original of the copy is gone: the copy is all there is
	NotEmpty   Reason = "not empty"   // the folder has files in it now
	NotInTrash Reason = "not in trash"
	Failed     Reason = "failed" // Err tells
)

// Skip is a step left as it is.
type Skip struct {
	Path   string
	Reason Reason
	Err    error
}

// Result is what undo did: Done steps taken back, Skipped ones left,
// Lost the files whose earlier content could not be brought back.
type Result struct {
	Done    int
	Skipped []Skip
	Lost    []string
}

// Undo takes an operation back, its steps in reverse order.
func Undo(ctx context.Context, r Record, pr *ops.Progress) Result {
	if pr == nil {
		pr = &ops.Progress{}
	}
	pr.TotalFiles.Store(int64(len(r.Steps)))
	var res Result
	allRenames := true
	for _, s := range r.Steps {
		if s.Op != Renamed {
			allRenames = false
		}
	}
	if allRenames {
		renamesBack(ctx, r.Steps, pr, &res)
		return res
	}
	for i := len(r.Steps) - 1; i >= 0; i-- {
		if ctx.Err() != nil {
			res.Skipped = append(res.Skipped, Skip{Reason: Failed, Err: ctx.Err()})
			return res
		}
		s := r.Steps[i]
		pr.SetCurrent(s.To)
		if sk := undoStep(s, &res); sk != nil {
			res.Skipped = append(res.Skipped, *sk)
		}
		pr.DoneFiles.Add(1)
	}
	return res
}

func undoStep(s Step, res *Result) *Skip {
	switch s.Op {
	case Moved:
		if _, err := os.Lstat(s.To); err != nil {
			return &Skip{Path: s.To, Reason: Gone}
		}
		if _, err := os.Lstat(s.From); err == nil {
			return &Skip{Path: s.From, Reason: Occupied}
		}
		if err := moveBack(s.To, s.From); err != nil {
			return skipFor(s.From, err)
		}
		res.Done++
		if s.Replaced {
			res.Lost = append(res.Lost, s.To)
		}
	case Copied:
		if s.Replaced {
			// the copy took the place of an earlier file: removing it
			// would not bring that one back
			res.Lost = append(res.Lost, s.To)
			return nil
		}
		fi, err := os.Lstat(s.To)
		if err != nil {
			return &Skip{Path: s.To, Reason: Gone}
		}
		if fi.Size() != s.Size || !fi.ModTime().Equal(s.Mod) {
			return &Skip{Path: s.To, Reason: Changed}
		}
		if _, err := os.Lstat(s.From); err != nil {
			return &Skip{Path: s.To, Reason: NoOriginal}
		}
		if err := os.Remove(s.To); err != nil {
			return skipFor(s.To, err)
		}
		res.Done++
	case Made:
		if _, err := os.Lstat(s.To); err != nil {
			res.Done++ // already gone: nothing to take back
			return nil
		}
		if err := os.Remove(s.To); err != nil {
			if es, _ := os.ReadDir(s.To); len(es) > 0 {
				return &Skip{Path: s.To, Reason: NotEmpty}
			}
			return skipFor(s.To, err)
		}
		res.Done++
	case Removed:
		if err := os.MkdirAll(s.From, 0o755); err != nil {
			return skipFor(s.From, err)
		}
		res.Done++
	case Trashed:
		if err := platform.Untrash(s.Trash); err != nil {
			return skipFor(s.From, err)
		}
		res.Done++
	case Renamed:
		// a rename among other steps: back like a move
		return undoStep(Step{Op: Moved, From: s.From, To: s.To}, res)
	}
	return nil
}

func skipFor(path string, err error) *Skip {
	switch {
	case errors.Is(err, platform.ErrRestoreExists):
		return &Skip{Path: path, Reason: Occupied}
	case errors.Is(err, platform.ErrNotInTrash):
		return &Skip{Path: path, Reason: NotInTrash}
	}
	return &Skip{Path: path, Reason: Failed, Err: err}
}

// moveBack puts To back at From: renamed, or on another drive copied and
// then removed, never over a file.
func moveBack(to, from string) error {
	if err := os.MkdirAll(filepath.Dir(from), 0o755); err != nil {
		return err
	}
	err := platform.RenameNoReplace(to, from)
	if err == nil || errors.Is(err, platform.ErrRestoreExists) {
		return err
	}
	fi, serr := os.Lstat(to)
	if serr != nil || !fi.Mode().IsRegular() {
		return err
	}
	// another drive: a rename cannot cross it
	if cerr := copyExcl(to, from, fi); cerr != nil {
		return cerr
	}
	return os.Remove(to)
}

func copyExcl(src, dst string, fi os.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fi.Mode().Perm()|0o200)
	if errors.Is(err, os.ErrExist) {
		return platform.ErrRestoreExists
	}
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		return err
	}
	os.Chmod(dst, fi.Mode().Perm())
	os.Chtimes(dst, fi.ModTime(), fi.ModTime())
	return nil
}

// renamesBack takes renames back in two passes, through names of their
// own, so that names swapped (a → b, b → a) and a change of case only
// come back too.
func renamesBack(ctx context.Context, steps []Step, pr *ops.Progress, res *Result) {
	type moved struct {
		s   Step
		tmp string
	}
	var mid []moved
	for i := len(steps) - 1; i >= 0; i-- {
		if ctx.Err() != nil {
			break
		}
		s := steps[i]
		if _, err := os.Lstat(s.To); err != nil {
			res.Skipped = append(res.Skipped, Skip{Path: s.To, Reason: Gone})
			pr.DoneFiles.Add(1)
			continue
		}
		tmp := tempName(s.To, i)
		if err := platform.RenameNoReplace(s.To, tmp); err != nil {
			res.Skipped = append(res.Skipped, *skipFor(s.To, err))
			pr.DoneFiles.Add(1)
			continue
		}
		mid = append(mid, moved{s, tmp})
	}
	for _, m := range mid {
		pr.SetCurrent(m.s.From)
		if err := platform.RenameNoReplace(m.tmp, m.s.From); err != nil {
			// back to the name it had before undo
			platform.RenameNoReplace(m.tmp, m.s.To)
			res.Skipped = append(res.Skipped, *skipFor(m.s.From, err))
		} else {
			res.Done++
		}
		pr.DoneFiles.Add(1)
	}
}

func tempName(p string, i int) string {
	dir := filepath.Dir(p)
	for n := 0; ; n++ {
		t := filepath.Join(dir, fmt.Sprintf(".twinfm-undo-%d-%d-%s", i, n, filepath.Base(p)))
		if _, err := os.Lstat(t); err != nil {
			return t
		}
	}
}

// FromCopier turns a change a Copier made on local files into a step.
func FromCopier(fs vfs.LocalPather, d ops.Done) Step {
	from, to := d.From, d.To
	if from != "" {
		from = fs.LocalPath(from)
	}
	if to != "" {
		to = fs.LocalPath(to)
	}
	switch d.Op {
	case ops.DoneRename:
		return Step{Op: Moved, From: from, To: to}
	case ops.DoneDir:
		return Step{Op: Made, To: to}
	case ops.DoneRmdir:
		return Step{Op: Removed, From: from}
	}
	if !d.Kept {
		return Step{Op: Moved, From: from, To: to, Replaced: d.Replaced}
	}
	s := Step{Op: Copied, From: from, To: to, Replaced: d.Replaced}
	if fi, err := os.Lstat(to); err == nil {
		s.Size, s.Mod = fi.Size(), fi.ModTime()
	}
	return s
}
