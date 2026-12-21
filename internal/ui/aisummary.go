package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/pics"
	"twinfm/internal/vfs"
)

// Summaries in quick view (Alt+Shift+I): what the file under the cursor
// is, in a few lines, under its preview. Turned on, every file the cursor
// stays on gets one: free and private with a local model.

const summaryPrompt = `You summarize files for someone browsing them in a file manager. Say what the file is and what is in it, in 2 to 4 short sentences or up to 5 short bullet points. No preamble, no headings. Reply in %s.

Be exact: state only what the file shows. Write the file's name exactly as given, never translated. Numbers, dates, names and places come from the file as they are written. A photo's EXIF data (date, place) are facts about that same photo; do not contradict them from how the picture looks. Whether a date is past or future, judge only by today's date: %s. Anything you infer is marked as a guess ("probably").`

// summaries are kept for the session: file + size + time + model → text.
var summaries = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

// summaryPane is the summary area of a quick view.
type summaryPane struct {
	q      *quickView
	box    *fyne.Container
	text   *widget.RichText
	status *widget.Label
	on     bool // summarize each file the cursor stays on
	agreed bool // consent given for this session (Claude)
	cancel context.CancelFunc
	gen    int

	// what the quick view shows
	f    vfs.FS
	full string
	e    vfs.Entry
}

func newSummaryPane(q *quickView) *summaryPane {
	s := &summaryPane{q: q, text: widget.NewRichTextFromMarkdown(""), status: widget.NewLabel("")}
	s.text.Wrapping = fyne.TextWrapWord
	s.status.TextStyle.Italic = true
	s.status.Truncation = fyne.TextTruncateEllipsis
	scroll := container.NewVScroll(s.text)
	scroll.SetMinSize(fyne.NewSize(0, 120))
	s.box = container.NewBorder(container.NewVBox(widget.NewSeparator(), s.status), nil, nil, nil, scroll)
	s.box.Hide()
	return s
}

// button is the quick view header's switch.
func (s *summaryPane) button() *widget.Button {
	b := widget.NewButtonWithIcon("", theme.DocumentIcon(), func() { s.toggle() })
	b.Importance = widget.LowImportance
	return b
}

func (s *summaryPane) toggle() {
	s.on = !s.on
	if !s.on {
		s.stop()
		s.box.Hide()
		return
	}
	s.box.Show()
	s.run()
}

func (s *summaryPane) stop() {
	s.gen++
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

// shown is told what the quick view shows now.
func (s *summaryPane) shown(f vfs.FS, full string, e vfs.Entry) {
	s.f, s.full, s.e = f, full, e
	if !s.on {
		return
	}
	s.stop()
	gen := s.gen
	s.text.ParseMarkdown("")
	s.status.SetText("")
	// wait until the cursor rests: moving through a list asks nothing
	time.AfterFunc(700*time.Millisecond, func() {
		uiDo(func() {
			if gen == s.gen && s.on {
				s.run()
			}
		})
	})
}

func summaryKey(a *App, f vfs.FS, full string, e vfs.Entry) string {
	return fmt.Sprintf("%s|%s|%d|%d|%s", f.ID(), full, e.Size, e.ModTime.UnixNano(), a.aiModel())
}

// run summarizes what is shown.
func (s *summaryPane) run() {
	a := s.q.app
	if s.f == nil {
		return
	}
	f, full, e := s.f, s.full, s.e
	key := summaryKey(a, f, full, e)
	summaries.Lock()
	cached, ok := summaries.m[key]
	summaries.Unlock()
	if ok {
		s.text.ParseMarkdown(cached)
		s.status.SetText(fmt.Sprintf(trAI("Summary by Claude · %s"), e.Name))
		return
	}
	s.stop()
	gen := s.gen
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.status.SetText(tr("Reading…"))
	go func() {
		turn, what, err := summaryMaterial(ctx, f, full, e)
		uiDo(func() {
			if gen != s.gen {
				return
			}
			if err != nil || turn.Text == "" {
				msg := tr("Nothing to summarize here.")
				if err != nil {
					msg = err.Error()
				}
				s.status.SetText(msg)
				return
			}
			kind := "chat"
			if len(turn.Images) > 0 {
				kind = "vision"
			}
			ask := func(c *ai.Client) {
				if gen != s.gen {
					return
				}
				s.agreed = true
				s.status.SetText(fmt.Sprintf(trAI("Claude is reading %s…"), e.Name))
				c.OnThinking = func() {
					uiDo(func() {
						if gen == s.gen {
							s.status.SetText(fmt.Sprintf(tr("%s is thinking…"), c.Name()))
						}
					})
				}
				go func() {
					var sb strings.Builder
					reply, err := c.Ask(ctx, a.knowledgeSystem(ctx, "summary", fmt.Sprintf(summaryPrompt, langName(), todayISO()), turn.Text), []ai.Turn{turn}, "low", func(p string) {
						sb.WriteString(p)
						txt := sb.String()
						uiDo(func() {
							if gen == s.gen {
								s.text.ParseMarkdown(txt)
							}
						})
					})
					uiDo(func() {
						if err == nil {
							// kept even when the cursor has moved on: coming back
							// shows it at once (the key again: before the first
							// answer the local model's name may not have been known)
							summaries.Lock()
							summaries.m[key] = reply
							summaries.m[summaryKey(a, f, full, e)] = reply
							summaries.Unlock()
						}
						if gen != s.gen {
							return
						}
						if err != nil {
							s.status.SetText("")
							s.on = false
							s.box.Hide()
							a.aiError(err)
							return
						}
						s.text.ParseMarkdown(reply)
						s.status.SetText(fmt.Sprintf(trAI("Summary by Claude · %s"), e.Name))
					})
				}()
			}
			if s.agreed && kind == "chat" {
				ask(a.aiClientFor(kind))
				return
			}
			a.withAIFor(kind, what, len(turn.Text), ask, func() {
				if gen == s.gen {
					s.on = false
					s.box.Hide()
				}
			})
		})
	}()
}

// summaryMaterial is what a summary is made from: a text file's
// beginning, a picture, a folder's listing.
func summaryMaterial(ctx context.Context, f vfs.FS, full string, e vfs.Entry) (ai.Turn, string, error) {
	t := ai.Turn{User: true}
	switch {
	case e.IsDir:
		var sb strings.Builder
		n := 0
		listTree(ctx, f, full, "", 1, &n, &sb)
		t.Text = fmt.Sprintf("<folder path=%q>\n%s</folder>\n\nWhat is this folder?", e.Name, sb.String())
		return t, tr("the folder's listing"), nil
	case pics.IsPicture(e.Name):
		img, err := askPicture(f, full)
		if err != nil {
			return t, "", err
		}
		t.Text, t.Images = fmt.Sprintf("The picture %s. What does it show?", e.Name), [][]byte{img}
		what := tr("the picture, made smaller")
		if facts, gps := photoFacts(f, full); facts != "" {
			t.Text = fmt.Sprintf("The picture %s.\nThis same picture's file says (EXIF):\n%sWhat does it show?", e.Name, facts)
			if gps {
				what += tr(", with the place where the photo was taken")
			}
		} else {
			t.Text = fmt.Sprintf("The picture %s.\nIts file has no EXIF date or position: a date or place you see in the picture is what the picture shows, not the file's data; say so.\nWhat does it show?", e.Name)
		}
		return t, what, nil
	}
	b, cut, err := readUpTo(f, full, 48<<10)
	if err != nil {
		return t, "", err
	}
	if len(b) == 0 || isBinary(b) {
		return t, "", nil
	}
	more := ""
	if cut {
		more = "\n(the file goes on)"
	}
	t.Text = fmt.Sprintf("<file name=%q size=\"%d\">\n%s%s\n</file>", e.Name, e.Size, b, more)
	return t, fmt.Sprintf(tr("the beginning of %s"), e.Name), nil
}

// langName is the interface language, for the model's replies.
// textLang tells a model which language to write its texts in: small
// local models otherwise pick one at random.
func textLang(task string) string {
	return "Write the text fields (explanations, comments, summaries) in " + taskLang(task) + "."
}

// taskLang names the language a task is written in, as far as its letters
// tell: Cyrillic is Russian, plain Latin letters are English; otherwise the
// interface language.
func taskLang(task string) string {
	latin, cyr, other := 0, 0, 0
	for _, r := range task {
		switch {
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
			latin++
		case r >= 0x0400 && r <= 0x04FF:
			cyr++
		case unicode.IsLetter(r):
			other++
		}
	}
	switch {
	case cyr > 0 && cyr >= latin:
		return "Russian"
	case latin > 0 && cyr == 0 && other == 0:
		return "English"
	}
	return langName()
}

func langName() string {
	if curLang == "ru" {
		return "Russian"
	}
	return "English"
}

// summarize turns the summary on for the quick view, opening it first.
func (a *App) summarize() {
	if a.qvTarget == nil {
		a.toggleQuickView()
	}
	if a.qvTarget == nil {
		return
	}
	s := a.qvTarget.qv.sum
	if !s.on {
		s.toggle()
	}
}
