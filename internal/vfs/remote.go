package vfs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// ConnParams describes a remote connection.
type ConnParams struct {
	Name    string `json:"name"`
	Proto   string `json:"proto"` // "sftp" or "ftp"
	Host    string `json:"host"`
	Port    int    `json:"port"`
	User    string `json:"user"`
	KeyFile string `json:"key_file,omitempty"`
	// KeyFiles are more private keys to try (IdentityFile lines of
	// ~/.ssh/config); with KeyFile or these, the default keys are not tried
	KeyFiles []string `json:"key_files,omitempty"`
	// Jumps are the hosts to go through, in order (ProxyJump)
	Jumps    []ConnParams `json:"jumps,omitempty"`
	Dir      string       `json:"dir,omitempty"`
	Password string       `json:"-"`
	TLS      bool         `json:"tls,omitempty"`    // explicit FTPS / https WebDAV
	Share    string       `json:"share,omitempty"`  // SMB share, S3 bucket or WebDAV path
	Region   string       `json:"region,omitempty"` // S3 region
}

// Addr returns host:port with protocol defaults applied.
func (c ConnParams) Addr() string {
	port := c.Port
	if port == 0 {
		if c.Proto == "ftp" {
			port = 21
		} else {
			port = 22
		}
	}
	return net.JoinHostPort(c.Host, strconv.Itoa(port))
}

// HostKeyPrompt asks the user whether to trust an unknown host key.
type HostKeyPrompt func(host, fingerprint string, changed bool) bool

// ---------------------------------------------------------------- SFTP

// SFTP is a file system on a remote host reachable via SSH.
type SFTP struct {
	params ConnParams
	ssh    *ssh.Client
	c      *sftp.Client
	home   string
}

func knownHostsPath() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".ssh", "known_hosts")
}

func hostKeyCallback(prompt HostKeyPrompt) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		khPath := knownHostsPath()
		if _, err := os.Stat(khPath); err == nil {
			cb, err := knownhosts.New(khPath)
			if err == nil {
				err = cb(hostname, remote, key)
				if err == nil {
					return nil
				}
				var ke *knownhosts.KeyError
				if errors.As(err, &ke) && len(ke.Want) > 0 {
					// key changed: possible MITM
					if prompt == nil || !prompt(hostname, ssh.FingerprintSHA256(key), true) {
						return fmt.Errorf("host key for %s has changed", hostname)
					}
					return nil
				}
			}
		}
		if prompt == nil || !prompt(hostname, ssh.FingerprintSHA256(key), false) {
			return errors.New("host key rejected")
		}
		_ = os.MkdirAll(filepath.Dir(khPath), 0o700)
		f, err := os.OpenFile(khPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintln(f, knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key))
			f.Close()
		}
		return nil
	}
}

func sshAuth(p ConnParams) []ssh.AuthMethod {
	var methods []ssh.AuthMethod
	var signers []ssh.Signer
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if conn, err := net.Dial("unix", sock); err == nil {
			if s, err := agent.NewClient(conn).Signers(); err == nil {
				signers = append(signers, s...)
			}
		}
	}
	keyFiles := append([]string(nil), p.KeyFiles...)
	if p.KeyFile != "" {
		keyFiles = append([]string{p.KeyFile}, keyFiles...)
	}
	if len(keyFiles) == 0 {
		h, _ := os.UserHomeDir()
		for _, n := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			keyFiles = append(keyFiles, filepath.Join(h, ".ssh", n))
		}
	}
	for _, kf := range keyFiles {
		data, err := os.ReadFile(kf)
		if err != nil {
			continue
		}
		s, err := ssh.ParsePrivateKey(data)
		if err != nil {
			var pp *ssh.PassphraseMissingError
			if errors.As(err, &pp) && p.Password != "" {
				s, err = ssh.ParsePrivateKeyWithPassphrase(data, []byte(p.Password))
			}
		}
		if err == nil {
			signers = append(signers, s)
		}
	}
	if len(signers) > 0 {
		methods = append(methods, ssh.PublicKeys(signers...))
	}
	if p.Password != "" {
		methods = append(methods, ssh.Password(p.Password))
		methods = append(methods, ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
			ans := make([]string, len(qs))
			for i := range qs {
				ans[i] = p.Password
			}
			return ans, nil
		}))
	}
	return methods
}

func clientConfig(p ConnParams, prompt HostKeyPrompt) *ssh.ClientConfig {
	return &ssh.ClientConfig{
		User:            p.User,
		Auth:            sshAuth(p),
		HostKeyCallback: hostKeyCallback(prompt),
		Timeout:         15 * time.Second,
	}
}

// DialSSH connects to an SSH server, through its jump hosts when it has
// them (each checked against known_hosts like the server itself).
func DialSSH(p ConnParams, prompt HostKeyPrompt) (*ssh.Client, error) {
	hops := append(append([]ConnParams(nil), p.Jumps...), p)
	c, err := ssh.Dial("tcp", hops[0].Addr(), clientConfig(hops[0], prompt))
	if err != nil {
		if len(hops) > 1 {
			return nil, fmt.Errorf("jump host %s: %w", hops[0].Addr(), err)
		}
		return nil, err
	}
	for i, h := range hops[1:] {
		conn, err := c.Dial("tcp", h.Addr())
		if err != nil {
			c.Close()
			return nil, fmt.Errorf("%s from %s: %w", h.Addr(), hops[i].Addr(), err)
		}
		cc, chans, reqs, err := ssh.NewClientConn(conn, h.Addr(), clientConfig(h, prompt))
		if err != nil {
			conn.Close()
			c.Close()
			return nil, err
		}
		next := ssh.NewClient(cc, chans, reqs)
		prev := c
		go func() { next.Wait(); prev.Close() }() // the hop goes with the client through it
		c = next
	}
	return c, nil
}

// DialSFTP connects to an SFTP server.
func DialSFTP(p ConnParams, prompt HostKeyPrompt) (*SFTP, error) {
	sc, err := DialSSH(p, prompt)
	if err != nil {
		return nil, err
	}
	c, err := sftp.NewClient(sc, sftp.UseConcurrentReads(true), sftp.UseConcurrentWrites(true))
	if err != nil {
		sc.Close()
		return nil, err
	}
	home, err := c.Getwd()
	if err != nil || home == "" {
		home = "/"
	}
	return &SFTP{params: p, ssh: sc, c: c, home: home}, nil
}

func (s *SFTP) Scheme() string { return "sftp" }
func (s *SFTP) ID() string     { return "sftp://" + s.params.User + "@" + s.params.Addr() }
func (s *SFTP) Label() string  { return s.params.Host }
func (s *SFTP) ReadOnly() bool { return false }
func (s *SFTP) Home() string   { return s.home }
func (s *SFTP) Close() error {
	s.c.Close()
	return s.ssh.Close()
}

func (s *SFTP) List(dir string) ([]Entry, error) {
	fis, err := s.c.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(fis))
	for _, fi := range fis {
		e := entryFromInfo(fi.Name(), fi)
		if e.IsLink {
			if t, err := s.c.Stat(s.Join(dir, fi.Name())); err == nil {
				e.IsDir = t.IsDir()
			}
		}
		out = append(out, e)
	}
	return out, nil
}

func (s *SFTP) Stat(p string) (Entry, error) {
	fi, err := s.c.Lstat(p)
	if err != nil {
		return Entry{}, err
	}
	e := entryFromInfo(Base(p), fi)
	if e.IsLink {
		if t, err := s.c.Stat(p); err == nil {
			e.IsDir = t.IsDir()
		}
	}
	return e, nil
}

func (s *SFTP) Open(p string) (io.ReadCloser, error) { return s.c.Open(p) }
func (s *SFTP) Create(p string) (io.WriteCloser, error) {
	return s.c.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
}
func (s *SFTP) Mkdir(p string) error { return s.c.Mkdir(p) }
func (s *SFTP) Remove(p string) error {
	e, err := s.Stat(p)
	if err == nil && e.IsDir && !e.IsLink {
		return s.c.RemoveDirectory(p)
	}
	return s.c.Remove(p)
}
func (s *SFTP) Rename(from, to string) error {
	if err := s.c.PosixRename(from, to); err != nil {
		return s.c.Rename(from, to)
	}
	return nil
}
func (s *SFTP) Chmod(p string, mode fs.FileMode) error { return s.c.Chmod(p, mode) }
func (s *SFTP) Join(elem ...string) string             { return SlashJoin(elem...) }
func (s *SFTP) Parent(p string) string                 { return SlashParent(p) }
func (s *SFTP) Root(string) string                     { return "/" }

// ---------------------------------------------------------------- FTP

// FTP is a file system on an FTP server. FTP connections cannot multiplex,
// so all operations are serialized and transfers use a second connection.
type FTP struct {
	params ConnParams
	mu     sync.Mutex
	c      *ftp.ServerConn
	home   string
}

func (f *FTP) dial() (*ftp.ServerConn, error) {
	opts := []ftp.DialOption{ftp.DialWithTimeout(15 * time.Second)}
	if f.params.TLS {
		opts = append(opts, ftp.DialWithExplicitTLS(nil))
	}
	c, err := ftp.Dial(f.params.Addr(), opts...)
	if err != nil {
		return nil, err
	}
	user, pass := f.params.User, f.params.Password
	if user == "" {
		user, pass = "anonymous", "anonymous@"
	}
	if err := c.Login(user, pass); err != nil {
		c.Quit()
		return nil, err
	}
	return c, nil
}

// DialFTP connects to an FTP server.
func DialFTP(p ConnParams) (*FTP, error) {
	f := &FTP{params: p}
	c, err := f.dial()
	if err != nil {
		return nil, err
	}
	f.c = c
	f.home, err = c.CurrentDir()
	if err != nil || f.home == "" {
		f.home = "/"
	}
	return f, nil
}

func (f *FTP) Scheme() string { return "ftp" }
func (f *FTP) ID() string     { return "ftp://" + f.params.User + "@" + f.params.Addr() }
func (f *FTP) Label() string  { return f.params.Host }
func (f *FTP) ReadOnly() bool { return false }
func (f *FTP) Home() string   { return f.home }
func (f *FTP) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.c.Quit()
}

func ftpEntry(e *ftp.Entry) Entry {
	out := Entry{Name: e.Name, Size: int64(e.Size), ModTime: e.Time, Mode: 0o644}
	switch e.Type {
	case ftp.EntryTypeFolder:
		out.IsDir, out.Mode = true, fs.ModeDir|0o755
	case ftp.EntryTypeLink:
		out.IsLink, out.Mode = true, fs.ModeSymlink|0o777
	}
	return out
}

func (f *FTP) List(dir string) ([]Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	es, err := f.c.List(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		if e.Name == "." || e.Name == ".." {
			continue
		}
		out = append(out, ftpEntry(e))
	}
	return out, nil
}

func (f *FTP) Stat(p string) (Entry, error) {
	if p == "/" {
		return Entry{Name: "/", IsDir: true, Mode: fs.ModeDir | 0o755}, nil
	}
	parent, name := f.Parent(p), Base(p)
	es, err := f.List(parent)
	if err != nil {
		return Entry{}, err
	}
	for _, e := range es {
		if e.Name == name {
			return e, nil
		}
	}
	return Entry{}, fs.ErrNotExist
}

type ftpReader struct {
	*ftp.Response
	c *ftp.ServerConn
}

func (r ftpReader) Close() error {
	err := r.Response.Close()
	r.c.Quit()
	return err
}

// Open uses a dedicated connection so that listing can continue during transfers.
func (f *FTP) Open(p string) (io.ReadCloser, error) {
	c, err := f.dial()
	if err != nil {
		return nil, err
	}
	r, err := c.Retr(p)
	if err != nil {
		c.Quit()
		return nil, err
	}
	return ftpReader{r, c}, nil
}

type ftpWriter struct {
	pw   *io.PipeWriter
	done chan error
}

func (w *ftpWriter) Write(b []byte) (int, error) { return w.pw.Write(b) }
func (w *ftpWriter) Close() error {
	w.pw.Close()
	return <-w.done
}

func (f *FTP) Create(p string) (io.WriteCloser, error) {
	c, err := f.dial()
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	w := &ftpWriter{pw: pw, done: make(chan error, 1)}
	go func() {
		err := c.Stor(p, pr)
		pr.CloseWithError(err)
		c.Quit()
		w.done <- err
	}()
	return w, nil
}

func (f *FTP) Mkdir(p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.c.MakeDir(p)
}

func (f *FTP) Remove(p string) error {
	e, err := f.Stat(p)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.IsDir {
		return f.c.RemoveDir(p)
	}
	return f.c.Delete(p)
}

func (f *FTP) Rename(from, to string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.c.Rename(from, to)
}

func (f *FTP) Join(elem ...string) string { return SlashJoin(elem...) }
func (f *FTP) Parent(p string) string     { return SlashParent(p) }
func (f *FTP) Root(string) string         { return "/" }

// Homer is implemented by remote file systems with a login directory.
type Homer interface{ Home() string }

// Dial connects according to params.Proto.
func Dial(p ConnParams, prompt HostKeyPrompt) (FS, error) {
	switch strings.ToLower(p.Proto) {
	case "webdav", "webdavs", "dav", "davs":
		return DialWebDAV(p)
	case "rclone":
		return DialRclone(p)
	case "smb", "cifs":
		return DialSMB(p)
	case "s3", "s3+http":
		return DialS3(p)
	case "ftp", "ftps":
		if strings.ToLower(p.Proto) == "ftps" {
			p.TLS = true
		}
		return DialFTP(p)
	default:
		return DialSFTP(p, prompt)
	}
}
