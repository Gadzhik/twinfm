// Package backup reads restic repositories: their snapshots, and each
// snapshot as a read-only file system, so that files are seen and copied
// back with the panels. It runs the restic program; the password is
// given to it in its environment, never on the command line or on disk.
package backup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

var (
	ErrNoRestic      = errors.New("restic is not installed")
	ErrWrongPassword = errors.New("wrong password")
	ErrNoRepo        = errors.New("there is no restic repository there")
)

// Restic is a repository opened with its password.
type Restic struct {
	Bin      string // the restic program; "" = found on PATH
	Repo     string // a folder, sftp:…, s3:…, rest:… as restic takes it
	Password string
}

// Find returns the restic program on PATH, or "".
func Find() string {
	p, err := exec.LookPath("restic")
	if err != nil {
		return ""
	}
	return p
}

func (r *Restic) cmd(ctx context.Context, args ...string) (*exec.Cmd, error) {
	bin := r.Bin
	if bin == "" {
		if bin = Find(); bin == "" {
			return nil, ErrNoRestic
		}
	}
	c := exec.CommandContext(ctx, bin, append([]string{"--no-lock", "--quiet"}, args...)...)
	env := []string{}
	for _, e := range os.Environ() {
		// the user's own restic settings would pick another repository or
		// password than the ones given here
		if !strings.HasPrefix(e, "RESTIC_") {
			env = append(env, e)
		}
	}
	c.Env = append(env, "RESTIC_REPOSITORY="+r.Repo, "RESTIC_PASSWORD="+r.Password)
	platform.HideWindow(c) // no console window flashing on Windows
	return c, nil
}

// fail turns restic's error output into an error: its JSON exit_error
// message, or its last line.
func fail(err error, stderr []byte) error {
	var ee *exec.ExitError
	code := -1
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	}
	msg := ""
	for _, line := range bytes.Split(bytes.TrimSpace(stderr), []byte("\n")) {
		var m struct {
			MessageType string `json:"message_type"`
			Message     string `json:"message"`
		}
		if json.Unmarshal(line, &m) == nil && m.Message != "" {
			msg = m.Message
		} else if s := strings.TrimSpace(string(line)); s != "" {
			msg = s
		}
	}
	switch code {
	case 12:
		return ErrWrongPassword
	case 10:
		return ErrNoRepo
	}
	if msg == "" {
		return err
	}
	return errors.New(strings.TrimPrefix(msg, "Fatal: "))
}

// Snapshot is one backup.
type Snapshot struct {
	ID    string    `json:"id"`
	Short string    `json:"short_id"`
	Time  time.Time `json:"time"`
	Host  string    `json:"hostname"`
	User  string    `json:"username"`
	Paths []string  `json:"paths"`
	Tags  []string  `json:"tags"`
}

// Snapshots lists the repository's snapshots, newest first.
func (r *Restic) Snapshots(ctx context.Context) ([]Snapshot, error) {
	c, err := r.cmd(ctx, "snapshots", "--json")
	if err != nil {
		return nil, err
	}
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		return nil, fail(err, errb.Bytes())
	}
	var ss []Snapshot
	if err := json.Unmarshal(out.Bytes(), &ss); err != nil {
		return nil, fmt.Errorf("restic's answer: %w", err)
	}
	sort.SliceStable(ss, func(i, j int) bool { return ss[i].Time.After(ss[j].Time) })
	return ss, nil
}

// node is a line of "restic ls --json".
type node struct {
	Name        string    `json:"name"`
	Type        string    `json:"type"`
	Path        string    `json:"path"`
	Size        int64     `json:"size"`
	Mode        uint32    `json:"mode"`
	MTime       time.Time `json:"mtime"`
	LinkTarget  string    `json:"linktarget"` // not given by restic 0.18
	StructType  string    `json:"struct_type"`
	MessageType string    `json:"message_type"`
}

// SnapshotFS is a snapshot as a read-only file system; paths are the
// ones that were backed up ("/home/me/…", "/C/Users/…" on Windows).
type SnapshotFS struct {
	r    *Restic
	snap Snapshot
	mu   sync.Mutex
	dirs map[string][]vfs.Entry // folder → its entries
	all  map[string]vfs.Entry   // path → entry
	link map[string]string      // a link's path → its target, as stored
}

// Open lists the whole snapshot once (restic ls).
func (r *Restic) Open(ctx context.Context, s Snapshot) (*SnapshotFS, error) {
	c, err := r.cmd(ctx, "ls", "--json", s.ID)
	if err != nil {
		return nil, err
	}
	var errb bytes.Buffer
	c.Stderr = &errb
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	f := &SnapshotFS{r: r, snap: s, dirs: map[string][]vfs.Entry{"/": nil}, all: map[string]vfs.Entry{"/": {Name: "/", IsDir: true, Mode: fs.ModeDir | 0o755}}, link: map[string]string{}}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var n node
		if json.Unmarshal(sc.Bytes(), &n) != nil || (n.StructType != "node" && n.MessageType != "node") || n.Path == "" {
			continue
		}
		e := vfs.Entry{Name: n.Name, Size: n.Size, Mode: fs.FileMode(n.Mode), ModTime: n.MTime, IsDir: n.Type == "dir", IsLink: n.Type == "symlink"}
		if e.IsDir {
			e.Size = 0
			if _, ok := f.dirs[n.Path]; !ok {
				f.dirs[n.Path] = nil
			}
		}
		f.all[n.Path] = e
		if e.IsLink {
			f.link[n.Path] = n.LinkTarget
		}
		parent := vfs.SlashParent(n.Path)
		f.dirs[parent] = append(f.dirs[parent], e)
	}
	if err := c.Wait(); err != nil {
		return nil, fail(err, errb.Bytes())
	}
	return f, sc.Err()
}

// Start is the folder to show first: the one backed up, if one.
func (f *SnapshotFS) Start() string {
	if len(f.snap.Paths) == 1 {
		p := vfs.FromOS(f.snap.Paths[0])
		if !strings.HasPrefix(p, "/") { // C:/Users → /C/Users, as restic keeps it
			p = "/" + strings.Replace(p, ":", "", 1)
		}
		if _, ok := f.dirs[p]; ok {
			return p
		}
	}
	return "/"
}

func (f *SnapshotFS) Snapshot() Snapshot { return f.snap }

func (f *SnapshotFS) Scheme() string { return "restic" }
func (f *SnapshotFS) ID() string     { return "restic://" + f.r.Repo + "#" + f.snap.Short }
func (f *SnapshotFS) Label() string {
	return f.snap.Short + " " + f.snap.Time.Local().Format("2006-01-02 15:04")
}
func (f *SnapshotFS) ReadOnly() bool             { return true }
func (f *SnapshotFS) Close() error               { return nil }
func (f *SnapshotFS) Join(elem ...string) string { return vfs.SlashJoin(elem...) }
func (f *SnapshotFS) Parent(p string) string     { return vfs.SlashParent(p) }
func (f *SnapshotFS) Root(string) string         { return "/" }

func (f *SnapshotFS) List(dir string) ([]vfs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	es, ok := f.dirs[vfs.SlashJoin(dir)]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return append([]vfs.Entry(nil), es...), nil
}

func (f *SnapshotFS) Stat(p string) (vfs.Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.all[vfs.SlashJoin(p)]
	if !ok {
		return vfs.Entry{}, fs.ErrNotExist
	}
	return e, nil
}

// dumpReader is a file read out of the snapshot by "restic dump".
type dumpReader struct {
	io.ReadCloser
	c      *exec.Cmd
	cancel context.CancelFunc
	errb   *bytes.Buffer
	read   bool // read to the end
}

func (d *dumpReader) Read(b []byte) (int, error) {
	n, err := d.ReadCloser.Read(b)
	if err == io.EOF {
		d.read = true
		if werr := d.c.Wait(); werr != nil {
			return n, fail(werr, d.errb.Bytes())
		}
		d.c = nil
	}
	return n, err
}

func (d *dumpReader) Close() error {
	if d.c != nil { // closed early: stop restic
		d.cancel()
		_ = d.c.Wait()
	}
	d.cancel()
	return nil
}

func (f *SnapshotFS) Open(p string) (io.ReadCloser, error) {
	e, err := f.Stat(p)
	if err != nil {
		return nil, err
	}
	p = vfs.SlashJoin(p)
	// restic dumps only files: a link is read as the file it points to
	// in the snapshot, as copying from the disk follows links
	for hops := 0; e.IsLink; hops++ {
		t, err := f.linkTarget(p)
		if err != nil {
			return nil, err
		}
		if hops == 16 || t == "" {
			return nil, fmt.Errorf("%s: a link that leads nowhere", vfs.Base(p))
		}
		if !strings.HasPrefix(t, "/") {
			t = vfs.SlashParent(p) + "/" + t
		}
		p = path.Clean(t)
		if e, err = f.Stat(p); err != nil {
			return nil, fmt.Errorf("%s: a link to %s, which is not in the snapshot", vfs.Base(p), t)
		}
	}
	if e.IsDir {
		return nil, fmt.Errorf("%s is a folder", p)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c, err := f.r.cmd(ctx, "dump", f.snap.ID, vfs.SlashJoin(p))
	if err != nil {
		cancel()
		return nil, err
	}
	errb := &bytes.Buffer{}
	c.Stderr = errb
	out, err := c.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := c.Start(); err != nil {
		cancel()
		return nil, err
	}
	return &dumpReader{ReadCloser: out, c: c, cancel: cancel, errb: errb}, nil
}

// linkTarget is where the link p points. restic's JSON listing leaves it
// out, so the long listing of the link's folder is read: "… p -> target".
func (f *SnapshotFS) linkTarget(p string) (string, error) {
	f.mu.Lock()
	t, ok := f.link[p]
	f.mu.Unlock()
	if ok && t != "" {
		return t, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c, err := f.r.cmd(ctx, "ls", "-l", f.snap.ID, vfs.SlashParent(p))
	if err != nil {
		return "", err
	}
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		return "", fail(err, errb.Bytes())
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, line := range strings.Split(out.String(), "\n") {
		if !strings.HasPrefix(line, "L") {
			continue
		}
		// the link's path is known, so a name with " -> " in it is no trouble
		for lp := range f.link {
			if i := strings.Index(line, " "+lp+" -> "); i >= 0 && vfs.SlashParent(lp) == vfs.SlashParent(p) {
				f.link[lp] = line[i+len(lp)+5:]
			}
		}
	}
	return f.link[p], nil
}

func (f *SnapshotFS) Create(string) (io.WriteCloser, error) { return nil, vfs.ErrReadOnly }
func (f *SnapshotFS) Mkdir(string) error                    { return vfs.ErrReadOnly }
func (f *SnapshotFS) Remove(string) error                   { return vfs.ErrReadOnly }
func (f *SnapshotFS) Rename(string, string) error           { return vfs.ErrReadOnly }
