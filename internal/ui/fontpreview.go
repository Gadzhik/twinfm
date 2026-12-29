package ui

import (
	"fmt"

	"twinfm/internal/fontview"
)

// Font files (.ttf, .otf, .ttc) open in the viewer (F3) as a sample.

func init() { fontview.Tr = func(s string) string { return tr(s) } }

func fontStatus(in fontview.Info) string {
	s := fmt.Sprintf(tr("Font: %s %s · %d glyphs"), in.Family, in.Style, in.Glyphs)
	if in.Cyrillic {
		s += " · " + tr("Cyrillic")
	}
	if in.Greek {
		s += " · " + tr("Greek")
	}
	return s
}
