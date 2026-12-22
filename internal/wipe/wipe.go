// Package wipe deletes files so that their content is harder to get
// back: each is overwritten with random bytes, written out to the disk,
// renamed to a random name and then deleted. How much that helps depends
// on where the file lies, and Assess tells it plainly: a copy-on-write
// file system (btrfs, ZFS…) writes the new bytes elsewhere and keeps the
// old ones, an SSD decides itself where a write goes, a server keeps its
// own copies. Copies elsewhere (backups, the trash, the cloud, versions
// an editor kept) are never reached.
package wipe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

var (
	// ErrLinked: the file has other names (hard links); overwritten, it
	// would change under them too, and deleted it would stay there.
	ErrLinked = errors.New("the file has other names (hard links)")
	// ErrNotFile: not a regular file, folder or link (a device, a pipe).
	ErrNotFile = errors.New("not a regular file")
)

// Result tells what was done.
type Result struct {
	Files   int // overwritten and deleted
	Links   int // links deleted, not followed
	Folders int // emptied folders deleted
	Bytes   int64
	Skipped []Skip
}

// Skip is a file left as it is.
type Skip struct {
	Path string
	Err  error
}

// afterOverwrite lets a test look at a file between the overwriting and
// the deleting
var afterOverwrite func(path string)

// Paths deletes files and folders (a folder with all it holds). progress
// hears the bytes overwritten.
func Paths(ctx context.Context, paths []string, progress func(n int64)) (Result, error) {
	var r Result
	for _, p := range paths {
		if err := one(ctx, p, &r, progress); err != nil {
			return r, err
		}
	}
	return r, nil
}

// one deletes a path; only a stop (ctx) is returned, other errors are
// kept in r.Skipped
func one(ctx context.Context, p string, r *Result, progress func(n int64)) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	fi, err := os.Lstat(p)
	if err != nil {
		r.Skipped = append(r.Skipped, Skip{p, err})
		return nil
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		// the link only: what it points at is another file
		if err := os.Remove(p); err != nil {
			r.Skipped = append(r.Skipped, Skip{p, err})
		} else {
			r.Links++
		}
	case fi.IsDir():
		es, err := os.ReadDir(p)
		if err != nil {
			r.Skipped = append(r.Skipped, Skip{p, err})
			return nil
		}
		names := make([]string, 0, len(es))
		for _, e := range es {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, n := range names {
			if err := one(ctx, filepath.Join(p, n), r, progress); err != nil {
				return err
			}
		}
		if err := os.Remove(p); err != nil {
			// something in it was left: said with that file already
			if es, _ := os.ReadDir(p); len(es) == 0 {
				r.Skipped = append(r.Skipped, Skip{p, err})
			}
		} else {
			r.Folders++
		}
	case fi.Mode().IsRegular():
		n, err := file(ctx, p, fi, progress)
		r.Bytes += n
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r.Skipped = append(r.Skipped, Skip{p, err})
		} else {
			r.Files++
		}
	default:
		r.Skipped = append(r.Skipped, Skip{p, ErrNotFile})
	}
	return nil
}

func file(ctx context.Context, p string, fi os.FileInfo, progress func(n int64)) (int64, error) {
	if links(p, fi) > 1 {
		return 0, ErrLinked
	}
	if fi.Mode().Perm()&0o200 == 0 {
		// a read-only file of ours (Windows: the read-only attribute)
		if err := os.Chmod(p, fi.Mode().Perm()|0o200); err != nil {
			return 0, err
		}
	}
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err != nil {
		return 0, err
	}
	n, err := overwrite(ctx, f, fi.Size(), progress)
	if err == nil {
		err = f.Sync() // to the disk, not only the cache
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, err
	}
	if afterOverwrite != nil {
		afterOverwrite(p)
	}
	// the name goes too: renamed to a random one first
	gone := p
	if q, err := randomName(p); err == nil && os.Rename(p, q) == nil {
		gone = q
	}
	if err := os.Truncate(gone, 0); err != nil {
		return n, err
	}
	return n, os.Remove(gone)
}

func overwrite(ctx context.Context, f *os.File, size int64, progress func(n int64)) (int64, error) {
	buf := make([]byte, 1<<20)
	var done int64
	for done < size {
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		k := int(min(int64(len(buf)), size-done))
		if _, err := io.ReadFull(rand.Reader, buf[:k]); err != nil {
			return done, err
		}
		w, err := f.WriteAt(buf[:k], done)
		done += int64(w)
		if progress != nil {
			progress(int64(w))
		}
		if err != nil {
			return done, err
		}
	}
	return done, nil
}

func randomName(p string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	q := filepath.Join(filepath.Dir(p), hex.EncodeToString(b))
	if _, err := os.Lstat(q); err == nil {
		return "", os.ErrExist
	}
	return q, nil
}

// Size counts the bytes Paths will overwrite (links are not followed).
func Size(paths []string) (files int, bytes int64) {
	for _, p := range paths {
		filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
				files++
				bytes += fi.Size()
			}
			return nil
		})
	}
	return files, bytes
}
