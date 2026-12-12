package ui

import (
	"context"
	"fmt"
	"io"
	"strings"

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
	Renames []struct {
		Old string `json:"old"`
		New string `json:"new"`
	} `json:"renames"`
	Note string `json:"note"`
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
					"new": map[string]any{"type": "string", "description": "Its new name: a file name only, no folders"},
				},
				"required":             []string{"old", "new"},
				"additionalProperties": false,
			},
		},
		"note": map[string]any{"type": "string", "description": "Only what the user must check before renaming (names that did not fit the description, guesses made), in the user's language; empty if nothing. Do not list what was renamed or kept."},
	},
	"required":             []string{"renames", "note"},
	"additionalProperties": false,
}

const aiRenamePrompt = `You rename files as the user describes. You get the names (with size and modification date) and the description.
When pictures are attached, they are the files in the order of the names (each name says which picture is its own), and you may name them by what they show; name each file only by its own picture.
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
			var out aiRename
			if err := c.AskJSON(context.Background(), aiRenamePrompt, []ai.Turn{turn}, "medium", aiRenameSchema, &out); err != nil {
				return func() { a.aiError(err); done(nil, "") }, nil
			}
			return func() { done(applyAIRename(entries, out), out.Note) }, nil
		})
	}, func() { done(nil, "") })
}

// photoBrief is a photo's date and place on one line, for renaming:
// "taken 2025-07-14 18:05; place: Sochi, Krasnodar Krai, Russia".
func photoBrief(f vfs.FS, p string) string {
	r, err := f.Open(p)
	if err != nil {
		return ""
	}
	defer r.Close()
	e, err := pics.ReadExif(io.LimitReader(r, 4<<20))
	if err != nil {
		return ""
	}
	var parts []string
	if !e.Taken.IsZero() {
		parts = append(parts, "taken "+e.Taken.Format("2006-01-02 15:04"))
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
