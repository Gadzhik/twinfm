package ui

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/netcap"
)

// A network capture (pcap / pcapng): who talked to whom, DNS, TLS
// server names, HTTP with its files, passwords sent in clear; and
// recording one with Wireshark's dumpcap.

var netcapExt = map[string]bool{".pcap": true, ".pcapng": true, ".cap": true, ".dmp": true}

type ncRow struct {
	imp  widget.Importance
	text string
	act  func()
}

type netcapView struct {
	a      *App
	from   *Panel
	frame  *docFrame
	path   string
	c      *netcap.Capture
	sec    *widget.Select
	rows   []ncRow
	sel    int
	list   *docList
	status *widget.Label
}

const (
	ncOverview = iota
	ncHosts
	ncConvs
	ncDNS
	ncTLS
	ncHTTP
	ncCreds
)

func ncSections() []string {
	return []string{tr("Overview"), tr("Hosts"), tr("Conversations"), tr("DNS names"), tr("TLS servers"), tr("HTTP and its files"), tr("Passwords sent in clear")}
}

func (a *App) showNetcap() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	if e, has := t.current(); ok && has && !e.IsDir && netcapExt[strings.ToLower(filepath.Ext(e.Name))] {
		a.openNetcap(p, filepath.Join(dir, e.Name))
		return
	}
	a.recordNetcap(p)
}

func (a *App) openNetcap(p *Panel, file string) {
	a.runQuick(tr("Reading the capture…"), func() (func(), error) {
		c, err := netcap.Read(file)
		if err != nil {
			return nil, err
		}
		return func() { a.netcapDoc(p, file, c) }, nil
	})
}

func (a *App) netcapDoc(p *Panel, file string, c *netcap.Capture) {
	v := &netcapView{a: a, from: p, path: file, c: c}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	v.status = widget.NewLabel("")
	v.status.Wrapping = fyne.TextWrapWord
	v.sec = widget.NewSelect(ncSections(), func(string) { v.fill() })
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Capture — ")+filepath.Base(file),
		low(widget.NewButtonWithIcon(tr("Copy all"), theme.ContentCopyIcon(), v.copyAll)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.list = newDocList(f,
		func() int { return len(v.rows) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			l.Importance = v.rows[i].imp
			l.SetText(v.rows[i].text)
			l.Refresh()
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.Unfocus() }
	f.SetContent(container.NewBorder(container.NewVBox(header, v.sec), v.status, nil, nil, v.list))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyReturn, fyne.KeyEnter:
			if v.sel >= 0 && v.sel < len(v.rows) && v.rows[v.sel].act != nil {
				v.rows[v.sel].act()
			}
		case fyne.KeyLeft, fyne.KeyRight:
			i := v.sec.SelectedIndex()
			if ev.Name == fyne.KeyLeft {
				i = (i + len(v.sec.Options) - 1) % len(v.sec.Options)
			} else {
				i = (i + 1) % len(v.sec.Options)
			}
			v.sec.SetSelectedIndex(i)
		case fyne.KeyUp, fyne.KeyDown:
			if len(v.rows) == 0 {
				return
			}
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			v.sel = max(0, min(len(v.rows)-1, v.sel+d))
			v.list.Select(v.sel)
			v.list.ScrollTo(v.sel)
		}
	}
	f.onRune = func(r rune) {
		if r == 'c' || r == 'C' || r == 'с' || r == 'С' {
			v.copyAll()
		}
	}
	p.other().openDoc(f)
	v.sec.SetSelectedIndex(ncOverview)
	f.focus()
}

func (v *netcapView) fill() {
	c := v.c
	v.rows = nil
	plain, warn, bad := widget.MediumImportance, widget.WarningImportance, widget.DangerImportance
	add := func(imp widget.Importance, act func(), format string, args ...any) {
		v.rows = append(v.rows, ncRow{imp, fmt.Sprintf(format, args...), act})
	}
	hint := ""
	switch v.sec.SelectedIndex() {
	case ncOverview:
		add(widget.HighImportance, nil, tr("%s, %s: %d packets, %s"), c.Format, c.LinkType, c.Packets, humanSize(c.Bytes))
		if !c.First.IsZero() {
			add(plain, nil, tr("from %s to %s (%s)"), c.First.Local().Format("2006-01-02 15:04:05"), c.Last.Local().Format("2006-01-02 15:04:05"), c.Last.Sub(c.First).Round(time.Millisecond))
		}
		apps := map[string]int{}
		for _, cv := range c.Convs {
			k := cv.Proto
			if cv.App != "" {
				k += "/" + cv.App
			}
			apps[k]++
		}
		var ks []string
		for k := range apps {
			ks = append(ks, k)
		}
		sort.Slice(ks, func(i, j int) bool { return apps[ks[i]] > apps[ks[j]] || apps[ks[i]] == apps[ks[j]] && ks[i] < ks[j] })
		var parts []string
		for _, k := range ks {
			parts = append(parts, fmt.Sprintf("%s %d", k, apps[k]))
		}
		add(plain, nil, tr("%d conversations: %s"), len(c.Convs), strings.Join(parts, ", "))
		add(plain, nil, tr("%d hosts, %d DNS names asked, %d TLS servers, %d HTTP requests"), len(c.Hosts), len(c.DNS), len(c.TLS), len(c.HTTP))
		if len(c.Creds) > 0 {
			add(bad, func() { v.sec.SetSelectedIndex(ncCreds) }, tr("%d passwords were sent without encryption: anyone on the way could read them"), len(c.Creds))
		}
		if c.Undecoded > 0 {
			add(plain, nil, tr("%d packets without IP (ARP and the like) are counted only"), c.Undecoded)
		}
		if c.Truncated {
			add(warn, nil, "%s", tr("The capture is big: not all stream bytes were kept, some files may be cut."))
		}
		for i, h := range c.Hosts {
			if i == 5 {
				break
			}
			add(plain, nil, "  %s  %s  %s", h.Addr, humanSize(h.Bytes), strings.Join(h.Names, ", "))
		}
		hint = tr("← → switch the part; Enter acts on the line; C copies everything shown.")
	case ncHosts:
		for _, h := range c.Hosts {
			h := h
			where := tr("outside")
			if h.Local {
				where = tr("local")
			}
			add(plain, func() { v.copy(h.Addr.String()) }, tr("%s  ·  %s  ·  %d packets, %s  ·  %s"), h.Addr, where, h.Packets, humanSize(h.Bytes), strings.Join(h.Names, ", "))
		}
		hint = tr("The names come from DNS answers, TLS and HTTP in this capture. Enter copies the address.")
	case ncConvs:
		for _, cv := range c.Convs {
			cv := cv
			imp := plain
			flags := ""
			if cv.Gap {
				flags = "  ·  " + tr("packets missing")
				imp = warn
			}
			var act func()
			if cv.Proto == "TCP" {
				act = func() { v.follow(cv) }
			}
			add(imp, act, "#%d  %s %s  %s → %s  ·  %d packets, %s  ·  %s%s", cv.Index, cv.Proto, cv.App, cv.A, cv.B, cv.Packets, humanSize(cv.Bytes), cv.First.Local().Format("15:04:05"), flags)
		}
		hint = tr("Enter on a TCP conversation shows its bytes, the client's and the server's, in order.")
	case ncDNS:
		for _, d := range c.DNS {
			d := d
			imp := plain
			if d.Rcode != "" && d.Rcode != "NOERROR" {
				imp = warn
			}
			ans := strings.Join(d.Answers, ", ")
			if d.Rcode == "" {
				ans = tr("no answer seen")
			}
			add(imp, func() { v.copy(d.Name) }, "%s  %s %s  →  %s %s  ·  %s", d.Time.Local().Format("15:04:05"), d.Type, d.Name, d.Rcode, ans, d.Client)
		}
		hint = tr("Enter copies the name.")
	case ncTLS:
		for _, h := range c.TLS {
			h := h
			sni := h.SNI
			if sni == "" {
				sni = tr("(no name)")
			}
			add(plain, func() { v.copy(h.SNI) }, "%s  %s  →  %s  ·  %s  ·  %s", h.Time.Local().Format("15:04:05"), sni, h.Server, strings.Join(h.ALPN, ","), h.Client)
		}
		hint = tr("What follows a TLS handshake is encrypted; the server's name is sent before it, in the open. QUIC (HTTP/3) is not read.")
	case ncHTTP:
		for _, o := range c.HTTP {
			o := o
			st := tr("no answer seen")
			if o.Status > 0 {
				st = fmt.Sprintf("%d %s, %s", o.Status, o.ContentType, humanSize(int64(len(o.Body))))
			}
			if o.Encoding != "" {
				st += "  ·  " + o.Encoding
			}
			var act func()
			if len(o.Body) > 0 {
				act = func() { v.saveObject(o) }
			}
			add(plain, act, "%s  %s http://%s%s  →  %s  ·  %s", o.Time.Local().Format("15:04:05"), o.Method, o.Host, o.URI, st, o.UserAgent)
		}
		hint = tr("Enter saves the answer's file (unpacked from gzip) into the other panel's folder.")
	case ncCreds:
		for _, x := range c.Creds {
			x := x
			add(bad, func() { v.copy(x.User + "\t" + x.Secret) }, "%s  %s  %s → %s  ·  %s / %s", x.Time.Local().Format("15:04:05"), x.Proto, x.Client, x.Server, x.User, x.Secret)
		}
		hint = tr("Sent without encryption: change these passwords if they are real. Only HTTP Basic, forms, FTP, POP3, IMAP and SMTP are read. Enter copies the pair.")
	}
	if len(v.rows) == 0 {
		v.rows = append(v.rows, ncRow{plain, tr("Nothing of this kind in the capture."), nil})
	}
	v.status.SetText(hint)
	v.sel = 0
	v.list.Refresh()
	v.list.Select(0)
	v.list.ScrollTo(0)
}

func (v *netcapView) copy(s string) {
	v.a.fa.Clipboard().SetContent(s)
	v.a.setStatusNote(tr("Copied"))
}

func (v *netcapView) copyAll() {
	var b strings.Builder
	for _, r := range v.rows {
		b.WriteString(r.text + "\n")
	}
	v.a.fa.Clipboard().SetContent(b.String())
	v.a.setStatusNote(fmt.Sprintf(tr("Copied %d lines"), len(v.rows)))
}

func (v *netcapView) saveObject(o *netcap.HTTPObject) {
	dir, ok := v.from.other().currentDirLocal()
	if !ok {
		dir = filepath.Dir(v.path)
	}
	name := path.Base(strings.SplitN(o.URI, "?", 2)[0])
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 32 {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "/" || name == "." {
		name = "index"
	}
	if filepath.Ext(name) == "" {
		if mt := strings.TrimSpace(strings.SplitN(o.ContentType, ";", 2)[0]); mt != "" {
			if exts, _ := mime.ExtensionsByType(mt); len(exts) > 0 {
				name += exts[0]
			}
		}
	}
	base, ext := strings.TrimSuffix(name, filepath.Ext(name)), filepath.Ext(name)
	for i := 0; ; i++ {
		n := name
		if i > 0 {
			n = fmt.Sprintf("%s-%d%s", base, i, ext)
		}
		dst := filepath.Join(dir, n)
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, os.ErrExist) && i < 1000 {
			continue
		}
		if err != nil {
			v.a.showError(err)
			return
		}
		_, err = f.Write(o.Body)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(dst)
			v.a.showError(err)
			return
		}
		v.a.setStatusNote(fmt.Sprintf(tr("Saved %s: %s"), humanSize(int64(len(o.Body))), n))
		v.a.refreshBoth()
		v.frame.focus()
		return
	}
}

// printable shows bytes as text, the others as dots.
func printable(b []byte) string {
	var s strings.Builder
	for _, r := range strings.ToValidUTF8(string(b), "\x00") {
		switch {
		case r == '\n' || r == '\t':
			s.WriteRune(r)
		case r == '\r':
		case r < 32 || r == 0x7f:
			s.WriteByte('.')
		default:
			s.WriteRune(r)
		}
	}
	return s.String()
}

const followLimit = 2 << 20

// follow shows a TCP stream: the client's bytes and the server's in turn.
func (v *netcapView) follow(cv *netcap.Conv) {
	st := cv.Stream()
	rt := widget.NewRichText()
	rt.Wrapping = fyne.TextWrapBreak
	shown := int64(0)
	var last *widget.TextSegment
	lastClient := false
	for _, pc := range st.Pieces {
		if shown > followLimit {
			rt.Segments = append(rt.Segments, &widget.TextSegment{Text: "\n" + tr("… the rest is not shown"), Style: widget.RichTextStyleInline})
			break
		}
		src := st.Server
		if pc.FromClient {
			src = st.Client
		}
		txt := printable(src[pc.Off : pc.Off+pc.Len])
		shown += pc.Len
		if last != nil && lastClient == pc.FromClient {
			last.Text += txt
			continue
		}
		style := widget.RichTextStyleCodeInline
		if pc.FromClient {
			style.ColorName = theme.ColorNameError
		} else {
			style.ColorName = theme.ColorNamePrimary
		}
		style.Inline = false
		last = &widget.TextSegment{Text: txt, Style: style}
		lastClient = pc.FromClient
		rt.Segments = append(rt.Segments, last)
	}
	f := newDocFrame(v.a)
	f.owner = rt
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(fmt.Sprintf(tr("Stream #%d: %s → %s"), cv.Index, cv.A, cv.B),
		low(widget.NewButtonWithIcon(tr("Copy"), theme.ContentCopyIcon(), func() {
			v.a.fa.Clipboard().SetContent(printable(st.Client) + "\n" + printable(st.Server))
		})),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	note := tr("Red: what the client sent; blue: the server.")
	if st.Gap {
		note += " " + tr("Packets are missing from the capture: the stream stops where they were.")
	}
	nl := widget.NewLabel(note)
	nl.Wrapping = fyne.TextWrapWord
	f.SetContent(container.NewBorder(container.NewVBox(header, nl), nil, nil, nil, container.NewVScroll(rt)))
	f.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			f.Close()
		}
	}
	v.from.openDoc(f)
	f.focus()
}

// netcapDumpcap is dumpcap; tests replace it.
var netcapDumpcap = netcap.Dumpcap

func (a *App) recordNetcap(p *Panel) {
	bin := netcapDumpcap()
	if bin == "" {
		a.showError(errors.New(tr("Put the cursor on a capture (.pcap, .pcapng), or install Wireshark to record one: its dumpcap records (Linux: the wireshark package and the wireshark group; Windows: Wireshark with Npcap).")))
		return
	}
	dir, ok := p.other().currentDirLocal()
	if !ok {
		if dir, ok = p.currentDirLocal(); !ok {
			a.showError(errors.New(tr("Open a folder on this computer in a panel: the capture is saved there.")))
			return
		}
	}
	a.runQuick(tr("Listing the network interfaces…"), func() (func(), error) {
		ifs, err := netcap.Interfaces(context.Background(), bin)
		if err != nil {
			return nil, err
		}
		if len(ifs) == 0 {
			return nil, errors.New(tr("dumpcap sees no interfaces it may capture on."))
		}
		return func() { a.recordForm(p, bin, dir, ifs) }, nil
	})
}

func (a *App) recordForm(p *Panel, bin, dir string, ifs []netcap.Interface) {
	var names []string
	for _, i := range ifs {
		s := i.Name
		if i.Description != "" {
			s += " (" + i.Description + ")"
		}
		names = append(names, s)
	}
	sel := widget.NewSelect(names, nil)
	sel.SetSelectedIndex(0)
	for i, x := range ifs {
		if x.Name == "any" {
			sel.SetSelectedIndex(i)
		}
	}
	secs := newDlgEntry()
	secs.SetText("30")
	filter := newDlgEntry()
	filter.SetPlaceHolder(tr("optional, as in tcpdump: port 53, host 192.0.2.1"))
	note := widget.NewLabel(fmt.Sprintf(tr("Records this computer's traffic into %s. Record only networks that are yours or that you may watch."), dir))
	note.Wrapping = fyne.TextWrapWord
	d := dialog.NewForm(tr("Record network traffic"), tr("Record"), tr("Cancel"), []*widget.FormItem{
		widget.NewFormItem(tr("Interface"), sel),
		widget.NewFormItem(tr("Seconds"), secs),
		widget.NewFormItem(tr("Filter"), filter),
		widget.NewFormItem("", note),
	}, func(ok bool) {
		if !ok {
			return
		}
		n, err := strconv.Atoi(strings.TrimSpace(secs.Text))
		if err != nil || n < 1 || n > 3600 {
			a.showError(errors.New(tr("Seconds: a number from 1 to 3600.")))
			return
		}
		ifc := ifs[sel.SelectedIndex()].Name
		out := filepath.Join(dir, "capture-"+time.Now().Format("20060102-150405")+".pcapng")
		flt := strings.TrimSpace(filter.Text)
		a.runQuick(fmt.Sprintf(tr("Recording for %d seconds…"), n), func() (func(), error) {
			if err := netcap.Record(context.Background(), bin, ifc, flt, n, out); err != nil {
				if errors.Is(err, netcap.ErrNoRights) {
					return nil, errors.New(tr("Capturing needs the right to: on Linux, be in the wireshark group (then log in again); on Windows, Npcap installed."))
				}
				return nil, err
			}
			c, err := netcap.Read(out)
			if err != nil {
				return nil, err
			}
			return func() {
				a.refreshBoth()
				a.netcapDoc(p, out, c)
			}, nil
		})
	}, a.win)
	d.Resize(fyne.NewSize(560, 340))
	armForm(a.win, d, secs, secs, filter)
}
