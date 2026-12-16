package ui

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/geo"
	"twinfm/internal/knowledge"
	"twinfm/internal/ops"
	"twinfm/internal/pics"
	"twinfm/internal/vfs"
)

// Limits of what goes to Claude with the first question.
const (
	askFileMax   = 256 << 10 // one text file
	askTotalMax  = 800 << 10 // everything together
	askListMax   = 400       // entries of folder listings
	askListDepth = 3
	askPicMax    = 8    // pictures sent to a model that sees them
	askPicSide   = 1024 // pixels: pictures are made smaller to this
)

const askSystemPrompt = `You are the assistant inside TwinFM, a two-panel file manager. The user shows you files or folders from their computer or a server they are connected to, and asks about them.

Answer in the language of the user's question. Be concise and concrete: refer to files by name, and to lines when it helps.
Use Markdown: code blocks for code, configuration and shell commands; headings only for long answers.
You cannot act on the files or run anything. When you suggest a command or an edit, say what it does and what to check before running it, and never claim that you ran or changed anything.
A picture may come with what its own file says (EXIF): when and with what camera it was taken and its GPS position, with the nearest town found in a list built into TwinFM. That is about the same picture you see, not another one: give it as facts from the file, together with what the picture shows. Then check that they fit: where the climate, plants, buildings, writing, light or season in the picture do not fit the file's place or time, say so plainly, as your opinion and what it rests on (the file's data may be wrong or changed, or the picture was taken elsewhere); do not make the place fit the picture or the picture fit the place. A place written in the file by name (XMP, IPTC) was typed by a program or a person, not measured. Where the file has no position, you may guess the place from what the picture shows (writing, language, buildings, nature, weather) and the time of year or day from light and season; say plainly that it is a guess and what it rests on.
Some contents may be left out (binary files, or a size limit); the material says so where it happens. Do not guess what they contain.`

// askView is a conversation with Claude about files, shown in a panel.
type askView struct {
	a       *App
	frame   *docFrame
	context string // the files, sent with the first question
	what    string // "3 files, 1 folder" for the consent and the status
	size    int
	turns   []ai.Turn
	ctx     context.Context
	cancel  context.CancelFunc
	busy    bool

	log    *fyne.Container // the conversation
	scroll *container.Scroll
	input  *dlgEntry
	send   *widget.Button
	status *widget.Label
	last   string          // the last answer, for Copy
	images [][]byte        // pictures, sent with the first question
	kind   string          // "chat", or "vision" with pictures
	quick  *fyne.Container // the ready questions
	system string          // the instructions; "" = askSystemPrompt
	// topics are the works whose knowledge goes along (see knowledge.go);
	// nil: "ask"
	topics []string
	// knowledge went with the last question
	knowledge knowledge.Picked
	// onAnswer runs after each answer (the OSINT panel offers its Overpass
	// query)
	onAnswer func(reply string)
	// trimmed: characters of the material a local model's context had
	// no room for
	trimmed int
}

// askClaude opens a conversation about the selection, or the file under
// the cursor, or the current folder.
func (a *App) askClaude() {
	p := a.activePanel()
	t := p.tab()
	items := p.selectedItems()
	title := ""
	if len(items) == 0 { // ".." under the cursor: the folder itself
		e, err := t.fs.Stat(t.path)
		if err != nil {
			a.showError(err)
			return
		}
		e.Name = vfs.Base(t.path)
		items = []ops.Item{{Path: t.path, Entry: e}}
	}
	if len(items) == 1 {
		title = items[0].Entry.Name
	} else {
		title = fmt.Sprintf(tr("%d items"), len(items))
	}
	fs := t.fs
	a.runQuick(tr("Reading…"), func() (func(), error) {
		text, what, images, err := askMaterial(context.Background(), fs, items)
		if err != nil {
			return nil, err
		}
		return func() {
			v := a.showAsk(title, text, what)
			if len(images) > 0 {
				v.images, v.kind = images, "vision"
				for _, im := range images {
					v.size += len(im)
				}
				v.setStatus("")
				v.input.SetPlaceHolder(trAI("Ask about the picture (Claude sees it; Ctrl+Enter sends)"))
				v.setQuick(tr("Where and when was it taken?"), tr("What is in the picture?"), tr("Explain what this is"))
			}
		}, nil
	})
}

// askMaterial puts the items' contents and listings into one text;
// pictures are returned apart, made smaller, for a model that sees them.
func askMaterial(ctx context.Context, f vfs.FS, items []ops.Item) (string, string, [][]byte, error) {
	var sb strings.Builder
	var files, dirs int
	var images [][]byte
	placed := false // a photo says where it was taken
	dated := false  // and when
	budget := askTotalMax
	for _, it := range items {
		if !it.Entry.IsDir && pics.IsPicture(it.Entry.Name) && len(images) < askPicMax {
			files++
			fmt.Fprintf(&sb, "<picture path=%q size=\"%d\">", locDisplay(f, it.Path), it.Entry.Size)
			if img, err := askPicture(f, it.Path); err == nil {
				images = append(images, img)
				fmt.Fprintf(&sb, "(picture %d of those attached)", len(images))
			} else {
				fmt.Fprintf(&sb, "(could not be read: %v)", err)
			}
			if facts, gps := photoFacts(f, it.Path); facts != "" {
				sb.WriteString("\nThis same picture's file says (EXIF):\n" + facts)
				placed = placed || gps
				dated = true
			}
			sb.WriteString("</picture>\n\n")
			continue
		}
		if it.Entry.IsDir {
			dirs++
			fmt.Fprintf(&sb, "<folder path=%q>\n", locDisplay(f, it.Path))
			n := 0
			listTree(ctx, f, it.Path, "", 0, &n, &sb)
			if n >= askListMax {
				fmt.Fprintf(&sb, "(the listing stops after %d entries)\n", askListMax)
			}
			sb.WriteString("</folder>\n\n")
			continue
		}
		files++
		fmt.Fprintf(&sb, "<file path=%q size=\"%d\">\n", locDisplay(f, it.Path), it.Entry.Size)
		switch {
		case budget <= 0:
			sb.WriteString("(contents left out: the size limit for one request was reached)\n")
		default:
			b, cut, err := readUpTo(f, it.Path, min(askFileMax, budget))
			switch {
			case err != nil:
				fmt.Fprintf(&sb, "(could not be read: %v)\n", err)
			case isBinary(b):
				sb.WriteString("(a binary file: contents left out)\n")
			default:
				budget -= len(b)
				sb.Write(b)
				if len(b) > 0 && b[len(b)-1] != '\n' {
					sb.WriteByte('\n')
				}
				if cut {
					fmt.Fprintf(&sb, "(the file goes on: only its first %d bytes are shown)\n", len(b))
				}
			}
		}
		sb.WriteString("</file>\n\n")
	}
	var parts []string
	if files > 0 {
		parts = append(parts, plural(files, "file"))
	}
	if dirs > 0 {
		parts = append(parts, plural(dirs, "folder"))
	}
	what := strings.Join(parts, ", ")
	if dated {
		// a model's own sense of "now" is its training: without this, last
		// year's photo is "from the future"
		sb.WriteString("Today's date: " + time.Now().Format("2006-01-02") + "\n")
	}
	if placed {
		what += tr(", with the place where the photo was taken")
	}
	return sb.String(), what, images, ctx.Err()
}

// askPicture reads a picture the right way up, at most askPicSide pixels
// wide and high, as JPEG.
func askPicture(f vfs.FS, p string) ([]byte, error) {
	r, err := f.Open(p)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	res, err := pics.Convert(io.LimitReader(r, 64<<20), pics.Options{MaxW: askPicSide, MaxH: askPicSide, Format: "jpg", Quality: 85})
	if err != nil {
		return nil, err
	}
	return res.Data, nil
}

// readUpTo reads up to n bytes; cut tells whether the file is longer.
func readUpTo(f vfs.FS, p string, n int) ([]byte, bool, error) {
	r, err := f.Open(p)
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, int64(n)+1))
	if err != nil {
		return nil, false, err
	}
	if len(b) > n {
		return b[:n], true, nil
	}
	return b, false, nil
}

// listTree writes a folder's entries, indented, down to askListDepth.
func listTree(ctx context.Context, f vfs.FS, dir, indent string, depth int, n *int, sb *strings.Builder) {
	es, err := f.List(dir)
	if err != nil {
		fmt.Fprintf(sb, "%s(could not be listed: %v)\n", indent, err)
		return
	}
	sort.Slice(es, func(i, j int) bool {
		if es[i].IsDir != es[j].IsDir {
			return es[i].IsDir
		}
		return strings.ToLower(es[i].Name) < strings.ToLower(es[j].Name)
	})
	for _, e := range es {
		if *n >= askListMax || ctx.Err() != nil {
			return
		}
		*n++
		if e.IsDir {
			fmt.Fprintf(sb, "%s%s/\n", indent, e.Name)
			if depth+1 < askListDepth && !e.IsLink && !strings.HasPrefix(e.Name, ".") {
				listTree(ctx, f, f.Join(dir, e.Name), indent+"  ", depth+1, n, sb)
			}
			continue
		}
		fmt.Fprintf(sb, "%s%s  %d bytes  %s\n", indent, e.Name, e.Size, e.ModTime.Format("2006-01-02"))
	}
}

func (a *App) showAsk(title, material, what string) *askView {
	v := &askView{a: a, context: material, what: what, size: len(material)}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	f.onClosed = v.cancel
	low := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, fn)
		b.Importance = widget.LowImportance
		return b
	}
	header, _ := docHeader(trAI("Claude — ")+title,
		low(tr("Copy answer"), theme.ContentCopyIcon(), func() {
			if v.last != "" {
				a.win.Clipboard().SetContent(v.last)
			}
			v.focusInput()
		}),
		low(tr("New conversation"), theme.ContentClearIcon(), v.clear),
		low("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() }),
		low("", theme.CancelIcon(), f.Close))
	v.log = container.NewVBox()
	v.scroll = container.NewVScroll(v.log)
	v.input = newDlgEntry()
	v.input.MultiLine = true
	v.input.Wrapping = fyne.TextWrapWord
	v.input.SetMinRowsVisible(3)
	v.input.SetPlaceHolder(tr("Ask about it (Ctrl+Enter sends, Esc closes)"))
	v.input.ctrlEnter = v.ask
	v.input.onEsc = f.Close
	v.send = widget.NewButtonWithIcon(tr("Ask"), theme.MailSendIcon(), v.ask)
	v.send.Importance = widget.HighImportance
	quick := container.NewHBox()
	v.quick = quick
	v.setQuick(tr("Explain what this is"), tr("Find problems"), tr("Summarize"))
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	v.setStatus("")
	bottom := container.NewVBox(quick, container.NewBorder(nil, nil, nil, v.send, v.input), v.status)
	f.SetContent(container.NewBorder(header, bottom, nil, nil, v.scroll))
	f.focusObj = v.input
	a.activePanel().other().openDoc(f)
	f.focus()
	return v
}

// setQuick puts the ready questions above the input.
func (v *askView) setQuick(qs ...string) {
	v.quick.RemoveAll()
	if v.input.ctrlKeys == nil {
		v.input.ctrlKeys = map[fyne.KeyName]func(){}
	}
	for i, q := range qs {
		run := func() { v.input.SetText(q); v.ask() }
		b := widget.NewButton(fmt.Sprintf("%s  Ctrl+%d", q, i+1), run)
		b.Importance = widget.LowImportance
		v.quick.Add(b)
		v.input.ctrlKeys[fyne.KeyName(fmt.Sprint(i+1))] = run
	}
	v.quick.Refresh()
}

func (v *askView) focusInput() { v.a.win.Canvas().Focus(v.input) }

func (v *askView) setStatus(extra string) {
	s := fmt.Sprintf(tr("%s (%s) go along with the first question · %s"), v.what, humanSize(int64(v.size)), v.a.aiModel())
	if v.trimmed > 0 {
		s += "   ·   " + fmt.Sprintf(tr("%s left out to fit the context"), humanSize(int64(v.trimmed)))
	}
	if extra != "" {
		s = extra + "   ·   " + s
	}
	v.status.SetText(s)
}

// clear starts over: the files go along again with the next question.
func (v *askView) clear() {
	if v.busy {
		v.cancel()
		v.ctx, v.cancel = context.WithCancel(context.Background())
		v.frame.onClosed = v.cancel
	}
	v.turns, v.last = nil, ""
	v.log.Objects = nil
	v.log.Refresh()
	v.setStatus("")
	v.focusInput()
}

// ask sends the question in the input field.
func (v *askView) ask() {
	q := strings.TrimSpace(v.input.Text)
	if q == "" || v.busy {
		return
	}
	run := func(c *ai.Client) {
		v.busy = true
		v.send.Disable()
		v.input.SetText("")
		you := widget.NewLabel(q)
		you.Wrapping = fyne.TextWrapWord
		you.TextStyle.Bold = true
		answer := widget.NewRichTextFromMarkdown("…")
		answer.Wrapping = fyne.TextWrapWord
		box := container.NewVBox(widget.NewSeparator(), you, answer)
		v.log.Add(box)
		v.scroll.ScrollToBottom()
		text := q
		if len(v.turns) == 0 {
			text = "<material>\n" + v.context + "</material>\n\n" + q
		}
		first := ai.Turn{User: true, Text: text}
		if len(v.turns) == 0 {
			first.Images = v.images
		}
		turns := append(append([]ai.Turn(nil), v.turns...), first)
		v.setStatus(trAI("Claude is writing…"))
		ctx := v.ctx
		c.OnThinking = func() {
			uiDo(func() {
				if ctx.Err() == nil {
					v.setStatus(fmt.Sprintf(tr("%s is thinking…"), c.Name()))
				}
			})
		}
		c.OnTrim = func(n int) {
			uiDo(func() {
				if ctx.Err() == nil {
					v.trimmed = n
				}
			})
		}
		go func() {
			var sb strings.Builder
			var shown time.Time
			writing := false
			system := v.system
			if system == "" {
				system = askSystemPrompt
			}
			topics := v.topics
			if topics == nil {
				topics = []string{"ask"}
			}
			kq := q
			if len(turns) == 1 {
				kq += "\n" + headRunes(v.context, 2000)
			}
			kn := v.a.pickKnowledge(ctx, topics, kq)
			system = withKnowledge(system, kn)
			if note := knowledgeNote(kn); note != "" {
				uiDo(func() {
					if ctx.Err() == nil {
						l := widget.NewLabel(note)
						l.Wrapping = fyne.TextWrapWord
						l.Importance = widget.LowImportance
						box.Add(l)
					}
				})
			}
			reply, err := c.Ask(ctx, system, turns, "medium", func(piece string) {
				if !writing {
					writing = true
					uiDo(func() {
						if ctx.Err() == nil {
							v.setStatus(trAI("Claude is writing…"))
						}
					})
				}
				sb.WriteString(piece)
				if time.Since(shown) < 80*time.Millisecond {
					return // markdown is parsed again for each update: not too often
				}
				shown = time.Now()
				s := sb.String()
				uiDo(func() {
					if ctx.Err() == nil {
						answer.ParseMarkdown(s)
						v.scroll.ScrollToBottom()
					}
				})
			})
			uiDo(func() {
				if ctx.Err() != nil {
					return // closed or started over
				}
				v.busy = false
				v.send.Enable()
				if err != nil {
					answer.ParseMarkdown("*" + tr("No answer.") + "*")
					v.input.SetText(q)
					v.setStatus("")
					v.a.aiError(err)
					return
				}
				v.turns = append(turns, ai.Turn{Text: reply})
				v.last = reply
				v.knowledge = kn
				if v.onAnswer != nil {
					defer v.onAnswer(reply)
				}
				answer.ParseMarkdown(reply)
				v.scroll.ScrollToBottom()
				v.setStatus("")
				v.focusInput()
			})
		}()
	}
	kind := v.kind
	if kind == "" {
		kind = "chat"
	}
	if len(v.turns) > 0 {
		run(v.a.aiClientFor(kind)) // agreed to with the first question
		return
	}
	v.a.withAIFor(kind, v.what, v.size, run, v.focusInput)
}

// photoFacts is what a photo's EXIF says, for a model: the date, the
// camera, the GPS position and the town nearest to it (from the list built
// into TwinFM: the position is not sent anywhere to be named). gps tells
// whether the photo has a position.
func photoFacts(f vfs.FS, p string) (facts string, gps bool) {
	r, err := f.Open(p)
	if err != nil {
		return "", false
	}
	defer r.Close()
	e, err := pics.ReadExif(io.LimitReader(r, 64<<20)) // a HEIC may keep its EXIF at its end; a JPEG is read only up to its picture
	if err != nil {
		if l := nameTimeLine(vfs.Base(p), nil, false); l != "" {
			return l + "\n", false
		}
		return "", false
	}
	ls := e.Lines()
	if l := nameTimeLine(vfs.Base(p), e, false); l != "" {
		ls = append(ls, l)
	}
	if e.HasGPS {
		if n, ok := geo.Nearest(e.Lat, e.Lon); ok {
			ls = append(ls, "Place (nearest town): "+n.String())
		}
	}
	if len(ls) == 0 {
		return "", false
	}
	return strings.Join(ls, "\n") + "\n", e.HasGPS
}
