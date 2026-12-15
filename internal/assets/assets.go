// Package assets holds files built into the binary.
package assets

import (
	_ "embed"

	"fyne.io/fyne/v2"
)

//go:embed icon.png
var iconPNG []byte

// Icon is the application icon.
var Icon = fyne.NewStaticResource("twinfm.png", iconPNG)

//go:embed fonts/NotoSans-Medium.ttf
var notoMedium []byte

// NotoSansMedium is the interface font: Fyne's own Noto Sans Regular has
// thin strokes that, drawn without hinting, fall between screen pixels and
// look blurred; the Medium weight keeps them solid. SIL OFL 1.1, see
// fonts/OFL.txt.
var NotoSansMedium = fyne.NewStaticResource("NotoSans-Medium.ttf", notoMedium)
