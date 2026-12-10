package ui

import (
	"context"
	"fmt"
	"os"

	"twinfm/internal/gitstat"
	"twinfm/internal/vfs"
)

// gitIndex marks a side of a comparison as a file in the git index.
type gitIndex struct {
	root, path string
	isNew      bool // not in HEAD: emptied, it leaves the index
}

// gitHunks shows the file's changes not staged yet (index ↔ working copy),
// to stage them one by one; I switches to the staged ones (HEAD ↔ index).
func (a *App) gitHunks() {
	p := a.activePanel()
	t := p.tab()
	e, ok := t.current()
	if !ok || e.IsDir || e.Name == ".." {
		a.info(tr("Stage by parts"), tr("Put the cursor on a file."))
		return
	}
	st, _, err := a.gitTargets()
	if err != nil {
		a.showError(err)
		return
	}
	vpath := t.fs.Join(t.path, e.Name)
	a.openHunks(st.Root, t.fs, vpath, t.fs.(*vfs.Local).LocalPath(vpath), false)
}

func (a *App) openHunks(root string, fs vfs.FS, vpath, path string, staged bool) {
	name := vfs.Base(vpath)
	a.runQuick(tr("Reading…"), func() (func(), error) {
		ctx := context.Background()
		head, inHead, err := gitstat.Show(ctx, root, "HEAD", path)
		if err != nil {
			return nil, err
		}
		idx, inIndex, err := gitstat.Show(ctx, root, ":", path)
		if err != nil {
			return nil, err
		}
		if !inIndex {
			idx = nil
		}
		gi := &gitIndex{root: root, path: path, isNew: !inHead}
		idxSide := diffSource{title: name + tr(" (staged)"), data: idx, writable: true, index: gi}
		var left, right diffSource
		if staged {
			title := name + " @ HEAD"
			if !inHead {
				title = name + tr(" (not in HEAD)")
			}
			left, right = diffSource{title: title, data: head}, idxSide
		} else {
			cur, err := readText(fs, vpath)
			if err != nil {
				if _, serr := os.Stat(path); serr == nil {
					return nil, err
				}
				return nil, fmt.Errorf(tr("%s is deleted: stage the deletion with Ctrl+Shift+Insert"), name)
			}
			if !inIndex { // not tracked yet: the index side starts as HEAD's (empty)
				idxSide.data = head
			}
			left, right = idxSide, diffSource{fs: fs, path: vpath, title: name + tr(" (working copy)"), data: cur, writable: true}
		}
		if isBinary(left.data) || isBinary(right.data) {
			return nil, fmt.Errorf(tr("%s is not a text file"), name)
		}
		return func() {
			v := a.showDiff(left, right)
			v.flip = func() {
				if v.l.dirty || v.r.dirty {
					a.setStatusNote(tr("Save or undo the changes in the file first (Ctrl+S)"))
					return
				}
				v.frame.forceClose()
				a.openHunks(root, fs, vpath, path, !staged)
			}
			if len(v.hunks) == 0 {
				what := tr("Nothing of %s is waiting to be staged: I shows what is staged.")
				if staged {
					what = tr("Nothing of %s is staged: I shows the changes not staged.")
				}
				a.setStatusNote(fmt.Sprintf(what, name))
			}
			v.updateStatus()
		}, nil
	})
}

// moveHunkToIndex stages the current change (index on the left: the
// working copy's version goes into it) or unstages it (index on the right:
// HEAD's version goes back), and writes the index at once.
func (v *diffView) moveHunkToIndex(toRight bool) {
	if v.curHunk() < 0 {
		v.a.setStatusNote(tr("Put the cursor on a change first (N / P)"))
		return
	}
	v.copyHunk(toRight)
	side := v.l
	if toRight {
		side = v.r
	}
	if err := v.saveIndex(side); err != nil {
		v.a.showError(err)
		return
	}
	v.recompute()
	v.a.refreshBoth()
	if toRight {
		v.a.setStatusNote(tr("Unstaged"))
	} else {
		v.a.setStatusNote(tr("Staged"))
	}
}

// saveIndex writes an index side to the git index.
func (v *diffView) saveIndex(s *diffSide) error {
	gi := s.index
	remove := gi.isNew && len(s.lines) == 0 && v.r == s // all of a new file unstaged
	if err := gitstat.WriteIndex(context.Background(), gi.root, gi.path, []byte(s.text()), remove); err != nil {
		return err
	}
	s.dirty = false
	return nil
}
