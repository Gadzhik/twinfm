package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"twinfm/internal/ops"
	"twinfm/internal/undo"
	"twinfm/internal/vfs"
)

// undoLocal gives the local file system of f: only operations on local
// files are kept for undo (a server or an archive may change under us).
func undoLocal(f vfs.FS) (vfs.LocalPather, bool) {
	if f == nil || f.Scheme() != "local" {
		return nil, false
	}
	lp, ok := f.(vfs.LocalPather)
	return lp, ok
}

// copyUndo hears a Copier's changes, when both sides are local; add keeps
// them as one operation once it is over.
type copyUndo struct {
	lp    vfs.LocalPather
	steps []undo.Step
}

func newCopyUndo(src, dst vfs.FS) *copyUndo {
	ls, ok1 := undoLocal(src)
	_, ok2 := undoLocal(dst)
	if !ok1 || !ok2 {
		return nil
	}
	return &copyUndo{lp: ls}
}

func (c *copyUndo) log() func(ops.Done) {
	if c == nil {
		return nil
	}
	return func(d ops.Done) { c.steps = append(c.steps, undo.FromCopier(c.lp, d)) }
}

func (c *copyUndo) add(a *App, move bool, items []ops.Item, dstDir string) {
	if c == nil {
		return
	}
	r := undo.Record{Kind: undo.KindCopy, Items: len(items), Where: c.lp.LocalPath(dstDir), Steps: c.steps}
	if move {
		r.Kind = undo.KindMove
	}
	if len(items) == 1 {
		r.Name = items[0].Entry.Name
	}
	a.undo.Add(r)
}

// undoQuestion says what undo would do.
func undoQuestion(r undo.Record) string {
	what := fmt.Sprintf(tr("%d items"), r.Items)
	if r.Items == 1 && r.Name != "" {
		what = "\"" + r.Name + "\""
	}
	var s string
	switch r.Kind {
	case undo.KindRename:
		s = fmt.Sprintf(tr("Undo the rename of %s to \"%s\"? It gets its old name back."), what, r.Where)
	case undo.KindBatch:
		s = fmt.Sprintf(tr("Undo the batch rename of %s? They get their old names back."), what)
	case undo.KindMove:
		s = fmt.Sprintf(tr("Undo the move of %s to %s? What was moved goes back where it was."), what, r.Where)
	case undo.KindCopy:
		s = fmt.Sprintf(tr("Undo the copy of %s to %s? The copies are removed; the originals stay."), what, r.Where)
	case undo.KindMkdir:
		s = fmt.Sprintf(tr("Undo the new folder %s? It is removed if it is still empty."), what)
	case undo.KindTrash:
		s = fmt.Sprintf(tr("Bring %s back from the trash to where it was?"), what)
	}
	s += " " + fmt.Sprintf(tr("(done at %s)"), r.At.Format("15:04:05"))
	if n := len(r.Lost()); n > 0 {
		s += "\n\n" + fmt.Sprintf(tr("It wrote over %d file(s): their earlier content cannot be brought back."), n)
	}
	s += "\n\n" + tr("Nothing is written over: whatever cannot be taken back safely is left as it is, and you are told.")
	return s
}

func undoReason(s undo.Skip) string {
	switch s.Reason {
	case undo.Occupied:
		return tr("something is at its old place again: left as it is")
	case undo.Gone:
		return tr("it is no longer where the operation put it")
	case undo.Changed:
		return tr("the copy was changed since: kept")
	case undo.NoOriginal:
		return tr("its original is gone, so this copy is all there is: kept")
	case undo.NotEmpty:
		return tr("the folder has files in it now: kept")
	case undo.NotInTrash:
		return tr("it is no longer in the trash (emptied, or brought back); on Windows look for it in the Recycle Bin")
	}
	if s.Err != nil {
		if errors.Is(s.Err, context.Canceled) {
			return tr("stopped")
		}
		return s.Err.Error()
	}
	return string(s.Reason)
}

// undoReport tells what undo did, "" when all of it was taken back.
func undoReport(res undo.Result) string {
	if len(res.Skipped) == 0 && len(res.Lost) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, tr("Taken back: %d."), res.Done)
	if len(res.Skipped) > 0 {
		b.WriteString("\n\n" + fmt.Sprintf(tr("Left as it is: %d."), len(res.Skipped)) + "\n")
		for i, s := range res.Skipped {
			if i == 30 {
				fmt.Fprintf(&b, tr("… and %d more"), len(res.Skipped)-i)
				break
			}
			b.WriteString("• ")
			if s.Path != "" {
				b.WriteString(s.Path + ": ")
			}
			b.WriteString(undoReason(s) + "\n")
		}
	}
	if len(res.Lost) > 0 {
		b.WriteString("\n" + fmt.Sprintf(tr("Written over by the operation, their earlier content cannot be brought back: %d."), len(res.Lost)) + "\n")
		for i, p := range res.Lost {
			if i == 10 {
				fmt.Fprintf(&b, tr("… and %d more"), len(res.Lost)-i)
				break
			}
			b.WriteString("• " + p + "\n")
		}
	}
	return strings.TrimSpace(b.String())
}

// undoLast takes the newest operation back, after asking.
func (a *App) undoLast() {
	r, ok := a.undo.Last()
	if !ok {
		a.info(tr("Undo"), tr("Nothing to undo. TwinFM remembers the renames, moves, copies, new folders and the trash of local files since it was started."))
		return
	}
	confirm(a.win, tr("Undo"), undoQuestion(r), tr("Undo"), func(yes bool) {
		if !yes {
			a.focusActive()
			return
		}
		// the same one still the newest: taken out at once, so a second
		// Ctrl+Z cannot take it back twice
		if cur, ok := a.undo.Last(); !ok || !cur.At.Equal(r.At) || cur.Kind != r.Kind {
			return
		}
		r, _ = a.undo.Take()
		var res undo.Result
		a.runJob(tr("Undoing"), func(ctx context.Context, pr *ops.Progress) error {
			res = undo.Undo(ctx, r, pr)
			return nil
		}, func(error) {
			a.refreshBoth()
			if s := undoReport(res); s != "" {
				a.info(tr("Undo"), s)
			} else {
				a.setStatusNote(fmt.Sprintf(tr("Undone: %d change(s) taken back"), res.Done))
			}
		})
	})
}

// madeDirs lists the folders MkdirAll will make for p, the outer first.
func madeDirs(p string) []string {
	var out []string
	for q := p; ; {
		if _, err := os.Lstat(q); err == nil {
			break
		}
		out = append([]string{q}, out...)
		parent := filepath.Dir(q)
		if parent == q {
			break
		}
		q = parent
	}
	return out
}
