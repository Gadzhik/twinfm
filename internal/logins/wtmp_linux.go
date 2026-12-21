package logins

import (
	"bytes"
	"encoding/binary"
	"os"
	"time"
)

// wtmp: glibc's struct utmp, 384 bytes on 64-bit Linux (the 32-bit time
// fields keep it the same size on every architecture).
const utmpSize = 384

const (
	utBootTime    = 2
	utUserProcess = 7
	utDeadProcess = 8
)

func cstr(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// ReadWtmp reads the login sessions and boots from a wtmp file.
func ReadWtmp(p string, since time.Time) ([]Event, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var out []Event
	open := map[string]int{} // line → its login in out
	for off := 0; off+utmpSize <= len(data); off += utmpSize {
		r := data[off : off+utmpSize]
		typ := int16(binary.LittleEndian.Uint16(r[0:]))
		line := cstr(r[8:40])
		user := cstr(r[44:76])
		host := cstr(r[76:332])
		sec := int32(binary.LittleEndian.Uint32(r[340:]))
		usec := int32(binary.LittleEndian.Uint32(r[344:]))
		t := time.Unix(int64(sec), int64(usec)*1000)
		switch typ {
		case utUserProcess:
			open[line] = len(out)
			out = append(out, Event{Time: t, Kind: Login, Service: line, User: user, From: host})
		case utDeadProcess:
			if i, ok := open[line]; ok {
				out[i].End = t
				delete(open, line)
			}
		case utBootTime:
			out = append(out, Event{Time: t, Kind: Boot, Detail: host}) // the kernel
			open = map[string]int{}                                     // sessions end at a reboot
		}
	}
	var keep []Event
	for _, e := range out {
		if !e.Time.Before(since) {
			keep = append(keep, e)
		}
	}
	return keep, nil
}
