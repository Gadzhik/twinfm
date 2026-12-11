// Package docs holds the user guide, built into the program for
// Help → User guide.
package docs

import _ "embed"

//go:embed guide.md
var guideEN string

//go:embed guide.ru.md
var guideRU string

// Guide returns the user guide in the language ("ru" or anything else
// for English).
func Guide(lang string) string {
	if lang == "ru" {
		return guideRU
	}
	return guideEN
}
