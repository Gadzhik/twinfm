package maldoc

import (
	"encoding/binary"
	"errors"
	"sort"
	"strings"
	"unicode/utf16"
)

// Outlook .msg files (MS-OXMSG): a compound file whose properties are
// streams named __substg1.0_<tag><type>.

// Msg is what a .msg holds.
type Msg struct {
	Headers     string // the transport headers, as the server got them
	Subject     string
	From        string // display name
	FromAddr    string
	Body        string
	HTML        []byte
	Attachments []MsgAttachment
}

// MsgAttachment is one file attached to a .msg.
type MsgAttachment struct {
	Name     string
	MIME     string
	Data     []byte
	Embedded bool // a message attached as an item, not read here
}

// ReadMsg reads an Outlook message.
func ReadMsg(data []byte) (*Msg, error) {
	if !isCFB(data) {
		return nil, errors.New("not an Outlook message")
	}
	c, err := openCFB(data)
	if err != nil {
		return nil, err
	}
	if len(c.find("__properties_version1.0")) == 0 || !c.has("__substg1.0_") {
		return nil, errors.New("not an Outlook message")
	}
	m := &Msg{
		Headers:  c.msgStr("", "007D"),
		Subject:  c.msgStr("", "0037"),
		From:     c.msgStr("", "0C1A"),
		FromAddr: c.msgStr("", "5D01"),
		Body:     c.msgStr("", "1000"),
	}
	if m.FromAddr == "" {
		m.FromAddr = c.msgStr("", "0C1F")
	}
	if b, ok := c.stream("__substg1.0_10130102"); ok {
		m.HTML = b
	} else if s := c.msgStr("", "1013"); s != "" {
		m.HTML = []byte(s)
	}
	var atts []string
	for s := range c.storages {
		if strings.HasPrefix(s, "__attach_version1.0_#") && !strings.Contains(s, "/") {
			atts = append(atts, s)
		}
	}
	sort.Strings(atts)
	for _, s := range atts {
		a := MsgAttachment{Name: c.msgStr(s, "3707"), MIME: c.msgStr(s, "370E")}
		if a.Name == "" {
			a.Name = c.msgStr(s, "3704")
		}
		if a.Name == "" {
			a.Name = c.msgStr(s, "3001")
		}
		if b, ok := c.stream(s + "/__substg1.0_37010102"); ok {
			a.Data = b
		} else if c.storages[s+"/__substg1.0_3701000D"] {
			a.Embedded = true
		}
		m.Attachments = append(m.Attachments, a)
	}
	return m, nil
}

func (c *cfb) has(prefix string) bool {
	for p := range c.streams {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// msgStr reads a string property of the message (in) or of an attachment
// storage: Unicode (001F) or 8-bit (001E).
func (c *cfb) msgStr(in, tag string) string {
	if in != "" {
		in += "/"
	}
	if b, ok := c.stream(in + "__substg1.0_" + tag + "001F"); ok {
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		}
		return strings.TrimRight(string(utf16.Decode(u)), "\x00")
	}
	if b, ok := c.stream(in + "__substg1.0_" + tag + "001E"); ok {
		return strings.TrimRight(string(b), "\x00")
	}
	return ""
}

// ScanData reads data named name (an attachment); where says where it is.
func ScanData(name string, data []byte, where string) *Report {
	r := &Report{Path: name}
	scanData(r, name, data, where, 0)
	sortFindings(r)
	return r
}
