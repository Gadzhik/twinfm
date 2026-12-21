package ui

import (
	"context"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode"

	"twinfm/internal/ai"
	"twinfm/internal/geo"
	"twinfm/internal/ops"
	"twinfm/internal/pics"
	"twinfm/internal/vfs"
)

// aiRenameMax is how many names go to Claude at most; up to
// aiRenamePics pictures go along so they can be named by what they show.
const (
	aiRenameMax  = 500
	aiRenamePics = 12
)

type aiRename struct {
	Renames []aiRenameItem `json:"renames"`
	Note    string         `json:"note"`
}

type aiRenameItem struct {
	Old  string `json:"old"`
	Seen string `json:"seen"` // what its own picture shows, said before its name
	New  string `json:"new"`
}

var aiRenameSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"renames": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"old": map[string]any{"type": "string", "description": "A name exactly as given"},
					// said first, the picture tied to its name: a model
					// naming five pictures in one go otherwise lets the
					// names slip one along (seen with qwen3-vl-8b)
					"seen": map[string]any{"type": "string", "description": "When pictures are attached: what this name's own picture shows (the things and the scene in it), in a few words, never its number; empty otherwise"},
					"new":  map[string]any{"type": "string", "description": "Its new name: a file name only, no folders"},
				},
				"required":             []string{"old", "seen", "new"},
				"additionalProperties": false,
			},
		},
		"note": map[string]any{"type": "string", "description": "Only what the user must check before renaming (names that did not fit the description, guesses made), in the user's language; empty if nothing. Do not list what was renamed or kept."},
	},
	"required":             []string{"renames", "note"},
	"additionalProperties": false,
}

const aiRenamePrompt = `You rename files as the user describes. You get the names (with size and modification date) and the description.
When pictures are attached, they are the files in the order of the names (each name says which picture is its own), and you may name them by what they show; name each file only by its own picture: for each, first say what its picture shows ("seen"), then its name. An example in the description shows the form of a name, not what a picture shows.
A name's line may say what its picture shows: name it by that, as if you saw it, in the form the description asks for (its number of words, case, separator), choosing the main things, not copying the whole line. Make each name from its own line only, never from the line before or after it.
A photo's line may say when it was taken and where (from its EXIF data, the place named from a list of towns): those are facts, use them when the description asks for a date or a place. The modification date is when the file was last changed, not when the photo was taken.
Keep the names' language and alphabet unless the description asks for another.
Give every name a new name, in the same order; a name the description does not touch keeps its name. Keep extensions unless asked to change them. Never put "/" or "\" in a name and never give two files the same name. Do not invent facts that are not in the names, sizes or dates; if the description needs them, keep the name and say so in the note.`

// aiRenameMaterial is what Claude gets: the description and the names.
func aiRenameMaterial(entries []vfs.Entry, desc string) string {
	return aiRenameMaterialWith(entries, nil, desc)
}

// aiRenameMaterialWith adds what photos' EXIF says (facts[i] for
// entries[i], "" for none).
func aiRenameMaterialWith(entries []vfs.Entry, facts []string, desc string) string {
	var b strings.Builder
	b.WriteString("Names (name, size in bytes, modified):\n")
	for i, e := range entries {
		kind := ""
		if e.IsDir {
			kind = " (folder)"
		}
		fmt.Fprintf(&b, "%s%s\t%d\t%s", e.Name, kind, e.Size, e.ModTime.Format("2006-01-02 15:04"))
		if i < len(facts) && facts[i] != "" {
			b.WriteString("\t" + facts[i])
		}
		b.WriteByte('\n')
	}
	b.WriteString("\nDescription: " + desc)
	return b.String()
}

// applyAIRename maps Claude's answer onto entries: a name it left out or
// changed beyond recognition keeps its name.
func applyAIRename(entries []vfs.Entry, ans aiRename) []string {
	by := map[string]string{}
	for _, r := range ans.Renames {
		if n := strings.TrimSpace(r.New); n != "" {
			by[r.Old] = n
		}
	}
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name
		if n, ok := by[e.Name]; ok {
			// a name given without its extension keeps the old one: a
			// photo named "red-apple" would no longer open as a picture
			if ext := path.Ext(e.Name); !e.IsDir && ext != "" && path.Ext(n) == "" {
				n += ext
			}
			out[i] = n
		}
	}
	return out
}

// askAIRename asks Claude for new names; done runs on the UI thread with
// the names (nil on failure or when the user backed out).
func (a *App) askAIRename(f vfs.FS, items []ops.Item, entries []vfs.Entry, desc string, done func(names []string, note string)) {
	if len(entries) > aiRenameMax {
		a.info(tr("Batch rename"), fmt.Sprintf(trAI("Claude renames at most %d items at a time."), aiRenameMax))
		done(nil, "")
		return
	}
	req := aiRenameMaterial(entries, desc) // for the size; the photos' dates are added below
	// only pictures, and not many: they go along to be named by content
	seeing := len(items) <= aiRenamePics
	for _, it := range items {
		seeing = seeing && !it.Entry.IsDir && pics.IsPicture(it.Entry.Name)
	}
	what := fmt.Sprintf(tr("the description and %d names with sizes and dates"), len(entries))
	kind := "chat"
	if seeing {
		what = fmt.Sprintf(tr("the description and %d pictures, made smaller"), len(entries))
		kind = "vision"
	}
	a.withAIFor(kind, what, len(req), func(c *ai.Client) {
		a.runQuick(trAI("Claude is thinking…"), func() (func(), error) {
			// what photos' EXIF says, read here, off the UI thread: the
			// files may be on a server
			var facts []string
			for _, it := range items {
				facts = append(facts, "")
				if !it.Entry.IsDir && pics.IsPicture(it.Entry.Name) {
					facts[len(facts)-1] = photoBrief(f, it.Path)
				}
			}
			if len(items) != len(entries) {
				facts = nil
			} else if seeing {
				facts = numberPictures(facts)
			}
			turn := ai.Turn{User: true, Text: aiRenameMaterialWith(entries, facts, desc)}
			if seeing {
				for _, it := range items {
					img, err := askPicture(f, it.Path)
					if err != nil {
						return nil, err
					}
					turn.Images = append(turn.Images, img)
				}
			}
			system := a.knowledgeSystem(context.Background(), "rename", aiRenamePrompt, desc+"\n"+turn.Text)
			out, err := askRename(context.Background(), c, system, entries, facts, turn, desc)
			if err != nil {
				return func() { a.aiError(err); done(nil, "") }, nil
			}
			names, note := applyAIRename(entries, out), out.Note
			if seeing {
				for _, n := range copiedExamples(desc, entries, names) {
					note = strings.TrimSpace(note + "\n" + fmt.Sprintf(tr("%s is the example from the description, word for word: check that it fits its picture."), n))
				}
			}
			return func() { done(names, note) }, nil
		})
	}, func() { done(nil, "") })
}

// askRename asks for the new names. With pictures it asks twice: what
// each picture shows, with the pictures, then the names, from the text
// alone, each line saying what its own picture shows. Asked at once, a
// small model mixed them up: qwen3-vl-8b said rightly what five photos
// showed, then named the Matterhorn "bridge" after the photo before it.
func askRename(ctx context.Context, c *ai.Client, system string, entries []vfs.Entry, facts []string, turn ai.Turn, desc string) (aiRename, error) {
	var out aiRename
	if err := c.AskJSON(ctx, system, []ai.Turn{turn}, "medium", aiRenameSchema, &out); err != nil || len(turn.Images) == 0 || len(facts) != len(entries) {
		return out, err
	}
	shows := map[string]string{}
	for _, r := range out.Renames {
		if s := seenText(r.Seen); s != "" {
			shows[r.Old] = s
		}
	}
	lines := make([]string, len(entries))
	for i, e := range entries {
		s, ok := shows[e.Name]
		if !ok {
			return out, nil // a picture not described: the first answer stands
		}
		lines[i] = strings.TrimPrefix(strings.TrimPrefix(facts[i], fmt.Sprintf("picture %d of the attached", i+1)), "; ")
		lines[i] = strings.TrimPrefix(lines[i]+"; its picture shows: "+s, "; ")
	}
	var named aiRename
	text := aiRenameMaterialWith(entries, lines, desc)
	if err := c.AskJSON(ctx, system, []ai.Turn{{User: true, Text: text}}, "medium", aiRenameSchema, &named); err != nil {
		return out, nil // the first answer stands
	}
	for i := range named.Renames {
		named.Renames[i].Seen = shows[named.Renames[i].Old]
	}
	return named, nil
}

// pictureLabel is what numberPictures puts before a name's facts and
// what a model may say back as "seen" in place of what the picture shows
// (ministral-3-14b did, for all five).
var pictureLabel = regexp.MustCompile(`(?i)^\W*(the\s+)?(picture|image|photo)\s*(no\.?|number|#)?\s*\d+(\s+of\s+(the\s+)?attached(\s+(pictures|images))?)?\W*`)

// seenText is what a picture was said to show, without a mere "picture
// N of the attached": "" when nothing else is said.
func seenText(s string) string {
	s = strings.TrimSpace(pictureLabel.ReplaceAllString(strings.TrimSpace(s), ""))
	if !strings.ContainsFunc(s, unicode.IsLetter) {
		return ""
	}
	return s
}

// copiedExamples are the new names that are an example from the
// description word for word: a small model naming pictures may take it
// for the name of the first (qwen3-vl-8b did, though it said rightly
// what the picture shows).
func copiedExamples(desc string, entries []vfs.Entry, names []string) []string {
	low := strings.ToLower(desc)
	var out []string
	for i, n := range names {
		stem := strings.TrimSuffix(n, path.Ext(n))
		if i < len(entries) && n != entries[i].Name && len([]rune(stem)) >= 6 && strings.Contains(low, strings.ToLower(stem)) {
			out = append(out, n)
		}
	}
	return out
}

// photoBrief is a photo's date and place on one line, for renaming:
// "taken 2025-07-14 18:05; place: Sochi, Krasnodar Krai, Russia".
func photoBrief(f vfs.FS, p string) string {
	r, err := f.Open(p)
	if err != nil {
		return ""
	}
	defer r.Close()
	e, err := pics.ReadExif(io.LimitReader(r, 64<<20)) // a HEIC may keep its EXIF at its end; a JPEG is read only up to its picture
	if err != nil {
		e = nil
	}
	var parts []string
	if n, ok := pics.TimeInName(vfs.Base(p)); ok && n.Differs(e) && (e == nil || e.Taken.IsZero()) {
		// a date the description may ask for, said for what it is
		parts = append(parts, "no date in EXIF; the file's name holds "+n.String()+" ("+n.Note+")")
	}
	if e == nil {
		return strings.Join(parts, "; ")
	}
	if !e.Taken.IsZero() {
		parts = append(parts, "taken "+e.Taken.Format("2006-01-02 15:04"))
	}
	if !e.HasGPS && !e.Place.Empty() {
		parts = append(parts, "place written in the file by name (not measured): "+e.Place.String())
	}
	if e.HasGPS {
		if n, ok := geo.Nearest(e.Lat, e.Lon); ok {
			place := n.Town.Name
			if n.Town.Region != "" && n.Town.Region != n.Town.Name {
				place += ", " + n.Town.Region
			}
			parts = append(parts, "place: "+place+", "+n.Town.Country)
		}
	}
	return strings.Join(parts, "; ")
}

// numberPictures ties each name to its picture: small models lose count
// of five or six attached pictures and give one file another's name.
func numberPictures(facts []string) []string {
	out := make([]string, len(facts))
	for i, f := range facts {
		out[i] = fmt.Sprintf("picture %d of the attached", i+1)
		if f != "" {
			out[i] += "; " + f
		}
	}
	return out
}
