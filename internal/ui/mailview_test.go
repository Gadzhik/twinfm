package ui

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"fyne.io/fyne/v2/widget"
)

type fakeMailDNS map[string][]string

func (f fakeMailDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := f[strings.TrimSuffix(name, ".")]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}
func (fakeMailDNS) LookupMX(_ context.Context, n string) ([]*net.MX, error) {
	return nil, &net.DNSError{Err: "no such host", Name: n, IsNotFound: true}
}
func (fakeMailDNS) LookupIPAddr(_ context.Context, n string) ([]net.IPAddr, error) {
	return nil, &net.DNSError{Err: "no such host", Name: n, IsNotFound: true}
}
func (fakeMailDNS) LookupAddr(_ context.Context, n string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", Name: n, IsNotFound: true}
}

func TestMailView(t *testing.T) {
	old := mailResolver
	mailResolver = fakeMailDNS{"example.org": {"v=spf1 ip4:192.0.2.25 -all"}, "_dmarc.example.org": {"v=DMARC1; p=reject"}}
	t.Cleanup(func() { mailResolver = old })
	dir := t.TempDir()
	b, err := os.ReadFile("../maldoc/testdata/made-up.msg")
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "locked.msg"), b)
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "locked.msg")
	uiDoWait(func() { app.runAction("mailcheck") })
	waitFor(t, func() bool { return strings.Contains(docText(app), "dangerous signs") })
	rows := func() []string {
		var out []string
		uiDoWait(func() {
			l := app.panels[1].doc.owner.(*docList)
			for i := 0; i < l.Length(); i++ {
				o := l.CreateItem()
				l.UpdateItem(i, o)
				out = append(out, o.(*widget.Label).Text)
			}
		})
		return out
	}
	all := strings.Join(rows(), "\n")
	for _, w := range []string{"✗  the shown name holds another address (support@bank.example.net); the real sender is help@example.org",
		"Attachments (2)", "✗  invoice.pdf.exe  · 4.0 KB — Windows program", "Servers it passed, the first one first",
		"1. 198.51.100.7 → mx.example.org (ESMTP)", "2. mx.example.org [192.0.2.25] → inbound.example.com (ESMTPS)", "(+3s)",
		"It came into the receiving service from 192.0.2.25", "https://bank.example.net/login  →  http://203.0.113.9/login"} {
		if !strings.Contains(all, w) {
			t.Errorf("no %q in\n%s", w, all)
		}
	}
	if txt := docText(app); !strings.Contains(txt, "Subject:     Your account is locked") || !strings.Contains(txt, "Outlook message (.msg): ") {
		t.Error(txt)
	}
	// online, after the question
	uiDoWait(func() { app.panels[1].doc.onRune('o') })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "_dmarc.example.org") })
	tapButton(t, app, "Check")
	waitFor(t, func() bool {
		return strings.Contains(strings.Join(rows(), "\n"), "today's SPF record of example.org allows 192.0.2.25")
	})
	all = strings.Join(rows(), "\n")
	if !strings.Contains(all, "DMARC passes: example.org") {
		t.Error(all)
	}
	// save the attachment
	uiDoWait(func() {
		for i, s := range rows() {
			if strings.Contains(s, "invoice.pdf.exe  ·") {
				app.panels[1].doc.owner.(*docList).Select(i)
			}
		}
	})
	uiDoWait(func() { app.panels[1].doc.onRune('s') })
	saved := filepath.Join(dir, "locked.msg attachments", "invoice.pdf.exe")
	waitFor(t, func() bool { _, err := os.Stat(saved); return err == nil })
	if got, _ := os.ReadFile(saved); len(got) != 4096 || string(got[:2]) != "MZ" {
		t.Error(len(got))
	}
	// Windows asks before running it: it is marked as from the internet
	if runtime.GOOS == "windows" {
		if z, err := os.ReadFile(saved + ":Zone.Identifier"); err != nil || !strings.Contains(string(z), "ZoneId=3") {
			t.Errorf("no mark of the web: %q %v", z, err)
		}
	}
	// and nothing is made in the working folder (the mark went there)
	if _, err := os.Stat("invoice.pdf.exe"); err == nil {
		os.Remove("invoice.pdf.exe")
		t.Error("a file was made in the working folder")
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{"inner › run.hta": "run.hta", "../../x.exe": "_.._x.exe", "a\u202Efdp.exe": "a_fdp.exe", " . ": "attachment", "c:\\w\\x.doc": "c__w_x.doc"} {
		if got := safeName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
