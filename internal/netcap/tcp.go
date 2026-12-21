package netcap

import (
	"sort"
	"time"
)

type seg struct {
	seq  uint32
	data []byte
	t    time.Time
}

type mark struct {
	off int64
	t   time.Time
}

// half is one direction of a TCP connection.
type half struct {
	isn     uint32
	haveISN bool
	segs    []seg
	size    int64
}

// assemble lays the segments out by sequence number: retransmitted bytes
// are kept once, and the stream stops at the first missing piece.
func (h *half) assemble() ([]byte, []mark, bool) {
	if len(h.segs) == 0 {
		return nil, nil, false
	}
	base := h.isn
	if !h.haveISN {
		base = h.segs[0].seq
		for _, s := range h.segs[1:] {
			if int32(s.seq-base) < 0 {
				base = s.seq
			}
		}
	}
	ss := append([]seg(nil), h.segs...)
	rel := func(s seg) int64 { return int64(int32(s.seq - base)) }
	sort.SliceStable(ss, func(i, j int) bool { return rel(ss[i]) < rel(ss[j]) })
	var out []byte
	var marks []mark
	pos := int64(0)
	gap := false
	for _, s := range ss {
		r := rel(s)
		end := r + int64(len(s.data))
		if end <= pos {
			continue
		}
		if r > pos {
			gap = true
			break
		}
		marks = append(marks, mark{pos, s.t})
		out = append(out, s.data[pos-r:]...)
		pos = end
	}
	return out, marks, gap
}

func (h *half) marks() []mark {
	_, m, _ := h.assemble()
	return m
}

// timeAt is when the byte at off arrived.
func timeAt(ms []mark, off int64) time.Time {
	i := sort.Search(len(ms), func(i int) bool { return ms[i].off > off })
	if i == 0 {
		if len(ms) > 0 {
			return ms[0].t
		}
		return time.Time{}
	}
	return ms[i-1].t
}
