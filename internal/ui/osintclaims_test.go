package ui

import (
	"encoding/json"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai/aitest"
	"twinfm/internal/osint"
)

// The model's word is not taken: a quote it gives must be in the data and
// hold the statement's values. A date taken from another line, a made-up
// subdomain and a fact with no quote are shown first.
func TestClaimsCheck(t *testing.T) {
	material := "domain: example-shop.test\n\n| Name | Issued |\n|---|---|\n| shop.example-shop.test | 2025-03-14 |\n| mail.example-shop.test | 2026-01-09 |\n"
	answer := "shop существовал уже к 14 марта 2025, mail — к 14.03.2025, есть dev.example-shop.test."
	claims, _ := json.Marshal(map[string]any{"claims": []osint.Claim{
		{Statement: "shop.example-shop.test существовал уже к 14 марта 2025", Kind: "fact", Quote: "shop.example-shop.test | 2025-03-14"},
		{Statement: "mail.example-shop.test существовал уже к 14.03.2025", Kind: "fact", Quote: "mail.example-shop.test | 2026-01-09"},
		{Statement: "есть поддомен dev.example-shop.test", Kind: "guess", Quote: ""},
		{Statement: "проверьте DNS", Kind: "advice", Quote: ""},
	}})
	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.LMStudio = true
	srv.Reply = func(r aitest.Request) (string, string, int) {
		if strings.Contains(r.Text(), "<answer>") {
			return string(claims), "", 0
		}
		return answer, "", 0
	}
	a := duApp(t, t.TempDir())
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API()
	defer func() { aiName = "Claude" }()
	var v *askView
	uiDoWait(func() {
		v = a.showAsk("OSINT — example-shop.test", material, "what was found")
		v.input.SetText("когда появились поддомены?")
		v.ask()
	})
	waitFor(t, func() bool {
		var last string
		uiDoWait(func() { last = v.last })
		return last != ""
	})
	// the check without the model: a date nowhere in the data in any form;
	// 14.03.2025 is there (as 2025-03-14, another line's): the statement
	// check finds that one
	if got := strings.Join(notInMaterial(answer+" Выпущен 20.02.2025.", material, "example-shop.test"), " | "); got != "20.02.2025" {
		t.Errorf("not in material: %q", got)
	}
	var b *widget.Button
	uiDoWait(func() {
		b = v.claimsButton(answer, material, "", "example-shop.test")
		v.log.Add(b)
		test.Tap(b)
	})
	var md string
	waitFor(t, func() bool {
		uiDoWait(func() {
			last := v.log.Objects[len(v.log.Objects)-1]
			if c, ok := last.(*fyne.Container); ok && len(c.Objects) == 2 {
				if rt, ok := c.Objects[1].(*widget.RichText); ok {
					md = segText(rt.Segments)
				}
			}
		})
		return md != ""
	})
	for _, want := range []string{"1 facts rest on the data, 2 do not, 1 guesses", "✗ mail.example-shop.test существовал уже к 14.03.2025 — in the data 14.03.2025 belongs to something else", "✗ есть поддомен dev.example-shop.test — nowhere in the data: dev.example-shop.test", "✓ shop.example-shop.test существовал уже к 14 марта 2025 — rests on: «shop.example-shop.test | 2025-03-14»", "· проверьте DNS"} {
		if !strings.Contains(md, want) {
			t.Errorf("no %q in\n%s", want, md)
		}
	}
	if i, j := strings.Index(md, "✗"), strings.Index(md, "✓"); i < 0 || j < i {
		t.Error("the statements to look at are not first")
	}
	if !b.Hidden {
		t.Error("the button stays")
	}
}

// segText is the text of rich text segments, lists' items included.
func segText(segs []widget.RichTextSegment) string {
	var b strings.Builder
	for _, s := range segs {
		switch s := s.(type) {
		case *widget.ListSegment:
			for _, it := range s.Items {
				b.WriteString(segText([]widget.RichTextSegment{it}))
			}
		case *widget.ParagraphSegment:
			b.WriteString(segText(s.Texts) + "\n")
		default:
			b.WriteString(s.Textual())
		}
	}
	return b.String()
}
