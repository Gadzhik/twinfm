package ui

import (
	"context"
	"fmt"
	"strings"

	"twinfm/internal/ai"
	"twinfm/internal/vfs"
)

// aiRenameMax is how many names go to Claude at most.
const aiRenameMax = 500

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
		"note": map[string]any{"type": "string", "description": "Anything the user should check (names that did not fit the description, guesses made), in the user's language; empty if nothing"},
	},
	"required":             []string{"renames", "note"},
	"additionalProperties": false,
}

const aiRenamePrompt = `You rename files as the user describes. You get the names (with size and modification date) and the description.
Give every name a new name, in the same order; a name the description does not touch keeps its name. Keep extensions unless asked to change them. Never put "/" or "\" in a name and never give two files the same name. Do not invent facts that are not in the names, sizes or dates; if the description needs them, keep the name and say so in the note.`

// aiRenameMaterial is what Claude gets: the description and the names.
func aiRenameMaterial(entries []vfs.Entry, desc string) string {
	var b strings.Builder
	b.WriteString("Names (name, size in bytes, modified):\n")
	for _, e := range entries {
		kind := ""
		if e.IsDir {
			kind = " (folder)"
		}
		fmt.Fprintf(&b, "%s%s\t%d\t%s\n", e.Name, kind, e.Size, e.ModTime.Format("2006-01-02 15:04"))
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
func (a *App) askAIRename(entries []vfs.Entry, desc string, done func(names []string, note string)) {
	if len(entries) > aiRenameMax {
		a.info(tr("Batch rename"), fmt.Sprintf(trAI("Claude renames at most %d items at a time."), aiRenameMax))
		done(nil, "")
		return
	}
	req := aiRenameMaterial(entries, desc)
	a.withAI(fmt.Sprintf(tr("the description and %d names with sizes and dates"), len(entries)), len(req), func(c *ai.Client) {
		a.runQuick(trAI("Claude is thinking…"), func() (func(), error) {
			var out aiRename
			if err := c.AskJSON(context.Background(), aiRenamePrompt, []ai.Turn{{User: true, Text: req}}, "medium", aiRenameSchema, &out); err != nil {
				return func() { a.aiError(err); done(nil, "") }, nil
			}
			return func() { done(applyAIRename(entries, out), out.Note) }, nil
		})
	}, func() { done(nil, "") })
}
