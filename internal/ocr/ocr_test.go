package ocr

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2/theme"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"twinfm/internal/media"
	"twinfm/internal/pics"
)

// a made-up page: black lines of text on white
func page(t *testing.T, lines ...string) image.Image {
	t.Helper()
	f, err := opentype.Parse(theme.DefaultTextFont().Content())
	if err != nil {
		t.Fatal(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 40, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 1200, 120+80*len(lines)))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	d := &font.Drawer{Dst: img, Src: image.NewUniform(color.Black), Face: face}
	for i, l := range lines {
		d.Dot = fixed.P(60, 100+80*i)
		d.DrawString(l)
	}
	return img
}

func need(t *testing.T) (string, string) {
	t.Helper()
	bin := Find()
	if bin == "" {
		t.Skip("no tesseract")
	}
	langs, err := Langs(context.Background(), bin)
	if err != nil {
		t.Fatal(err)
	}
	l, _ := Pick("eng", langs)
	if !strings.Contains(l, "eng") {
		t.Skip("no English for tesseract")
	}
	return bin, "eng"
}

const line1, line2 = "Invoice 4711 from Example Shop", "Total due: 129.50 EUR"

func TestPicture(t *testing.T) {
	bin, langs := need(t)
	dir := t.TempDir()
	var b bytes.Buffer
	png.Encode(&b, page(t, line1, line2))
	p := filepath.Join(dir, "scan.png")
	os.WriteFile(p, b.Bytes(), 0o644)
	parts, err := File(context.Background(), bin, langs, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 1 || parts[0].Kind != Read || !strings.Contains(parts[0].Text, line1) || !strings.Contains(parts[0].Text, line2) {
		t.Errorf("%+v", parts)
	}
}

// a phone photo stored on its side, turned by its EXIF orientation
func TestPictureTurned(t *testing.T) {
	bin, langs := need(t)
	img := pics.Orient(page(t, line1, line2), 8) // stored a quarter turn off
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: 95})
	data := withOrientation(b.Bytes(), 6) // and the tag that undoes it
	if pics.Orientation(data) != 6 {
		t.Fatal("no orientation tag written")
	}
	p := filepath.Join(t.TempDir(), "photo.jpg")
	os.WriteFile(p, data, 0o644)
	parts, err := File(context.Background(), bin, langs, p, nil)
	if err != nil || len(parts) != 1 || !strings.Contains(parts[0].Text, line1) {
		t.Errorf("%v %+v", err, parts)
	}
}

// withOrientation puts an EXIF segment with only the orientation after
// the JPEG's start
func withOrientation(jpg []byte, o byte) []byte {
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, // header, IFD at 8
		1, 0, // one entry
		0x12, 0x01, 3, 0, 1, 0, 0, 0, o, 0, 0, 0, // Orientation, SHORT, 1
		0, 0, 0, 0}
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app1 := append([]byte{0xFF, 0xE1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)}, seg...)
	return append(append(append([]byte{}, jpg[:2]...), app1...), jpg[2:]...)
}

func TestPDF(t *testing.T) {
	bin, langs := need(t)
	dir := t.TempDir()
	// a page with its text, then a scanned one (a picture only, by ImageMagick)
	withText := filepath.Join(dir, "text.pdf")
	if err := media.WriteTestPDF(withText, []string{"This page has its own text layer"}); err != nil {
		t.Fatal(err)
	}
	parts, err := File(context.Background(), bin, langs, withText, nil)
	if err != nil || len(parts) != 1 || parts[0].Kind != FromPDF || !strings.Contains(parts[0].Text, "own text layer") {
		t.Errorf("%v %+v", err, parts)
	}
	magick, err := exec.LookPath("magick")
	if err != nil {
		t.Skip("no ImageMagick to make a scanned PDF")
	}
	var b bytes.Buffer
	png.Encode(&b, page(t, line1, line2))
	pngPath, scan := filepath.Join(dir, "p.png"), filepath.Join(dir, "scan.pdf")
	os.WriteFile(pngPath, b.Bytes(), 0o644)
	if out, err := exec.Command(magick, pngPath, scan).CombinedOutput(); err != nil {
		t.Skip("ImageMagick cannot write PDF here:", string(out))
	}
	var seen []int
	parts, err = File(context.Background(), bin, langs, scan, func(p, n int) { seen = append(seen, p, n) })
	if err != nil || len(parts) != 1 || parts[0].Kind != Read || parts[0].Page != 1 || !strings.Contains(parts[0].Text, line2) {
		t.Errorf("%v %+v", err, parts)
	}
	if len(seen) != 2 || seen[0] != 1 || seen[1] != 1 {
		t.Error(seen)
	}
}

func TestPickAndParse(t *testing.T) {
	got := parseLangs("List of available languages in \"/usr/share/tessdata/\" (3):\neng\nosd\nrus\n")
	if strings.Join(got, ",") != "eng,rus" {
		t.Error(got)
	}
	if l, miss := Pick("eng+rus", []string{"eng"}); l != "eng" || len(miss) != 1 || miss[0] != "rus" {
		t.Error(l, miss)
	}
	if l, _ := Pick("deu", []string{"eng", "rus"}); l != "eng+rus" {
		t.Error(l)
	}
	if c := Clean("a  \r\n\n\n\nb\f"); c != "a\n\nb" {
		t.Errorf("%q", c)
	}
	if !Supported("x.TIFF") || !Supported("a.heic") || Supported("a.txt") {
		t.Error("supported")
	}
}

// A folder of the user's own with languages is given to tesseract; an
// empty one is not.
func TestUserData(t *testing.T) {
	old := UserData
	defer func() { UserData = old }()
	d := t.TempDir()
	UserData = func() string { return d }
	if c := command(context.Background(), "tesseract", "--list-langs"); len(c.Args) != 2 {
		t.Fatal(c.Args)
	}
	os.WriteFile(filepath.Join(d, "rus.traineddata"), []byte("made-up"), 0o644)
	c := command(context.Background(), "tesseract", "--list-langs")
	if strings.Join(c.Args[1:], " ") != "--tessdata-dir "+d+" --list-langs" {
		t.Fatal(c.Args)
	}
}
