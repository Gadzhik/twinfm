// Package du measures disk usage: a size tree of a folder, a squarified
// treemap layout of it, and duplicate files.
package du

import (
	"context"
	"sort"
	"sync/atomic"

	"twinfm/internal/vfs"
)

// Node is a file or folder with its total size.
type Node struct {
	Name     string
	Size     int64 // files: own size; folders: everything inside
	Files    int64 // files inside (1 for a file)
	IsDir    bool
	Children []*Node // folders: biggest first
	Parent   *Node
	Err      error // a folder that could not be read
}

// Path returns the node's path below the scanned root, joined with join.
func (n *Node) Path(root string, join func(...string) string) string {
	var parts []string
	for x := n; x != nil && x.Parent != nil; x = x.Parent {
		parts = append([]string{x.Name}, parts...)
	}
	return join(append([]string{root}, parts...)...)
}

// Progress counts what a scan has seen so far (safe to read while it runs).
type Progress struct {
	Files atomic.Int64
	Dirs  atomic.Int64
	Bytes atomic.Int64
}

// Scan builds the size tree of dir. Links to folders are not followed;
// unreadable folders keep their error and count as empty.
func Scan(ctx context.Context, f vfs.FS, dir string, pr *Progress) (*Node, error) {
	root := &Node{Name: vfs.Base(dir), IsDir: true}
	if err := scan(ctx, f, dir, root, pr); err != nil {
		return nil, err
	}
	return root, nil
}

func scan(ctx context.Context, f vfs.FS, dir string, n *Node, pr *Progress) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	es, err := f.List(dir)
	if err != nil {
		n.Err = err
		return nil
	}
	if pr != nil {
		pr.Dirs.Add(1)
	}
	for _, e := range es {
		if e.Name == "." || e.Name == ".." {
			continue
		}
		c := &Node{Name: e.Name, IsDir: e.IsDir && !e.IsLink, Parent: n}
		if c.IsDir {
			if err := scan(ctx, f, f.Join(dir, e.Name), c, pr); err != nil {
				return err
			}
		} else {
			c.Size, c.Files = e.Size, 1
			if pr != nil {
				pr.Files.Add(1)
				pr.Bytes.Add(e.Size)
			}
		}
		n.Size += c.Size
		n.Files += c.Files
		n.Children = append(n.Children, c)
	}
	sort.SliceStable(n.Children, func(i, j int) bool { return n.Children[i].Size > n.Children[j].Size })
	return nil
}

// Rect is a laid-out tile.
type Rect struct {
	X, Y, W, H float64
	Index      int // index into the sizes given to Squarify
}

// Squarify lays out sizes (biggest first) in the rectangle so that tiles are
// as square as possible (Bruls, Huizing, van Wijk). Zero sizes get no tile.
func Squarify(sizes []int64, x, y, w, h float64) []Rect {
	var total float64
	idx := make([]int, 0, len(sizes))
	for i, s := range sizes {
		if s > 0 {
			total += float64(s)
			idx = append(idx, i)
		}
	}
	if total == 0 || w <= 0 || h <= 0 {
		return nil
	}
	sort.SliceStable(idx, func(a, b int) bool { return sizes[idx[a]] > sizes[idx[b]] })
	scale := w * h / total
	area := func(i int) float64 { return float64(sizes[i]) * scale }
	var out []Rect
	for len(idx) > 0 {
		short := min(w, h)
		// grow the row while the worst aspect ratio improves
		row := []int{idx[0]}
		sum := area(idx[0])
		best := worst(row, sum, short, area)
		for k := 1; k < len(idx); k++ {
			s2 := sum + area(idx[k])
			cand := append(row[:len(row):len(row)], idx[k])
			if r := worst(cand, s2, short, area); r <= best {
				row, sum, best = cand, s2, r
			} else {
				break
			}
		}
		idx = idx[len(row):]
		// place the row along the short side
		thick := sum / short
		pos := 0.0
		for _, i := range row {
			l := area(i) / thick
			if w >= h { // column at the left
				out = append(out, Rect{X: x, Y: y + pos, W: thick, H: l, Index: i})
			} else { // row at the top
				out = append(out, Rect{X: x + pos, Y: y, W: l, H: thick, Index: i})
			}
			pos += l
		}
		if w >= h {
			x += thick
			w -= thick
		} else {
			y += thick
			h -= thick
		}
	}
	return out
}

func worst(row []int, sum, short float64, area func(int) float64) float64 {
	maxA, minA := 0.0, -1.0
	for _, i := range row {
		a := area(i)
		maxA = max(maxA, a)
		if minA < 0 || a < minA {
			minA = a
		}
	}
	s2, w2 := sum*sum, short*short
	return max(w2*maxA/s2, s2/(w2*minA))
}
