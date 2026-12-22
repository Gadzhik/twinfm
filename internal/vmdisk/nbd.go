package vmdisk

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"twinfm/internal/platform"
)

// FindQemuNBD gives the qemu-nbd program, or "".
func FindQemuNBD() string {
	if p, err := exec.LookPath("qemu-nbd"); err == nil {
		return p
	}
	if runtime.GOOS == "windows" {
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if d := os.Getenv(env); d != "" {
				p := filepath.Join(d, "qemu", "qemu-nbd.exe")
				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
		}
	}
	return ""
}

// ErrInUse: something writes to the image, most likely its running machine.
var ErrInUse = errors.New("the image is in use, most likely by a running virtual machine: stop it first")

// NBD, the protocol qemu-nbd speaks: the fixed newstyle handshake, one
// export, simple replies
const (
	nbdMagic      = 0x4e42444d41474943 // "NBDMAGIC"
	nbdOptMagic   = 0x49484156454f5054 // "IHAVEOPT"
	nbdRepMagic   = 0x0003e889045565a9
	nbdReqMagic   = 0x25609513
	nbdReplyMagic = 0x67446698
	nbdOptGo      = 7
	nbdRepAck     = 1
	nbdRepInfo    = 3
	nbdCmdRead    = 0
	nbdCmdDisc    = 2
	nbdMaxRead    = 1 << 20
)

type nbdConn struct {
	mu     sync.Mutex
	c      net.Conn
	r      *bufio.Reader
	handle uint64
	size   int64
}

// openNBD starts qemu-nbd read-only on the image, with a socket in a
// folder only we can open, and connects to it.
func openNBD(path, format string) (*Image, error) {
	bin := FindQemuNBD()
	if bin == "" {
		return nil, ErrNoQemu
	}
	sweepSockets()
	dir, err := os.MkdirTemp("", "twinfm-nbd-")
	if err != nil {
		return nil, err
	}
	sock := filepath.Join(dir, "s")
	var stderr bytes.Buffer
	cmd := exec.Command(bin, "--read-only", "--format="+format, "--socket="+sock, "--shared=1", path)
	cmd.Stderr = &stderr
	platform.HideWindow(cmd)
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	stop := func() {
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
		}
		os.RemoveAll(dir)
	}
	// wait for the socket, or for qemu-nbd to give up (a running machine's lock)
	var conn net.Conn
	deadline := time.Now().Add(15 * time.Second)
	for {
		select {
		case <-exited:
			os.RemoveAll(dir)
			msg := strings.TrimSpace(stderr.String())
			if strings.Contains(msg, "lock") {
				return nil, fmt.Errorf("%w (%s)", ErrInUse, msg)
			}
			if msg == "" {
				msg = "qemu-nbd stopped"
			}
			return nil, errors.New(msg)
		default:
		}
		if c, err := net.Dial("unix", sock); err == nil {
			conn = c
			break
		}
		if time.Now().After(deadline) {
			stop()
			return nil, errors.New("qemu-nbd did not answer")
		}
		time.Sleep(50 * time.Millisecond)
	}
	n := &nbdConn{c: conn, r: bufio.NewReaderSize(conn, 1<<16)}
	size, err := n.handshake()
	if err != nil {
		conn.Close()
		stop()
		return nil, fmt.Errorf("qemu-nbd: %w", err)
	}
	n.size = size
	closeFn := func() error {
		n.mu.Lock()
		n.send(nbdCmdDisc, 0, 0)
		n.c.Close()
		n.mu.Unlock()
		stop()
		return nil
	}
	return &Image{ReaderAt: n, Size: size, Format: format, close: closeFn}, nil
}

func (n *nbdConn) handshake() (int64, error) {
	n.c.SetDeadline(time.Now().Add(10 * time.Second))
	defer n.c.SetDeadline(time.Time{})
	var hello struct {
		Magic, Opt uint64
		Flags      uint16
	}
	if err := binary.Read(n.r, binary.BigEndian, &hello); err != nil {
		return 0, err
	}
	if hello.Magic != nbdMagic || hello.Opt != nbdOptMagic || hello.Flags&1 == 0 {
		return 0, errors.New("not the NBD newstyle handshake")
	}
	clientFlags := uint32(1) // fixed newstyle
	if hello.Flags&2 != 0 {
		clientFlags |= 2 // no zeroes
	}
	// NBD_OPT_GO with the default export and no info asked
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, clientFlags)
	binary.Write(&b, binary.BigEndian, uint64(nbdOptMagic))
	binary.Write(&b, binary.BigEndian, uint32(nbdOptGo))
	binary.Write(&b, binary.BigEndian, uint32(6))
	binary.Write(&b, binary.BigEndian, uint32(0)) // name length
	binary.Write(&b, binary.BigEndian, uint16(0)) // info requests
	if _, err := n.c.Write(b.Bytes()); err != nil {
		return 0, err
	}
	size := int64(-1)
	for {
		var rep struct {
			Magic     uint64
			Opt, Type uint32
			Len       uint32
		}
		if err := binary.Read(n.r, binary.BigEndian, &rep); err != nil {
			return 0, err
		}
		if rep.Magic != nbdRepMagic || rep.Len > 1<<20 {
			return 0, errors.New("bad option reply")
		}
		data := make([]byte, rep.Len)
		if _, err := io.ReadFull(n.r, data); err != nil {
			return 0, err
		}
		switch {
		case rep.Type&(1<<31) != 0:
			return 0, fmt.Errorf("export refused: %s", strings.TrimSpace(string(data)))
		case rep.Type == nbdRepInfo && len(data) >= 12 && binary.BigEndian.Uint16(data) == 0:
			size = int64(binary.BigEndian.Uint64(data[2:]))
		case rep.Type == nbdRepAck:
			if size < 0 {
				return 0, errors.New("no size given")
			}
			return size, nil
		}
	}
}

func (n *nbdConn) send(cmd uint16, off uint64, length uint32) error {
	var b [28]byte
	binary.BigEndian.PutUint32(b[0:], nbdReqMagic)
	binary.BigEndian.PutUint16(b[6:], cmd)
	n.handle++
	binary.BigEndian.PutUint64(b[8:], n.handle)
	binary.BigEndian.PutUint64(b[16:], off)
	binary.BigEndian.PutUint32(b[24:], length)
	_, err := n.c.Write(b[:])
	return err
}

// ReadAt reads the virtual disk, a megabyte a request at most.
func (n *nbdConn) ReadAt(p []byte, off int64) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if off < 0 || off >= n.size {
		return 0, io.EOF
	}
	var short error
	if int64(len(p)) > n.size-off {
		p, short = p[:n.size-off], io.EOF
	}
	done := 0
	for done < len(p) {
		k := min(len(p)-done, nbdMaxRead)
		if err := n.send(nbdCmdRead, uint64(off)+uint64(done), uint32(k)); err != nil {
			return done, err
		}
		var rep struct {
			Magic, Err uint32
			Handle     uint64
		}
		if err := binary.Read(n.r, binary.BigEndian, &rep); err != nil {
			return done, err
		}
		if rep.Magic != nbdReplyMagic || rep.Handle != n.handle {
			return done, errors.New("nbd: reply out of step")
		}
		if rep.Err != 0 {
			return done, fmt.Errorf("nbd: read error %d", rep.Err)
		}
		if _, err := io.ReadFull(n.r, p[done:done+k]); err != nil {
			return done, err
		}
		done += k
	}
	return done, short
}

// sweepSockets removes the empty socket folders left when TwinFM was
// killed (qemu-nbd then ends and removes its socket); a folder still
// holding a socket belongs to a running TwinFM and stays.
func sweepSockets() {
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), "twinfm-nbd-*"))
	for _, d := range dirs {
		if fi, err := os.Lstat(d); err == nil && fi.IsDir() {
			os.Remove(d) // only an empty folder goes
		}
	}
}
