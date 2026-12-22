package peer

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// the protocol: each message is 4 bytes of length and a JSON object. A
// file goes on a connection of its own after its request: read, as the
// size and then that many bytes; write, in chunks of a length and its
// bytes, ended by a chunk of none (so a cut connection is never taken
// for the end of the file).

const maxMsg = 16 << 20

type request struct {
	Op     string `json:"op"` // hello, pair, list, stat, read, write, mkdir, remove, rename
	Path   string `json:"path,omitempty"`
	To     string `json:"to,omitempty"`
	Offset int64  `json:"offset,omitempty"`
	Name   string `json:"name,omitempty"`  // hello, pair: this computer's name
	Proof  []byte `json:"proof,omitempty"` // pair
	Ver    int    `json:"ver,omitempty"`
}

type response struct {
	Err     string     `json:"err,omitempty"`
	Code    string     `json:"code,omitempty"` // notfound, exists, denied, readonly
	Name    string     `json:"name,omitempty"`
	Proof   []byte     `json:"proof,omitempty"`
	Entries []entry    `json:"entries,omitempty"`
	Entry   *entry     `json:"entry,omitempty"`
	Size    int64      `json:"size,omitempty"`
	Shares  []ShareDoc `json:"shares,omitempty"`
}

type entry struct {
	Name  string    `json:"n"`
	Size  int64     `json:"s,omitempty"`
	Dir   bool      `json:"d,omitempty"`
	Link  bool      `json:"l,omitempty"`
	Mode  uint32    `json:"m,omitempty"`
	MTime time.Time `json:"t"`
}

// ShareDoc is a shared folder as the other side sees it.
type ShareDoc struct {
	Name     string `json:"name"`
	ReadOnly bool   `json:"ro,omitempty"`
}

const protoVersion = 1

func writeMsg(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > maxMsg {
		return errors.New("message too large")
	}
	var h [4]byte
	binary.BigEndian.PutUint32(h[:], uint32(len(b)))
	if _, err := w.Write(append(h[:], b...)); err != nil {
		return err
	}
	return nil
}

func readMsg(r io.Reader, v any) error {
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(h[:])
	if n > maxMsg {
		return fmt.Errorf("message of %d bytes refused", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

const chunkSize = 256 << 10

// chunkReader reads what a chunkWriter wrote, and io.EOF only after the
// empty chunk that ends it.
type chunkReader struct {
	r    io.Reader
	left uint32
	done bool
}

func (c *chunkReader) Read(p []byte) (int, error) {
	for c.left == 0 {
		if c.done {
			return 0, io.EOF
		}
		var h [4]byte
		if _, err := io.ReadFull(c.r, h[:]); err != nil {
			return 0, unexpected(err)
		}
		c.left = binary.BigEndian.Uint32(h[:])
		if c.left == 0 {
			c.done = true
			return 0, io.EOF
		}
		if c.left > chunkSize {
			return 0, errors.New("chunk too large")
		}
	}
	if uint32(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= uint32(n)
	if err != nil && n == 0 {
		return 0, unexpected(err)
	}
	return n, nil
}

func unexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// chunkWriter sends in chunks; finish writes the end.
type chunkWriter struct {
	w   io.Writer
	buf []byte
}

func (c *chunkWriter) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		k := min(chunkSize-len(c.buf), len(p))
		c.buf = append(c.buf, p[:k]...)
		p, n = p[k:], n+k
		if len(c.buf) == chunkSize {
			if err := c.flush(); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

func (c *chunkWriter) flush() error {
	if len(c.buf) == 0 {
		return nil
	}
	h := make([]byte, 4, 4+len(c.buf))
	binary.BigEndian.PutUint32(h, uint32(len(c.buf)))
	_, err := c.w.Write(append(h, c.buf...))
	c.buf = c.buf[:0]
	return err
}

func (c *chunkWriter) finish() error {
	if err := c.flush(); err != nil {
		return err
	}
	_, err := c.w.Write([]byte{0, 0, 0, 0})
	return err
}
