package maldoc

import (
	"bytes"
	"encoding/binary"
	"os"
	"sort"
	"strings"
	"testing"
	"unicode/utf16"
)

// buildCFB writes a compound file (version 3) holding streams by path
// ("storage/stream", one level of storages). Every stream must be at
// least 4096 bytes, so that none goes into the mini stream.
func buildCFB(t *testing.T, streams map[string][]byte) []byte {
	t.Helper()
	type ent struct {
		name     string
		kind     byte
		data     []byte
		children []int
		start    uint32
	}
	ents := []ent{{name: "Root Entry", kind: 5}}
	stor := map[string]int{}
	paths := make([]string, 0, len(streams))
	for p := range streams {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		parent := 0
		name := p
		if i := strings.Index(p, "/"); i >= 0 {
			s := p[:i]
			name = p[i+1:]
			if _, ok := stor[s]; !ok {
				ents = append(ents, ent{name: s, kind: 1})
				stor[s] = len(ents) - 1
				ents[0].children = append(ents[0].children, len(ents)-1)
			}
			parent = stor[s]
		}
		if len(streams[p]) < 4096 {
			t.Fatalf("%s: %d bytes, under 4096", p, len(streams[p]))
		}
		ents = append(ents, ent{name: name, kind: 2, data: streams[p]})
		ents[parent].children = append(ents[parent].children, len(ents)-1)
	}
	const ss = 512
	var body []byte
	var fat []uint32
	for i := range ents {
		if ents[i].kind != 2 {
			continue
		}
		ents[i].start = uint32(len(fat))
		n := (len(ents[i].data) + ss - 1) / ss
		for j := 0; j < n; j++ {
			fat = append(fat, uint32(len(fat)+1))
		}
		fat[len(fat)-1] = cfbEnd
		d := append([]byte(nil), ents[i].data...)
		body = append(body, append(d, make([]byte, n*ss-len(d))...)...)
	}
	dirStart := uint32(len(fat))
	dsec := (len(ents)*128 + ss - 1) / ss
	for j := 0; j < dsec; j++ {
		fat = append(fat, uint32(len(fat)+1))
	}
	fat[len(fat)-1] = cfbEnd
	nfat := 1
	for (len(fat)+nfat)*4 > nfat*ss {
		nfat++
	}
	fatStart := uint32(len(fat))
	for j := 0; j < nfat; j++ {
		fat = append(fat, 0xFFFFFFFD)
	}
	for len(fat)*4 < nfat*ss {
		fat = append(fat, cfbFree)
	}
	dir := make([]byte, dsec*ss)
	for i, e := range ents {
		b := dir[i*128 : i*128+128]
		u := utf16.Encode([]rune(e.name))
		for j, v := range u {
			binary.LittleEndian.PutUint16(b[2*j:], v)
		}
		binary.LittleEndian.PutUint16(b[0x40:], uint16(2*len(u)+2))
		b[0x42], b[0x43] = e.kind, 1
		binary.LittleEndian.PutUint32(b[0x44:], cfbFree)
		binary.LittleEndian.PutUint32(b[0x48:], cfbFree)
		binary.LittleEndian.PutUint32(b[0x4C:], cfbFree)
		binary.LittleEndian.PutUint32(b[0x74:], cfbEnd)
		if len(e.children) > 0 {
			binary.LittleEndian.PutUint32(b[0x4C:], uint32(e.children[0]))
		}
		if e.kind == 2 {
			binary.LittleEndian.PutUint32(b[0x74:], e.start)
			binary.LittleEndian.PutUint32(b[0x78:], uint32(len(e.data)))
		}
	}
	// siblings: a chain through the right links
	for _, e := range ents {
		for k := 0; k+1 < len(e.children); k++ {
			binary.LittleEndian.PutUint32(dir[e.children[k]*128+0x48:], uint32(e.children[k+1]))
		}
	}
	for i := len(ents); i < dsec*ss/128; i++ {
		b := dir[i*128 : i*128+128]
		binary.LittleEndian.PutUint32(b[0x44:], cfbFree)
		binary.LittleEndian.PutUint32(b[0x48:], cfbFree)
		binary.LittleEndian.PutUint32(b[0x4C:], cfbFree)
	}
	h := make([]byte, ss)
	copy(h, cfbMagic)
	binary.LittleEndian.PutUint16(h[0x18:], 0x3E)
	binary.LittleEndian.PutUint16(h[0x1A:], 3)
	binary.LittleEndian.PutUint16(h[0x1C:], 0xFFFE)
	binary.LittleEndian.PutUint16(h[0x1E:], 9)
	binary.LittleEndian.PutUint16(h[0x20:], 6)
	binary.LittleEndian.PutUint32(h[0x2C:], uint32(nfat))
	binary.LittleEndian.PutUint32(h[0x30:], dirStart)
	binary.LittleEndian.PutUint32(h[0x38:], 4096)
	binary.LittleEndian.PutUint32(h[0x3C:], cfbEnd)
	binary.LittleEndian.PutUint32(h[0x44:], cfbEnd)
	for j := 0; j < 109; j++ {
		v := uint32(cfbFree)
		if j < nfat {
			v = fatStart + uint32(j)
		}
		binary.LittleEndian.PutUint32(h[0x4C+4*j:], v)
	}
	out := append(h, body...)
	out = append(out, dir...)
	fb := make([]byte, len(fat)*4)
	for j, v := range fat {
		binary.LittleEndian.PutUint32(fb[4*j:], v)
	}
	return append(out, fb...)
}

// u16 is a .msg Unicode property, padded with NULs to 4096 bytes.
func u16(s string) []byte {
	b := make([]byte, 4096)
	for j, v := range utf16.Encode([]rune(s)) {
		binary.LittleEndian.PutUint16(b[2*j:], v)
	}
	return b
}

// TestMadeUpMsg builds testdata/made-up.msg: an invented phishing mail
// (reserved names and addresses only). TWINFM_WRITE_TESTDATA=1 writes it.
func TestMadeUpMsg(t *testing.T) {
	doc, err := os.ReadFile("testdata/t.doc")
	if err != nil {
		t.Fatal(err)
	}
	exe := append([]byte("MZ"), bytes.Repeat([]byte{0}, 4094)...)
	headers := "Received: from mx.example.org (mx.example.org [192.0.2.25])\r\n" +
		"\tby inbound.example.com with ESMTPS id 7f3a; Tue, 1 Dec 2026 10:00:05 +0000\r\n" +
		"Received: from [198.51.100.7] (unknown [198.51.100.7])\r\n" +
		"\tby mx.example.org with ESMTP id 11ab; Tue, 1 Dec 2026 10:00:02 +0000\r\n" +
		"Authentication-Results: inbound.example.com; spf=fail smtp.mailfrom=bank.example.net; dkim=none; dmarc=fail header.from=bank.example.net\r\n" +
		"From: \"Bank Support support@bank.example.net\" <help@example.org>\r\n" +
		"Reply-To: <collect@example.info>\r\n" +
		"Return-Path: <bounce@example.org>\r\n" +
		"To: <someone@example.com>\r\n" +
		"Subject: Your account is locked\r\n" +
		"Date: Tue, 1 Dec 2026 10:00:00 +0000\r\n" +
		"Message-ID: <abc@example.org>\r\n"
	html := `<html><body><p>Open <a href="http://203.0.113.9/login">https://bank.example.net/login</a> now.</p></body></html>`
	streams := map[string][]byte{
		"__properties_version1.0":                               bytes.Repeat([]byte{0}, 4096),
		"__substg1.0_007D001F":                                  u16(headers),
		"__substg1.0_0037001F":                                  u16("Your account is locked"),
		"__substg1.0_0C1A001F":                                  u16("Bank Support support@bank.example.net"),
		"__substg1.0_5D01001F":                                  u16("help@example.org"),
		"__substg1.0_1000001F":                                  u16("Open https://bank.example.net/login now."),
		"__substg1.0_10130102":                                  append([]byte(html), bytes.Repeat([]byte(" "), 4096)...),
		"__attach_version1.0_#00000000/__substg1.0_3707001F":    u16("statement.doc"),
		"__attach_version1.0_#00000000/__substg1.0_37010102":    doc,
		"__attach_version1.0_#00000001/__substg1.0_3707001F":    u16("invoice.pdf.exe"),
		"__attach_version1.0_#00000001/__substg1.0_37010102":    exe,
		"__attach_version1.0_#00000001/__properties_version1.0": bytes.Repeat([]byte{0}, 4096),
		"__attach_version1.0_#00000000/__properties_version1.0": bytes.Repeat([]byte{0}, 4096),
		"__recip_version1.0_#00000000/__substg1.0_3001001F":     u16("someone@example.com"),
	}
	b := buildCFB(t, streams)
	if os.Getenv("TWINFM_WRITE_TESTDATA") == "1" {
		if err := os.WriteFile("testdata/made-up.msg", b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old, err := os.ReadFile("testdata/made-up.msg")
	if err != nil || !bytes.Equal(old, b) {
		t.Fatalf("testdata/made-up.msg is not what the test builds (%v)", err)
	}
	m, err := ReadMsg(b)
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "Your account is locked" || m.FromAddr != "help@example.org" || !strings.HasPrefix(m.Headers, "Received: from mx.example.org") ||
		!bytes.Contains(m.HTML, []byte("203.0.113.9")) || len(m.Attachments) != 2 || m.Attachments[1].Name != "invoice.pdf.exe" || len(m.Attachments[0].Data) != len(doc) {
		t.Errorf("%+v", m)
	}
	r := ScanData("invoice.pdf.exe", m.Attachments[1].Data, "invoice.pdf.exe")
	if r.Worst() != Bad || r.Kind != "Windows program" {
		t.Error(r.Kind, lines(r))
	}
	if _, err := ReadMsg(doc); err == nil {
		t.Error("a .doc read as a message")
	}
	r = &Report{}
	scanData(r, "made-up.msg", b, "", 0)
	if r.Kind != "Outlook message (.msg)" {
		t.Error(r.Kind)
	}
}
