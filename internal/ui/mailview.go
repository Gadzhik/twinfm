package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/mailcheck"
	"twinfm/internal/maldoc"
)

// Checking an e-mail: who really sent it, the servers on its way, the
// receiving server's verdict and, when asked, the signatures over DNS;
// links that lie about where they go; dangerous attachments.

var mailResolver mailcheck.Resolver = net.DefaultResolver

func (a *App) showMailCheck() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	e, has := t.current()
	if !ok || !has || e.IsDir || !mailcheck.IsMail(e.Name) {
		a.showError(errors.New(tr("Put the cursor on an e-mail saved as .eml or .msg.")))
		return
	}
	path := filepath.Join(dir, e.Name)
	a.runQuick(fmt.Sprintf(tr("Reading %s…"), e.Name), func() (func(), error) {
		r, err := mailcheck.Read(path)
		if err != nil {
			return nil, err
		}
		return func() { a.mailDoc(p, r) }, nil
	})
}

type mailRow struct {
	text   string
	imp    widget.Importance
	head   bool
	detail string
	att    *mailcheck.Attachment
}

func mailFindingRow(f maldoc.Finding, indent string) mailRow {
	mark, imp := maldocMark(f.Level)
	s := indent + mark + "  " + maldocText(f)
	if f.Where != "" {
		s += "  · " + f.Where
	}
	return mailRow{text: s, imp: imp, detail: f.Detail}
}

func mailRows(r *mailcheck.Report) []mailRow {
	var rows []mailRow
	head := func(s string) { rows = append(rows, mailRow{text: s, head: true}) }
	head(tr("Signs"))
	if len(r.Findings) == 0 {
		rows = append(rows, mailRow{text: "      " + tr("nothing found in the headers and links")})
	}
	for _, f := range r.Findings {
		rows = append(rows, mailFindingRow(f, "      "))
	}
	if len(r.Attachments) > 0 {
		head(fmt.Sprintf(tr("Attachments (%d) — S saves the one selected"), len(r.Attachments)))
		for i := range r.Attachments {
			at := &r.Attachments[i]
			mark, imp := "·", widget.MediumImportance
			if len(at.Report.Findings) > 0 {
				mark, imp = maldocMark(at.Report.Worst())
			}
			s := "      " + mark + "  " + at.Name + "  · " + humanSize(int64(len(at.Data)))
			if at.Report.Kind != "" {
				s += " — " + tr(at.Report.Kind)
			}
			rows = append(rows, mailRow{text: s, imp: imp, att: at, detail: at.Type})
			for _, f := range at.Report.Findings {
				rw := mailFindingRow(f, "            ")
				rw.att = at
				rows = append(rows, rw)
			}
		}
	}
	if len(r.Hops) > 0 {
		head(tr("Servers it passed, the first one first"))
		var prev time.Time
		for i, h := range r.Hops {
			s := fmt.Sprintf("      %d. ", i+1)
			if h.From != "" {
				s += h.From
				if h.IP != "" && h.IP != h.From {
					s += " [" + h.IP + "]"
				}
				s += " → "
			}
			s += h.By
			if h.With != "" {
				s += " (" + h.With + ")"
			}
			if !h.Time.IsZero() {
				s += "  · " + h.Time.Local().Format("2006-01-02 15:04:05")
				if !prev.IsZero() {
					d := h.Time.Sub(prev)
					s += fmt.Sprintf("  (%+ds)", int(d.Seconds()))
				}
				prev = h.Time
			}
			rows = append(rows, mailRow{text: s, detail: h.Raw})
		}
		if e, ok := r.Entry(); ok {
			rows = append(rows, mailRow{text: "      " + fmt.Sprintf(tr("It came into the receiving service from %s; what is written about the servers before it can be forged."), e.IP), imp: widget.MediumImportance})
		}
	}
	if len(r.Links) > 0 {
		head(fmt.Sprintf(tr("Links (%d)"), len(r.Links)))
		for i, l := range r.Links {
			if i == 300 {
				rows = append(rows, mailRow{text: "      …"})
				break
			}
			s := "      " + l.Href
			if l.Text != "" && l.Text != l.Href {
				s = "      " + clip(l.Text, 60) + "  →  " + l.Href
			}
			rows = append(rows, mailRow{text: s, detail: l.Href})
		}
	}
	return rows
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func (a *App) mailDoc(p *Panel, r *mailcheck.Report) {
	f := newDocFrame(a)
	rows := mailRows(r)
	sel := -1
	detail := widget.NewLabel("")
	detail.Wrapping = fyne.TextWrapWord
	detail.TextStyle = fyne.TextStyle{Monospace: true}
	list := newDocList(f,
		func() int { return len(rows) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			l.Text, l.Importance = rows[i].text, rows[i].imp
			l.TextStyle = fyne.TextStyle{Bold: rows[i].head}
			l.Refresh()
		})
	list.OnSelected = func(i widget.ListItemID) {
		sel = i
		detail.SetText(rows[i].detail)
		f.Unfocus()
	}
	field := func(name, v string) string {
		if v == "" {
			return ""
		}
		return fmt.Sprintf("%-12s %s\n", name+":", v)
	}
	headText := field(tr("From"), r.From) + field(tr("Reply-To"), r.ReplyTo) + field("Return-Path", r.ReturnPath) +
		field(tr("To"), clip(r.To, 200)) + field(tr("Subject"), r.Subject) + field(tr("Date"), r.Date)
	hl := widget.NewLabel(strings.TrimRight(headText, "\n"))
	hl.TextStyle = fyne.TextStyle{Monospace: true}
	hl.Truncation = fyne.TextTruncateEllipsis
	sum := widget.NewLabel("")
	sum.Wrapping = fyne.TextWrapWord
	summary := func() {
		bad, warn := 0, 0
		count := func(fs []maldoc.Finding) {
			for _, x := range fs {
				switch x.Level {
				case maldoc.Bad:
					bad++
				case maldoc.Warn:
					warn++
				}
			}
		}
		count(r.Findings)
		for _, at := range r.Attachments {
			count(at.Report.Findings)
		}
		sum.SetText(fmt.Sprintf(tr("%s: %d dangerous signs, %d to look at."), tr(r.Kind), bad, warn) + " " +
			tr("Nothing in the mail is opened or run. O checks the signatures online (asks first), T shows the text, S saves an attachment, Q moves the mail into quarantine."))
	}
	summary()
	all := func() string {
		var b strings.Builder
		b.WriteString(headText + "\n")
		for _, x := range rows {
			b.WriteString(x.text + "\n")
		}
		return b.String()
	}
	online := func() {
		q := r.Queries()
		if len(q) == 0 {
			a.setStatusNote(tr("Nothing to check online: the mail names no sender's domain"))
			return
		}
		msg := tr("Ask the DNS servers of this computer about these names?") + "\n\n" + strings.Join(q, "\n") + "\n\n" +
			tr("Nothing is sent to the sender, but the owners of these domains may see that they were looked up. The records are today's: an old mail may fail because a key or a record was changed since.")
		confirm(a.win, tr("Check the signatures online"), msg, tr("Check"), func(yes bool) {
			if !yes {
				return
			}
			a.runQuick(tr("Checking the signatures…"), func() (func(), error) {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				r.Online(ctx, mailResolver)
				return func() {
					rows = mailRows(r)
					sel = -1
					list.UnselectAll()
					list.Refresh()
					detail.SetText("")
					summary()
				}, nil
			})
		})
	}
	saveAtt := func() {
		if sel < 0 || rows[sel].att == nil {
			a.setStatusNote(tr("Select an attachment first"))
			return
		}
		at := rows[sel].att
		dir := r.Path + " " + tr("attachments")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			a.showError(err)
			return
		}
		name, err := writeNew(dir, safeName(at.Name), at.Data)
		if err != nil {
			a.showError(err)
			return
		}
		out := filepath.Join(dir, name) // writeNew gives the name only
		markFromInternet(out)
		a.refreshBoth()
		a.setStatusNote(fmt.Sprintf(tr("Saved: %s"), out))
	}
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("E-mail — ")+filepath.Base(r.Path),
		low(widget.NewButtonWithIcon(tr("Check online…"), theme.SearchIcon(), online)),
		low(widget.NewButtonWithIcon(tr("Copy all"), theme.ContentCopyIcon(), func() { a.fa.Clipboard().SetContent(all()) })),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	f.owner = list
	f.SetContent(container.NewBorder(container.NewVBox(header, hl, sum), container.NewVScroll(detail), nil, nil, list))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyUp, fyne.KeyDown:
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			sel = max(0, min(len(rows)-1, sel+d))
			list.Select(sel)
			list.ScrollTo(sel)
		}
	}
	f.onRune = func(ch rune) {
		switch ch {
		case 'o', 'O', 'щ', 'Щ':
			online()
		case 's', 'S', 'ы', 'Ы':
			saveAtt()
		case 't', 'T', 'е', 'Е':
			a.mailText(p, r)
		case 'q', 'Q', 'й', 'Й':
			msg := fmt.Sprintf(tr("Move %s into quarantine? It is kept in a zip encrypted with the password \"infected\" and removed from here; it can be restored."), r.Path)
			confirm(a.win, tr("Quarantine"), msg, tr("Quarantine"), func(yes bool) {
				if !yes {
					return
				}
				reason := tr("e-mail")
				if len(r.Findings) > 0 {
					reason = maldocText(r.Findings[0])
				}
				if _, err := a.quarantineStore().Add(r.Path, reason, time.Now()); err != nil {
					a.showError(err)
					return
				}
				a.refreshBoth()
				a.setStatusNote(fmt.Sprintf(tr("Quarantined: %d"), 1))
				f.Close()
			})
		}
	}
	p.other().openDoc(f)
	f.focus()
}

// mailText shows the mail's text, as plain text (HTML is never shown as a page).
func (a *App) mailText(p *Panel, r *mailcheck.Report) {
	f := newDocFrame(a)
	text := r.Text
	if text == "" {
		text = tr("(no text)")
	}
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Text — ")+filepath.Base(r.Path),
		low(widget.NewButtonWithIcon(tr("Copy all"), theme.ContentCopyIcon(), func() { a.fa.Clipboard().SetContent(text) })),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	lb := widget.NewLabel(text)
	lb.Wrapping = fyne.TextWrapWord
	f.owner = lb
	f.SetContent(container.NewBorder(header, nil, nil, nil, container.NewVScroll(lb)))
	f.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			f.Close()
		}
	}
	p.other().openDoc(f)
	f.focus()
}

// safeName makes an attachment's name a plain file name.
func safeName(s string) string {
	if i := strings.LastIndex(s, "›"); i >= 0 {
		s = s[i+len("›"):]
	}
	s = strings.Map(func(c rune) rune {
		switch {
		case c < 32, c == '/', c == '\\', c == ':', c == '*', c == '?', c == '"', c == '<', c == '>', c == '|',
			c == '\u202E', c == '\u202D', c == '\u2066', c == '\u2067', c == '\u2068':
			return '_'
		}
		return c
	}, strings.TrimSpace(s))
	s = strings.Trim(s, ". ")
	if s == "" {
		s = "attachment"
	}
	return s
}

// markFromInternet marks a saved attachment as coming from the internet,
// so that Windows asks before running it (the Zone.Identifier stream).
func markFromInternet(path string) {
	if runtime.GOOS == "windows" {
		_ = os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o644)
	}
}
