// Package rules sorts files in a folder by rules, as Hazel does: the
// files matching a mask (and, if asked, not changed for some days) are
// moved, copied or put in the trash. A plan is made first, so that what
// will happen can be seen before it does.
package rules

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"twinfm/internal/ops"
)

const (
	Move  = "move"
	Copy  = "copy"
	Trash = "trash"
)

// Rule is one rule of a folder. Only the files directly in Folder are
// looked at, never those in its subfolders.
type Rule struct {
	Name      string `json:"name"`
	Folder    string `json:"folder"`               // a local folder
	Match     string `json:"match"`                // masks: "*.pdf; *.djvu"
	OlderDays int    `json:"older_days,omitempty"` // only files not changed for so many days
	Action    string `json:"action"`               // Move, Copy, Trash
	// Target is the folder to move or copy to; {year} {month} {day}
	// (of the file's time) and {ext} are put in. A relative one is
	// under Folder.
	Target string `json:"target,omitempty"`
	Auto   bool   `json:"auto,omitempty"` // run by itself while TwinFM is open
	Off    bool   `json:"off,omitempty"`
}

// Step is what the rule does to one file.
type Step struct {
	Src, Dst string // Dst is "" for Trash
}

// partial names files still being written: downloads, editors' saves.
var partial = []string{".part", ".crdownload", ".download", ".tmp", ".partial", ".opdownload", "~"}

// Check says what is wrong with a rule, or nil.
func (r Rule) Check() error {
	if strings.TrimSpace(r.Folder) == "" {
		return errors.New("no folder")
	}
	if strings.TrimSpace(r.Match) == "" {
		return errors.New("no mask: give one, * for every file")
	}
	switch r.Action {
	case Move, Copy:
		if strings.TrimSpace(r.Target) == "" {
			return errors.New("no target folder")
		}
	case Trash:
	default:
		return fmt.Errorf("unknown action %q", r.Action)
	}
	if r.OlderDays < 0 {
		return errors.New("days must not be negative")
	}
	return nil
}

// expand puts the file's date and extension into the target.
func (r Rule) targetFor(name string, mod time.Time) string {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	if ext == "" {
		ext = "no-extension"
	}
	t := strings.NewReplacer("{year}", mod.Format("2006"), "{month}", mod.Format("01"), "{day}", mod.Format("02"), "{ext}", ext).Replace(r.Target)
	if strings.HasPrefix(t, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			t = filepath.Join(home, t[1:])
		}
	}
	if !filepath.IsAbs(t) {
		t = filepath.Join(r.Folder, t)
	}
	return filepath.Clean(t)
}

// Plan lists what the rule would do now. A file whose target would be
// taken gets a free name ("name (2).ext"), so nothing is overwritten.
func Plan(r Rule, now time.Time) ([]Step, error) {
	if err := r.Check(); err != nil {
		return nil, err
	}
	es, err := os.ReadDir(r.Folder)
	if err != nil {
		return nil, err
	}
	sort.Slice(es, func(i, j int) bool { return es[i].Name() < es[j].Name() })
	taken := map[string]bool{} // the targets planned so far
	var steps []Step
	for _, e := range es {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") || !ops.MatchGlob(r.Match, name) {
			continue
		}
		if isPartial(name) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if r.OlderDays > 0 && now.Sub(info.ModTime()) < time.Duration(r.OlderDays)*24*time.Hour {
			continue
		}
		src := filepath.Join(r.Folder, name)
		if r.Action == Trash {
			steps = append(steps, Step{Src: src})
			continue
		}
		dir := r.targetFor(name, info.ModTime())
		if dir == filepath.Clean(r.Folder) {
			continue // already where it would go
		}
		dst := freeName(dir, name, taken)
		taken[dst] = true
		steps = append(steps, Step{Src: src, Dst: dst})
	}
	return steps, nil
}

func isPartial(name string) bool {
	low := strings.ToLower(name)
	for _, p := range partial {
		if strings.HasSuffix(low, p) {
			return true
		}
	}
	return false
}

// freeName is dir/name, or dir/"name (2).ext" and so on if that is taken
// on the disk or by an earlier step.
func freeName(dir, name string, taken map[string]bool) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	p := filepath.Join(dir, name)
	for i := 2; ; i++ {
		if _, err := os.Lstat(p); os.IsNotExist(err) && !taken[p] {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
	}
}

// Result is what Run did.
type Result struct {
	Done   int
	Errors []error
}

// Run carries out the steps of a rule. trash puts a file in the trash
// (the platform's). A step whose file is gone, or whose target got
// taken since the plan, is skipped with an error; the others go on.
func Run(r Rule, steps []Step, trash func(string) error) Result {
	var res Result
	for _, s := range steps {
		if _, err := os.Lstat(s.Src); err != nil {
			res.Errors = append(res.Errors, err)
			continue
		}
		var err error
		switch r.Action {
		case Trash:
			err = trash(s.Src)
		case Move, Copy:
			if _, e := os.Lstat(s.Dst); e == nil {
				err = fmt.Errorf("%s: %w", s.Dst, os.ErrExist)
				break
			}
			if err = os.MkdirAll(filepath.Dir(s.Dst), 0o755); err != nil {
				break
			}
			if r.Action == Copy {
				err = copyFile(s.Src, s.Dst)
			} else {
				err = moveFile(s.Src, s.Dst)
			}
		}
		if err != nil {
			res.Errors = append(res.Errors, err)
		} else {
			res.Done++
		}
	}
	return res
}

// moveFile renames, or copies and removes when the target is on another
// disk.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

// copyFile copies a file with its mode and time; a failed copy is
// removed. It never overwrites.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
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
	return os.Chtimes(dst, info.ModTime(), info.ModTime())
}
