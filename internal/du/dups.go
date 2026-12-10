package du

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"sort"

	"twinfm/internal/vfs"
)

// File is a file found while looking for duplicates.
type File struct {
	Path  string
	Entry vfs.Entry
}

// DupGroup is a set of files with the same contents.
type DupGroup struct {
	Size  int64
	Hash  string
	Files []File
}

// Wasted is the space the extra copies take.
func (g DupGroup) Wasted() int64 { return g.Size * int64(len(g.Files)-1) }

const headSize = 64 << 10

// FindDuplicates walks root and returns groups of identical files at least
// minSize bytes long, biggest waste first. Files are compared by size, then
// by a hash of their first 64 KiB, then by a hash of the whole file.
func FindDuplicates(ctx context.Context, f vfs.FS, root string, minSize int64, pr *Progress, hashed func(n, total int64)) ([]DupGroup, error) {
	bySize := map[int64][]File{}
	var walk func(dir string) error
	walk = func(dir string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		es, err := f.List(dir)
		if err != nil {
			return nil // unreadable folders are skipped
		}
		if pr != nil {
			pr.Dirs.Add(1)
		}
		for _, e := range es {
			if e.Name == "." || e.Name == ".." || e.IsLink {
				continue
			}
			p := f.Join(dir, e.Name)
			if e.IsDir {
				if err := walk(p); err != nil {
					return err
				}
				continue
			}
			if pr != nil {
				pr.Files.Add(1)
				pr.Bytes.Add(e.Size)
			}
			if e.Size >= max(minSize, 1) {
				bySize[e.Size] = append(bySize[e.Size], File{Path: p, Entry: e})
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	var total, done int64
	for _, fs := range bySize {
		if len(fs) > 1 {
			total += int64(len(fs))
		}
	}
	var groups []DupGroup
	for size, fs := range bySize {
		if len(fs) < 2 {
			continue
		}
		// quick pass over the first bytes, then the full contents
		byHead := map[string][]File{}
		for _, fl := range fs {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			h, err := hashFile(ctx, f, fl.Path, headSize)
			done++
			if hashed != nil {
				hashed(done, total)
			}
			if err != nil {
				continue
			}
			byHead[h] = append(byHead[h], fl)
		}
		for h, same := range byHead {
			if len(same) < 2 {
				continue
			}
			byFull := map[string][]File{}
			if size <= headSize {
				byFull[h] = same
			} else {
				for _, fl := range same {
					full, err := hashFile(ctx, f, fl.Path, -1)
					if err != nil {
						if ctx.Err() != nil {
							return nil, ctx.Err()
						}
						continue
					}
					byFull[full] = append(byFull[full], fl)
				}
			}
			for fh, g := range byFull {
				if len(g) > 1 {
					sort.Slice(g, func(i, j int) bool { return g[i].Path < g[j].Path })
					groups = append(groups, DupGroup{Size: size, Hash: fh, Files: g})
				}
			}
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Wasted() != groups[j].Wasted() {
			return groups[i].Wasted() > groups[j].Wasted()
		}
		return groups[i].Files[0].Path < groups[j].Files[0].Path
	})
	return groups, nil
}

func hashFile(ctx context.Context, f vfs.FS, p string, limit int64) (string, error) {
	r, err := f.Open(p)
	if err != nil {
		return "", err
	}
	defer r.Close()
	h := sha256.New()
	var src io.Reader = ctxReader{ctx, r}
	if limit > 0 {
		src = io.LimitReader(src, limit)
	}
	if _, err := io.Copy(h, src); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}
