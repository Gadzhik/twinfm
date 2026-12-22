package maldoc

import (
	"bytes"
	"encoding/binary"
	"path"
	"strings"
	"unicode/utf16"
)

// Windows shortcuts (MS-SHLLINK): where they point and what arguments
// they pass, the usual way a .lnk in a mail or a disk image runs code.

// Shortcut is what a .lnk says.
type Shortcut struct {
	Target, Args, WorkDir, Icon, Name, Relative string
	Hidden                                      bool // starts minimized, no window shown
}

const (
	lnkIDList    = 0x01
	lnkInfo      = 0x02
	lnkName      = 0x04
	lnkRel       = 0x08
	lnkWorkDir   = 0x10
	lnkArgs      = 0x20
	lnkIcon      = 0x40
	lnkUnicode   = 0x80
	lnkHeaderLen = 0x4C
)

func cstr(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return decodeCP(b, 1252)
}

func wstr(b []byte) string {
	var u []uint16
	for i := 0; i+1 < len(b); i += 2 {
		v := binary.LittleEndian.Uint16(b[i:])
		if v == 0 {
			break
		}
		u = append(u, v)
	}
	return string(utf16.Decode(u))
}

// ParseLnk reads a shortcut.
func ParseLnk(b []byte) (*Shortcut, bool) {
	if len(b) < lnkHeaderLen || !bytes.HasPrefix(b, lnkMagic) {
		return nil, false
	}
	s := &Shortcut{}
	flags := binary.LittleEndian.Uint32(b[0x14:])
	s.Hidden = binary.LittleEndian.Uint32(b[0x3C:]) == 7 // SW_SHOWMINNOACTIVE
	p := lnkHeaderLen
	var idTarget string
	if flags&lnkIDList != 0 {
		if p+2 > len(b) {
			return s, true
		}
		n := int(binary.LittleEndian.Uint16(b[p:]))
		if p+2+n <= len(b) {
			idTarget = idList(b[p+2 : p+2+n])
		}
		p += 2 + n
	}
	if flags&lnkInfo != 0 && p+0x1C <= len(b) {
		n := int(binary.LittleEndian.Uint32(b[p:]))
		if n >= 0x1C && p+n <= len(b) {
			li := b[p : p+n]
			hdr := binary.LittleEndian.Uint32(li[4:])
			lflags := binary.LittleEndian.Uint32(li[8:])
			base := int(binary.LittleEndian.Uint32(li[0x10:]))
			suffix := int(binary.LittleEndian.Uint32(li[0x18:]))
			var target string
			if hdr >= 0x24 && len(li) >= 0x24 {
				if ub := int(binary.LittleEndian.Uint32(li[0x1C:])); lflags&1 != 0 && ub > 0 && ub < len(li) {
					target = wstr(li[ub:])
				}
			}
			if target == "" && lflags&1 != 0 && base > 0 && base < len(li) {
				target = cstr(li[base:])
			}
			if lflags&2 != 0 { // a network share
				if net := int(binary.LittleEndian.Uint32(li[0x14:])); net > 0 && net+0x14 <= len(li) {
					if off := int(binary.LittleEndian.Uint32(li[net+8:])); off > 0 && net+off < len(li) {
						target = cstr(li[net+off:])
					}
				}
			}
			if suffix > 0 && suffix < len(li) {
				if sfx := cstr(li[suffix:]); sfx != "" {
					target = strings.TrimRight(target, `\`) + `\` + sfx
				}
			}
			s.Target = target
		}
		p += n
	}
	uni := flags&lnkUnicode != 0
	read := func() string {
		if p+2 > len(b) {
			return ""
		}
		n := int(binary.LittleEndian.Uint16(b[p:]))
		p += 2
		size := n
		if uni {
			size = n * 2
		}
		if p+size > len(b) {
			p = len(b)
			return ""
		}
		var v string
		if uni {
			u := make([]uint16, n)
			for i := range u {
				u[i] = binary.LittleEndian.Uint16(b[p+2*i:])
			}
			v = string(utf16.Decode(u))
		} else {
			v = decodeCP(b[p:p+size], 1252)
		}
		p += size
		return v
	}
	for _, f := range []struct {
		bit uint32
		to  *string
	}{{lnkName, &s.Name}, {lnkRel, &s.Relative}, {lnkWorkDir, &s.WorkDir}, {lnkArgs, &s.Args}, {lnkIcon, &s.Icon}} {
		if flags&f.bit != 0 {
			*f.to = read()
		}
	}
	if s.Target == "" {
		s.Target = idTarget
	}
	if s.Target == "" {
		s.Target = s.Relative
	}
	return s, true
}

// idList builds a path from the shell items: a drive, then folders and
// files (their short names).
func idList(b []byte) string {
	var parts []string
	for p := 0; p+2 <= len(b); {
		n := int(binary.LittleEndian.Uint16(b[p:]))
		if n == 0 || p+n > len(b) {
			break
		}
		it := b[p : p+n]
		p += n
		if len(it) < 3 {
			continue
		}
		switch t := it[2]; {
		case t&0x70 == 0x20 && len(it) > 3: // a drive: "C:\"
			parts = append(parts, strings.TrimRight(cstr(it[3:]), `\`))
		case t&0x70 == 0x30 && len(it) > 14: // a file or folder
			parts = append(parts, cstr(it[14:]))
		}
	}
	return strings.Join(parts, `\`)
}

var lnkTools = map[string]bool{"cmd.exe": true, "powershell.exe": true, "pwsh.exe": true, "mshta.exe": true, "wscript.exe": true,
	"cscript.exe": true, "rundll32.exe": true, "regsvr32.exe": true, "certutil.exe": true, "bitsadmin.exe": true, "msiexec.exe": true,
	"forfiles.exe": true, "conhost.exe": true, "wmic.exe": true, "schtasks.exe": true, "curl.exe": true, "explorer.exe": true, "msdt.exe": true,
	"hh.exe": true, "installutil.exe": true, "regasm.exe": true, "msbuild.exe": true, "odbcconf.exe": true, "pcalua.exe": true}

func lnk(r *Report, data []byte, where string) {
	s, ok := ParseLnk(data)
	if !ok {
		return
	}
	exe := strings.ToLower(path.Base(strings.ReplaceAll(s.Target, `\`, "/")))
	cmd := strings.TrimSpace(s.Target + " " + s.Args)
	r.add(Info, where, cmd, "points to %s", s.Target)
	if lnkTools[exe] {
		r.add(Bad, where, clip(cmd, 300), "runs a system tool that attackers use (%s)", exe)
	}
	if len(s.Args) > 260 {
		r.add(Warn, where, "", "very long arguments (%d characters): Windows shows only the start of them", len(s.Args))
	}
	if strings.TrimSpace(s.Args) != s.Args && strings.HasPrefix(s.Args, strings.Repeat(" ", 20)) {
		r.add(Warn, where, "", "the arguments start with many spaces, to hide them in the properties window")
	}
	if s.Hidden {
		r.add(Warn, where, "", "starts with its window minimized, out of sight")
	}
	if s.Icon != "" && exe != "" && !strings.EqualFold(path.Base(strings.ReplaceAll(s.Icon, `\`, "/")), exe) {
		r.add(Info, where, s.Icon, "shows the icon of another file (%s)", s.Icon)
	}
	if s.Args != "" {
		lang := PowerShell
		switch exe {
		case "cmd.exe", "conhost.exe", "forfiles.exe":
			lang = Batch
			if strings.Contains(strings.ToLower(s.Args), "powershell") {
				lang = PowerShell
			}
		}
		analyzeCode(r, s.Args, join(where, "arguments"), lang)
	}
	r.urls(cmd)
}
