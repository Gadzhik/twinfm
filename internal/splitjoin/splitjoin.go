// Package splitjoin cuts a big file into parts of a given size and puts
// them together again, the way Total Commander does it: name.001,
// name.002… and name.crc with the name, the size and the CRC-32 of the
// whole, so Total Commander and 7-Zip join them too, and a join knows
// when a part is missing or damaged.
package splitjoin

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Tr translates the error texts; the UI sets it.
var Tr = func(s string) string { return s }

// Progress hears the bytes done.
type Progress func(done int64)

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

type counter struct {
	w    io.Writer
	n    int64
	tell Progress
}

func (c *counter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.n += int64(n)
	if c.tell != nil {
		c.tell(c.n)
	}
	return n, err
}

// ParseSize reads "100M", "4095 MB", "1.5G", "700m", "25000k", "123" (bytes).
func ParseSize(s string) (int64, error) {
	s = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
	s = strings.TrimSuffix(strings.TrimSuffix(s, "IB"), "B")
	mul := int64(1)
	switch {
	case strings.HasSuffix(s, "K"):
		mul, s = 1<<10, strings.TrimSuffix(s, "K")
	case strings.HasSuffix(s, "M"):
		mul, s = 1<<20, strings.TrimSuffix(s, "M")
	case strings.HasSuffix(s, "G"):
		mul, s = 1<<30, strings.TrimSuffix(s, "G")
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
	if err != nil || f <= 0 {
		return 0, fmt.Errorf("not a size: %q", s)
	}
	return int64(f * float64(mul)), nil
}

func partName(base string, i int) string { return fmt.Sprintf("%s.%03d", base, i) }

// Split cuts file into parts of size bytes in dir: file.001, … and
// file.crc. Nothing is written over: when a part's name is taken, it
// stops before writing anything. It gives the parts' names.
func Split(ctx context.Context, file, dir string, size int64, tell Progress) ([]string, error) {
	if size <= 0 {
		return nil, errors.New(Tr("the part size must be more than 0"))
	}
	st, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, errors.New(Tr("a folder cannot be split: pack it into an archive first"))
	}
	n := int((st.Size() + size - 1) / size)
	if n < 2 {
		return nil, fmt.Errorf(Tr("%s is not bigger than one part"), filepath.Base(file))
	}
	if n > 999 {
		return nil, fmt.Errorf(Tr("that makes %d parts: choose bigger parts (999 at most)"), n)
	}
	base := filepath.Join(dir, filepath.Base(file))
	names := []string{}
	for i := 1; i <= n; i++ {
		names = append(names, partName(base, i))
	}
	crcName := base + ".crc"
	for _, p := range append(append([]string{}, names...), crcName) {
		if _, err := os.Lstat(p); err == nil {
			return nil, fmt.Errorf(Tr("%s is already there"), filepath.Base(p))
		}
	}
	in, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	h := crc32.NewIEEE()
	src := io.TeeReader(ctxReader{ctx, bufio.NewReaderSize(in, 1<<20)}, h)
	var done int64
	fail := func(err error) ([]string, error) {
		for _, p := range names {
			os.Remove(p)
		}
		os.Remove(crcName)
		return nil, err
	}
	for _, p := range names {
		out, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return fail(err)
		}
		c := &counter{w: out, tell: func(k int64) {
			if tell != nil {
				tell(done + k)
			}
		}}
		k, err := io.CopyN(c, src, size)
		if cerr := out.Close(); err == nil || err == io.EOF {
			if cerr != nil {
				err = cerr
			}
		}
		done += k
		if err != nil && err != io.EOF {
			return fail(err)
		}
	}
	crc := fmt.Sprintf("filename=%s\r\nsize=%d\r\ncrc32=%08X\r\n", filepath.Base(file), st.Size(), h.Sum32())
	if err := os.WriteFile(crcName, []byte(crc), 0o644); err != nil {
		return fail(err)
	}
	return append(names, crcName), nil
}

// Check is what a .crc file says.
type Check struct {
	Name string
	Size int64
	CRC  uint32
	Has  bool // a .crc was found
}

func readCheck(p string) Check {
	b, err := os.ReadFile(p)
	if err != nil {
		return Check{}
	}
	c := Check{Has: true, Size: -1}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok {
			continue
		}
		switch strings.ToLower(k) {
		case "filename":
			c.Name = v
		case "size":
			c.Size, _ = strconv.ParseInt(v, 10, 64)
		case "crc32":
			x, _ := strconv.ParseUint(v, 16, 32)
			c.CRC = uint32(x)
		}
	}
	return c
}

// Parts finds the parts of a split file from any one of them (or the
// .crc): name.001, name.002… in a row, and the .crc next to them.
func Parts(any string) (parts []string, check Check, err error) {
	dir, name := filepath.Split(any)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if _, err := strconv.Atoi(strings.TrimPrefix(ext, ".")); err != nil && !strings.EqualFold(ext, ".crc") {
		return nil, Check{}, fmt.Errorf(Tr("%s is not a part (name.001, name.002…)"), name)
	}
	stem := filepath.Join(dir, base)
	for i := 1; ; i++ {
		p := partName(stem, i)
		if _, err := os.Stat(p); err != nil {
			break
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return nil, Check{}, fmt.Errorf(Tr("%s is missing"), filepath.Base(partName(stem, 1)))
	}
	check = readCheck(stem + ".crc")
	if check.Name == "" {
		check.Name = filepath.Base(stem)
	}
	return parts, check, nil
}

// Join puts the parts together into dir under the name the .crc gives
// (or the parts' name), a free name when that one is taken. With a .crc
// the size and CRC-32 are checked, and a whole that does not match is
// not kept. It gives the file written.
func Join(ctx context.Context, anyPart, dir string, tell Progress) (string, error) {
	parts, check, err := Parts(anyPart)
	if err != nil {
		return "", err
	}
	out := Free(filepath.Join(dir, JoinedName(check)))
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	h := crc32.NewIEEE()
	c := &counter{w: io.MultiWriter(f, h), tell: tell}
	bw := bufio.NewWriterSize(c, 1<<20)
	fail := func(err error) (string, error) {
		f.Close()
		os.Remove(out)
		return "", err
	}
	for _, p := range parts {
		in, err := os.Open(p)
		if err != nil {
			return fail(err)
		}
		_, err = io.Copy(bw, ctxReader{ctx, in})
		in.Close()
		if err != nil {
			return fail(err)
		}
	}
	if err := bw.Flush(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(out)
		return "", err
	}
	if check.Has {
		if check.Size >= 0 && c.n != check.Size {
			os.Remove(out)
			return "", fmt.Errorf(Tr("the parts make %d bytes, the .crc says %d: a part is missing or cut short"), c.n, check.Size)
		}
		if h.Sum32() != check.CRC {
			os.Remove(out)
			return "", errors.New(Tr("the CRC-32 does not match the .crc: a part is damaged"))
		}
	}
	return out, nil
}

// JoinedName is the name a join writes (before a taken name gets " (2)"):
// the .crc's, never a path from it.
func JoinedName(c Check) string {
	name := filepath.Base(c.Name)
	if name == "." || name == string(filepath.Separator) || name == "" {
		name = "joined"
	}
	return name
}

// Free is want, or "name (2).ext"… when want is taken.
func Free(want string) string {
	if _, err := os.Lstat(want); errors.Is(err, os.ErrNotExist) {
		return want
	}
	ext := filepath.Ext(want)
	b := strings.TrimSuffix(want, ext)
	for i := 2; ; i++ {
		p := fmt.Sprintf("%s (%d)%s", b, i, ext)
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
	}
}
