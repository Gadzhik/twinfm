package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/sqlitedb"
)

const sqlLimit = 1000 // rows shown of a result

// sqlView browses a SQLite database, read-only.
type sqlView struct {
	a      *App
	db     *sqlitedb.DB
	name   string
	frame  *docFrame
	objs   []sqlitedb.Object
	cur    int
	tables *docList
	query  *dlgEntry
	grid   *widget.Table
	status *widget.Label
	res    *sqlitedb.Result
	top    int    // first row scrolled to, for PgUp / PgDn
	note   string // Claude's explanation, shown with the next result
	auto   string // the query put in by opening a table
	runs   int    // queries started: only the latest one's answer is shown
	ctx    context.Context
	cancel context.CancelFunc
}

func (a *App) showSQLite(db *sqlitedb.DB, objs []sqlitedb.Object, name string) *sqlView {
	v := &sqlView{a: a, db: db, name: name, objs: objs}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	fr := newDocFrame(a)
	fr.owner = v
	fr.title = "SQLite — " + name
	v.frame = fr
	fr.onClosed = func() { v.cancel(); db.Close() }
	btn := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, fn)
		b.Importance = widget.LowImportance
		return b
	}
	header, _ := docHeader(fmt.Sprintf(tr("SQLite — %s (read-only)"), name),
		btn(tr("Run (Ctrl+Enter)"), theme.MediaPlayIcon(), v.run),
		btn(trAI("Claude writes SQL (Ctrl+I)"), theme.QuestionIcon(), v.askSQL),
		btn("", theme.DocumentIcon(), v.showSchema),
		btn("", theme.ViewFullScreenIcon(), func() { fr.toggleMaximize() }),
		btn("", theme.CancelIcon(), fr.Close))
	v.tables = newDocList(v.frame, func() int { return len(v.objs) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i >= len(v.objs) {
				return
			}
			ob := v.objs[i]
			l := o.(*widget.Label)
			switch {
			case ob.Type == "view":
				l.SetText(ob.Name + "  " + tr("(view)"))
			default:
				l.SetText(fmt.Sprintf("%s  (%d)", ob.Name, ob.Rows))
			}
		})
	v.tables.OnSelected = func(i widget.ListItemID) {
		if i != v.cur || v.res == nil {
			v.cur = i
			v.openTable()
		}
		fr.focus()
	}
	v.query = newDlgEntry()
	v.query.MultiLine = true
	v.query.Wrapping = fyne.TextWrapWord
	v.query.TextStyle.Monospace = true
	v.query.SetMinRowsVisible(3)
	v.query.SetPlaceHolder(tr("SQL to run (only reading), or a question in plain words for Ctrl+I"))
	v.query.ctrlEnter = v.run
	v.query.ctrlKeys = map[fyne.KeyName]func(){fyne.KeyI: v.askSQL}
	v.query.onEsc = fr.focus
	v.grid = widget.NewTable(
		func() (int, int) {
			if v.res == nil {
				return 0, 0
			}
			return len(v.res.Rows), len(v.res.Cols)
		},
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(id widget.TableCellID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			if v.res == nil || id.Row >= len(v.res.Rows) || id.Col >= len(v.res.Cols) {
				l.SetText("")
				return
			}
			s := strings.ReplaceAll(v.res.Rows[id.Row][id.Col], "\n", "⏎")
			l.Importance = widget.MediumImportance
			if s == "NULL" {
				l.Importance = widget.LowImportance
			}
			l.SetText(s)
		})
	v.grid.ShowHeaderRow = true
	v.grid.CreateHeader = func() fyne.CanvasObject {
		l := widget.NewLabel("")
		l.TextStyle.Bold = true
		l.Truncation = fyne.TextTruncateEllipsis
		return l
	}
	v.grid.UpdateHeader = func(id widget.TableCellID, o fyne.CanvasObject) {
		l := o.(*widget.Label)
		if v.res != nil && id.Col >= 0 && id.Col < len(v.res.Cols) {
			l.SetText(v.res.Cols[id.Col])
		} else {
			l.SetText("")
		}
	}
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	split := container.NewHSplit(v.tables, container.NewBorder(v.query, nil, nil, nil, v.grid))
	split.Offset = 0.22
	fr.SetContent(container.NewBorder(header, v.status, nil, nil, split))
	fr.onKey = v.key
	fr.onRune = func(r rune) { // typing starts a query (a table's own is replaced)
		if v.query.Text == v.auto {
			v.query.SetText("")
		}
		a.win.Canvas().Focus(v.query)
		v.query.TypedRune(r)
	}
	fr.shortcuts["Ctrl+I"] = v.askSQL
	fr.shortcuts["Ctrl+C"] = v.copyResult
	a.activePanel().other().openDoc(fr)
	fr.focus()
	if len(objs) > 0 {
		v.tables.Select(0)
	} else {
		v.status.SetText(tr("The database has no tables."))
	}
	return v
}

func (v *sqlView) key(ev *fyne.KeyEvent) {
	switch ev.Name {
	case fyne.KeyUp:
		if v.cur > 0 {
			v.tables.Select(v.cur - 1)
		}
	case fyne.KeyDown:
		if v.cur+1 < len(v.objs) {
			v.tables.Select(v.cur + 1)
		}
	case fyne.KeyPageDown, fyne.KeyPageUp:
		if v.res == nil || len(v.res.Rows) == 0 {
			return
		}
		d := 20
		if ev.Name == fyne.KeyPageUp {
			d = -20
		}
		v.top = max(0, min(len(v.res.Rows)-1, v.top+d))
		v.grid.ScrollTo(widget.TableCellID{Row: v.top, Col: 0})
	case fyne.KeyReturn, fyne.KeyEnter:
		v.openTable()
	case fyne.KeyF3:
		v.showSchema()
	case fyne.KeyEscape, fyne.KeyF10:
		v.frame.Close()
	}
}

// openTable shows the table under the cursor.
func (v *sqlView) openTable() {
	if v.cur < 0 || v.cur >= len(v.objs) {
		return
	}
	v.auto = "SELECT * FROM " + sqlitedb.Quote(v.objs[v.cur].Name)
	v.query.SetText(v.auto)
	v.run()
}

// run runs the query in the field.
func (v *sqlView) run() {
	q := strings.TrimSpace(v.query.Text)
	if q == "" {
		return
	}
	note := v.note
	v.note = ""
	v.status.SetText(tr("Running…"))
	v.runs++
	run := v.runs
	go func() {
		ctx, cancel := context.WithTimeout(v.ctx, time.Minute)
		res, err := v.db.Query(ctx, q, sqlLimit)
		cancel()
		uiDo(func() {
			// a later query (the next table under the cursor) is the one
			// to show, though this one answered last
			if v.ctx.Err() != nil || run != v.runs {
				return
			}
			if err != nil {
				v.status.Importance = widget.DangerImportance
				v.status.SetText(err.Error())
				return
			}
			v.status.Importance = widget.MediumImportance
			v.setResult(res, note)
		})
	}()
}

func (v *sqlView) setResult(res *sqlitedb.Result, note string) {
	v.res, v.top = res, 0
	// widths from the header and the first rows, within reason
	cw := fyne.MeasureText("M", theme.TextSize(), fyne.TextStyle{}).Width
	for c, name := range res.Cols {
		n := len([]rune(name)) + 2
		for r := 0; r < len(res.Rows) && r < 50; r++ {
			n = max(n, len([]rune(res.Rows[r][c])))
		}
		v.grid.SetColumnWidth(c, cw*float32(min(max(n, 4), 40))*0.75+theme.Padding()*4)
	}
	v.grid.Refresh()
	v.grid.ScrollToTop()
	s := fmt.Sprintf(tr("%d rows"), len(res.Rows))
	if res.More {
		s = fmt.Sprintf(tr("the first %d rows"), len(res.Rows))
	}
	if v.db.Copy {
		s = tr("a copy: another program is using the file") + " · " + s
	}
	if note != "" {
		v.status.SetText(fmt.Sprintf("%s · %s · %s", s, res.Elapsed.Round(time.Millisecond), note))
		return
	}
	v.status.SetText(fmt.Sprintf("%s · %s   %s", s, res.Elapsed.Round(time.Millisecond),
		trAI("Enter: open table   type: SQL   Ctrl+Enter: run   Ctrl+I: Claude writes SQL   Ctrl+C: copy rows   F3: schema   Esc: close")))
}

// copyResult copies the rows shown as tab-separated text.
func (v *sqlView) copyResult() {
	if v.res == nil {
		return
	}
	var sb strings.Builder
	sb.WriteString(strings.Join(v.res.Cols, "\t") + "\n")
	for _, r := range v.res.Rows {
		sb.WriteString(strings.Join(r, "\t") + "\n")
	}
	v.a.win.Clipboard().SetContent(sb.String())
	v.status.SetText(fmt.Sprintf(tr("Copied %d rows"), len(v.res.Rows)))
}

func (v *sqlView) showSchema() {
	s, err := v.db.Schema(v.ctx)
	if err != nil {
		v.a.showError(err)
		return
	}
	v.a.showText(tr("Schema — ")+v.name, s)
}

// aiSQL is Claude's query for a question.
type aiSQL struct {
	SQL         string `json:"sql"`
	Explanation string `json:"explanation"`
}

const sqlSystemPrompt = `You write one SQLite query that answers the user's question about their database, whose schema is given.
Only read: a single SELECT (a WITH before it is fine). Quote identifiers that need it with double quotes. Prefer readable column names (AS). When the question asks for a list, order it sensibly.
If the question cannot be answered from this schema, leave sql empty and say why in the explanation.
Write the explanation in the language of the question, in one or two sentences.`

var sqlSchemaJSON = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"sql":         map[string]any{"type": "string"},
		"explanation": map[string]any{"type": "string"},
	},
	"required":             []string{"sql", "explanation"},
	"additionalProperties": false,
}

// askSQL sends the schema and the question in the field (no data) and
// puts the query Claude writes in its place, then runs it.
func (v *sqlView) askSQL() {
	q := strings.TrimSpace(v.query.Text)
	if q == "" || strings.HasPrefix(strings.ToUpper(q), "SELECT ") {
		v.a.win.Canvas().Focus(v.query)
		v.query.SetText("")
		v.status.SetText(tr("Write a question in plain words in the field, then Ctrl+I."))
		return
	}
	schema, err := v.db.Schema(v.ctx)
	if err != nil {
		v.a.showError(err)
		return
	}
	req := "<schema>\n" + schema + "</schema>\n\nQuestion: " + q
	v.a.withAI(tr("the database's schema (no rows) and your question"), len(req), func(c *ai.Client) {
		v.status.SetText(trAI("Claude is writing the query…"))
		go func() {
			var out aiSQL
			err := c.AskJSON(v.ctx, v.a.knowledgeSystem(v.ctx, "sql", sqlSystemPrompt, req), []ai.Turn{{User: true, Text: req}}, "medium", sqlSchemaJSON, &out)
			uiDo(func() {
				if v.ctx.Err() != nil {
					return
				}
				if err != nil {
					v.status.SetText("")
					v.a.aiError(err)
					return
				}
				if strings.TrimSpace(out.SQL) == "" {
					v.status.SetText(out.Explanation)
					return
				}
				v.query.SetText(out.SQL)
				v.note = out.Explanation
				v.run()
			})
		}()
	}, func() { v.a.win.Canvas().Focus(v.query) })
}
