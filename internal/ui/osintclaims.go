package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/osint"
)

// The OSINT answer checked statement by statement: the model splits it and
// quotes the material for each statement; TwinFM checks the quotes and the
// values itself (osint.CheckClaims), nothing of the model's word is taken.

const claimsPrompt = `You check an answer of an OSINT assistant against the material it was given. Split the answer into its separate statements about what is investigated (one fact, guess or step each; leave out greetings and headings). For each give:
- statement: the statement, short, in the answer's language, with its values (dates, addresses, numbers, names) exactly as the answer has them;
- kind: "fact" for what the answer says the data show, also what it draws from them (as "existed by <date>" from a certificate's date); "guess" only where the answer itself says likely, possibly, probably, may or perhaps; "advice" for a next step, a command, a site to open or a general method;
- quote: for a fact, the words of the material it rests on, copied exactly, character for character (one line or a part of a line; join two places with " … "); "" if nothing in the material says it. Never quote the answer, never change or translate the material's words.
Give each statement once.
Statements resting on the user's knowledge base (the <knowledge> part) quote it the same way.`

var claimsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"claims": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"statement": map[string]any{"type": "string"},
					"kind":      map[string]any{"type": "string", "enum": []string{"fact", "guess", "advice"}},
					"quote":     map[string]any{"type": "string"},
				},
				"required":             []string{"statement", "kind", "quote"},
				"additionalProperties": false,
			},
		},
	},
	"required":             []string{"claims"},
	"additionalProperties": false,
}

// claimsButton checks reply against material (with the knowledge that went
// along) when pressed, and shows the result in the conversation.
func (v *askView) claimsButton(reply, material, knowledgeText, target string) *widget.Button {
	var b *widget.Button
	b = widget.NewButtonWithIcon(tr("Check each statement against the data"), theme.ConfirmIcon(), func() {
		b.Disable()
		b.SetText(tr("Checking each statement…"))
		c := v.a.aiClientFor(v.kind) // agreed to with the first question
		c.SetNoThinking(true)        // copying quotes needs no reasoning: a reasoning model took over 8 minutes
		ctx := v.ctx
		go func() {
			var out struct {
				Claims []osint.Claim `json:"claims"`
			}
			text := "<material>\n" + material + "</material>\n"
			if knowledgeText != "" {
				text += "<knowledge>\n" + knowledgeText + "</knowledge>\n"
			}
			text += "\n<answer>\n" + reply + "\n</answer>"
			err := c.AskJSON(ctx, claimsPrompt, []ai.Turn{{User: true, Text: text}}, "medium", claimsSchema, &out)
			uiDo(func() {
				if ctx.Err() != nil {
					return
				}
				b.SetText(tr("Check each statement against the data"))
				if err != nil {
					b.Enable()
					v.a.aiError(err)
					return
				}
				b.Hide()
				checks, left := osint.CheckClaims(reply, material+"\n"+knowledgeText, target, out.Claims)
				t := widget.NewRichTextFromMarkdown(claimsMarkdown(checks, left))
				t.Wrapping = fyne.TextWrapWord
				v.log.Add(container.NewVBox(widget.NewSeparator(), t))
				v.scroll.ScrollToBottom()
			})
		}()
	})
	return b
}

// claimsMarkdown shows the checks, the statements to look at first, and
// what of the answer the split left out.
func claimsMarkdown(cs []osint.ClaimCheck, left []osint.Leftover) string {
	if len(cs) == 0 && len(left) == 0 {
		return "*" + tr("No statements found in the answer.") + "*"
	}
	var b strings.Builder
	n := map[osint.ClaimStatus]int{}
	for _, c := range cs {
		n[c.Status]++
	}
	good := n[osint.ClaimSupported] + n[osint.ClaimSupportedLine]
	bad := len(cs) - good - n[osint.ClaimNotFact]
	fmt.Fprintf(&b, "**%s** %s\n\n", tr("Statement check:"), fmt.Sprintf(tr("%d facts rest on the data, %d do not, %d guesses and advice."), good, bad, n[osint.ClaimNotFact]))
	quote := func(c osint.ClaimCheck) string { return ": «" + mdInline(c.Quote) + "»" }
	for st := osint.ClaimRewritten; st <= osint.ClaimNotFact; st++ {
		for _, c := range cs {
			if c.Status != st {
				continue
			}
			mark, why := "✗", ""
			miss := strings.Join(c.Missing, ", ")
			switch st {
			case osint.ClaimRewritten:
				why = fmt.Sprintf(tr("the check changed the answer's words (%s is not in the answer): check this one yourself"), miss)
			case osint.ClaimQuoteMissing:
				why = tr("the quote is not in the data") + quote(c)
			case osint.ClaimValuesNowhere:
				why = fmt.Sprintf(tr("nowhere in the data: %s"), miss)
			case osint.ClaimValuesApart:
				why = fmt.Sprintf(tr("in the data %s belongs to something else"), miss)
			case osint.ClaimValuesDiffer:
				why = fmt.Sprintf(tr("the quoted data do not say %s"), miss) + quote(c)
			case osint.ClaimNoQuote:
				why = tr("no quote: its values are in the data, the statement is not checked")
			case osint.ClaimSupported:
				mark, why = "✓", tr("rests on")+quote(c)
			case osint.ClaimSupportedLine:
				mark, why = "✓", tr("its quote was miscopied; this line of the data holds it")+quote(c)
			case osint.ClaimNotFact:
				mark = "·"
				if c.Kind == "guess" {
					why = tr("a guess: check it before trusting it")
				} else {
					why = tr("advice")
				}
			}
			fmt.Fprintf(&b, "- %s %s — *%s*\n", mark, mdInline(c.Statement), why)
		}
	}
	if len(left) > 0 {
		fmt.Fprintf(&b, "\n**%s**\n\n", tr("Left out of the statements, checked by TwinFM:"))
		for _, l := range left {
			switch {
			case len(l.Apart) > 0:
				fmt.Fprintf(&b, "- ✗ %s — *%s*\n", mdInline(l.Text), fmt.Sprintf(tr("in the data %s belongs to something else"), strings.Join(l.Apart, ", ")))
			default:
				fmt.Fprintf(&b, "- ✗ %s — *%s*\n", mdInline(l.Text), tr("nowhere in the data"))
			}
		}
	}
	return b.String()
}

// mdInline keeps text from being read as Markdown inside a list line.
// Fyne shows a backslash escape as it is, so the few marks that would
// change the text are swapped for look-alikes; | _ # [ ] show as they are.
func mdInline(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.NewReplacer("*", "∗", "`", "'", "<", "‹", ">", "›").Replace(s)
}
