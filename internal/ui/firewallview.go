package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/firewall"
	"twinfm/internal/maldoc"
)

// Firewall rules explained: a rule file under the cursor, or this
// computer's own rules (read as root, only read).

// fwAdmin runs the reading script as root through the system's password
// dialog; tests replace it.
var fwAdmin = func(ctx context.Context, script string) ([]byte, error) {
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, "pkexec", "sh", "-c", script)
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && (ee.ExitCode() == 126 || ee.ExitCode() == 127) {
			return nil, errors.New(tr("The password was not given: nothing was read."))
		}
		if msg := strings.TrimSpace(errb.String()); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, err
	}
	return out.Bytes(), nil
}

// fwListening gives the ports programs listen on; tests replace it.
var fwListening = firewall.Listening

func isRuleFile(path string) bool {
	n := strings.ToLower(filepath.Base(path))
	switch filepath.Ext(n) {
	case ".nft", ".rules", ".v4", ".v6":
		return true
	case ".json", ".conf", ".txt", "":
		return strings.Contains(n, "nft") || strings.Contains(n, "iptables") || strings.Contains(n, "ruleset") || strings.Contains(n, "firewall")
	}
	return false
}

func (a *App) showFirewall() {
	p := a.activePanel()
	if t := p.tab(); t != nil {
		if dir, ok := p.currentDirLocal(); ok {
			if e, has := t.current(); has && !e.IsDir && isRuleFile(e.Name) {
				path := filepath.Join(dir, e.Name)
				a.runQuick(fmt.Sprintf(tr("Reading %s…"), e.Name), func() (func(), error) {
					l, err := firewall.File(context.Background(), path)
					if err != nil {
						return nil, err
					}
					return func() { a.firewallDoc(p, l, path, nil) }, nil
				})
				return
			}
		}
	}
	if runtime.GOOS != "linux" {
		a.showError(errors.New(tr("nftables is the firewall of Linux. Put the cursor on a rule file (from nft -j list ruleset, nft list ruleset or iptables-save) to have it explained here.")))
		return
	}
	confirm(a.win, tr("Firewall rules"), tr("Read the firewall rules of this computer? Only root may read them, so the system asks for your password. They are only read: nothing is changed. (To explain a rule file instead, put the cursor on it.)"), tr("Read"), func(yes bool) {
		if !yes {
			return
		}
		a.runQuick(tr("Reading the firewall rules…"), func() (func(), error) {
			l, err := firewall.Live(context.Background(), fwAdmin)
			if err != nil {
				return nil, err
			}
			ls := fwListening(context.Background())
			return func() { a.firewallDoc(p, l, "", ls) }, nil
		})
	})
}

func fwSay(p firewall.Phrase) string { return firewall.Render(p, tr) }

func fwFinding(f maldoc.Finding, indent string) mailRow {
	mark, imp := maldocMark(f.Level)
	s := indent + mark + "  " + fwSay(firewall.Phrase{Text: f.Text, Args: f.Args})
	if f.Where != "" {
		s += "  · " + f.Where
	}
	return mailRow{text: s, imp: imp, detail: f.Detail}
}

func fwPaths(r firewall.Result) string {
	return strings.Join(firewall.PathLines(r, fwSay), "\n")
}

func fwHook(c *firewall.Chain) string {
	switch c.Hook {
	case "input":
		return tr("packets coming to this computer")
	case "forward":
		return tr("packets passing through it to other computers")
	case "output":
		return tr("packets this computer sends")
	case "prerouting":
		return tr("packets as they arrive, before it is decided where they go")
	case "postrouting":
		return tr("packets as they leave")
	case "ingress", "egress":
		return tr("packets at the network card")
	case "":
		return tr("called from other rules")
	}
	return c.Hook
}

func fwRows(l *firewall.Loaded, ls []firewall.Listen) []mailRow {
	rep := l.Rules.Explain(ls)
	var rows []mailRow
	head := func(s string) { rows = append(rows, mailRow{text: s, head: true}) }
	head(tr("What stands out"))
	for _, n := range l.Notes {
		if n == "legacy" {
			rows = append(rows, mailRow{text: "      !  " + tr("iptables works in its legacy mode here: its rules are not part of nftables and are not seen"), imp: widget.WarningImportance})
		}
	}
	for _, f := range rep.Findings {
		rows = append(rows, fwFinding(f, "      "))
	}
	if len(rep.Ports) > 0 {
		head(tr("Ports: new connections from the network to this computer's own address"))
	}
	for _, pr := range rep.Ports {
		name := ""
		if pr.Risky != "" {
			name = " (" + pr.Risky + ")"
		}
		s := fmt.Sprintf("      %s %d%s — IPv4: %s, IPv6: %s", strings.ToUpper(pr.Proto), pr.Port, name, tr(firewall.OutcomeText(pr.V4.Outcome)), tr(firewall.OutcomeText(pr.V6.Outcome)))
		if pr.Listened {
			who := pr.Listens
			if who == "" {
				who = tr("a program of another user")
			}
			s += "  · " + fmt.Sprintf(tr("listening: %s"), who)
		} else if ls != nil {
			s += "  · " + tr("nothing listens")
		}
		imp := widget.MediumImportance
		if pr.V4.Outcome == firewall.Allowed || pr.V6.Outcome == firewall.Allowed {
			imp = widget.SuccessImportance
			if pr.Risky != "" {
				imp = widget.WarningImportance
			}
		}
		var d []string
		for _, x := range []struct {
			f string
			r firewall.Result
		}{{"IPv4", pr.V4}, {"IPv6", pr.V6}} {
			if x.r.Outcome != firewall.NotHere {
				d = append(d, x.f+":\n"+fwPaths(x.r))
			}
		}
		rows = append(rows, mailRow{text: s, imp: imp, detail: strings.Join(d, "\n\n")})
	}
	for _, cd := range rep.Chains {
		c := cd.C
		s := fmt.Sprintf(tr("Chain %s (table %s %s): %s"), c.Name, c.Family, c.Table, fwHook(c))
		if c.Base() {
			pol := tr("let it through")
			if c.Policy == "drop" {
				pol = tr("drop it without an answer")
			}
			s += "; " + fmt.Sprintf(tr("when no rule decides: %s"), pol)
		}
		head(s)
		if len(cd.Rules) == 0 {
			rows = append(rows, mailRow{text: "      " + tr("no rules")})
		}
		for i, rd := range cd.Rules {
			var cs, as []string
			for _, p := range rd.Conds {
				cs = append(cs, fwSay(p))
			}
			for _, p := range rd.Actions {
				as = append(as, fwSay(p))
			}
			act := strings.Join(as, ", ")
			if act == "" {
				act = tr("go on with the next rule")
			}
			var line string
			if len(cs) == 0 {
				line = fmt.Sprintf(tr("Every packet: %s."), act)
			} else {
				line = fmt.Sprintf(tr("If %s: %s."), strings.Join(cs, tr(" and ")), act)
			}
			imp := widget.MediumImportance
			if rd.Unreached {
				line += "  " + tr("(never reached)")
				imp = widget.WarningImportance
			}
			if rd.R.Comment != "" {
				line += "  · " + rd.R.Comment
			}
			rows = append(rows, mailRow{text: fmt.Sprintf("      %d.  %s", i+1, line), imp: imp, detail: rd.R.Text()})
		}
	}
	return rows
}

// firewallDoc shows the explanation in the other panel.
func (a *App) firewallDoc(host *Panel, l *firewall.Loaded, path string, ls []firewall.Listen) {
	rows := fwRows(l, ls)
	f := newDocFrame(a)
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
	what := tr(l.Kind)
	if path != "" {
		what = filepath.Base(path) + " — " + what
	}
	copyAll := func() {
		var s []string
		for _, r := range rows {
			s = append(s, r.text)
		}
		a.fa.Clipboard().SetContent(strings.Join(s, "\n"))
		a.setStatusNote(tr("The explanation was copied."))
	}
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Firewall rules — ")+what,
		low(widget.NewButtonWithIcon(tr("Copy (C)"), theme.ContentCopyIcon(), copyAll)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	hl := widget.NewLabel(tr("What each rule does, in words, and what happens to a new connection from the network on each port. Where the answer depends on who sends it or another check, it says on what. The rule as written is shown below when one is selected."))
	hl.Wrapping = fyne.TextWrapWord
	f.owner = list
	f.SetContent(container.NewBorder(container.NewVBox(header, hl), container.NewVScroll(detail), nil, nil, list))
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
		}
	}
	f.onRune = func(ch rune) {
		if ch == 'c' || ch == 'C' || ch == 'с' || ch == 'С' {
			copyAll()
		}
	}
	host.other().openDoc(f)
	f.focus()
}
