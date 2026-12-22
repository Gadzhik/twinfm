package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ocr"
	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// ocrInstallHint says how to get tesseract, or a language for it.
func ocrInstallHint() string {
	if runtime.GOOS == "windows" {
		return tr("Install Tesseract for Windows (the UB Mannheim installer, github.com/UB-Mannheim/tesseract); its installer lets you add languages, Russian among them.")
	}
	return tr("Install tesseract with the system's packages: pacman -S tesseract tesseract-data-eng tesseract-data-rus (Arch), apt install tesseract-ocr tesseract-ocr-rus (Debian, Ubuntu), dnf install tesseract tesseract-langpack-rus (Fedora).")
}

// ocrLangHint says how to add languages to a tesseract that is there.
func ocrLangHint(missing []string) string {
	if runtime.GOOS == "windows" {
		return tr("Run the Tesseract installer again and tick the languages under \"Additional language data\".") + " " +
			fmt.Sprintf(tr("Without an administrator: put the language's file (rus.traineddata, from github.com/tesseract-ocr/tessdata) with eng.traineddata and osd.traineddata into %s; TwinFM uses that folder when it holds languages."), ocr.UserData())
	}
	l := missing[0]
	// Debian writes chi_sim as chi-sim
	return fmt.Sprintf(tr("A language is a package of its own: tesseract-data-%s (Arch), tesseract-ocr-%s (Debian, Ubuntu), tesseract-langpack-%s (Fedora)."), l, strings.ReplaceAll(l, "_", "-"), l)
}

// ocrFiles reads the text in the pictures, TIFF scans and PDFs selected,
// after asking which languages they are in.
func (a *App) ocrFiles() {
	p := a.activePanel()
	t := p.tab()
	var items []ops.Item
	for _, it := range p.selectedItems() {
		if !it.Entry.IsDir && ocr.Supported(it.Entry.Name) {
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		a.showError(errors.New(tr("Put the cursor on a picture, a TIFF scan or a PDF, or select some, to read the text in them.")))
		return
	}
	bin := ocr.Find()
	if bin == "" {
		a.showError(fmt.Errorf("%s. %s", tr("tesseract is not installed: it reads the text in pictures"), ocrInstallHint()))
		return
	}
	a.runQuick(tr("Asking tesseract for its languages…"), func() (func(), error) {
		langs, err := ocr.Langs(context.Background(), bin)
		if err != nil {
			return nil, err
		}
		return func() { a.ocrAsk(t.fs, items, bin, langs) }, nil
	})
}

func (a *App) ocrAsk(f vfs.FS, items []ops.Item, bin string, installed []string) {
	want := a.cfg.OCRLangs
	if want == "" {
		want = "eng+rus"
	}
	entry := newDlgEntry()
	entry.SetText(want)
	have := widget.NewLabel(fmt.Sprintf(tr("Installed for tesseract: %s. Several with +, the main one first (eng+rus)."), strings.Join(installed, ", ")))
	have.Wrapping = fyne.TextWrapWord
	hint := widget.NewLabel("")
	hint.Wrapping = fyne.TextWrapWord
	hint.Importance = widget.WarningImportance
	check := func(s string) {
		if _, miss := ocr.Pick(s, installed); len(miss) > 0 {
			hint.SetText(fmt.Sprintf(tr("Not installed: %s; the others are used. %s"), strings.Join(miss, ", "), ocrLangHint(miss)))
			hint.Show()
		} else {
			hint.Hide()
		}
	}
	entry.OnChanged = check
	check(want)
	other := a.activePanel().other().tab()
	_, otherLocal := undoLocal(other.fs)
	toTxt := widget.NewCheck(tr("Also write each text into a .txt file in the other panel's folder"), nil)
	if !otherLocal || other.fs.ReadOnly() {
		toTxt.Disable()
	}
	note := widget.NewLabel(tr("Read by a program: the text may have mistakes, most of all in names and numbers. Pictures are turned the right way up first; a PDF page that has its own text is taken as it is."))
	note.Wrapping = fyne.TextWrapWord
	note.Importance = widget.LowImportance
	what := fmt.Sprintf(tr("%d items"), len(items))
	if len(items) == 1 {
		what = items[0].Entry.Name
	}
	content := container.NewVBox(widget.NewForm(widget.NewFormItem(tr("Languages"), entry)), have, hint, toTxt, note)
	d := dialog.NewCustomConfirm(fmt.Sprintf(tr("Read the text in %s"), what), tr("Read"), tr("Cancel"), content, func(ok bool) {
		if !ok {
			a.focusActive()
			return
		}
		a.cfg.OCRLangs = strings.TrimSpace(entry.Text)
		_ = a.cfg.Save()
		langs, _ := ocr.Pick(a.cfg.OCRLangs, installed)
		outDir := ""
		if toTxt.Checked && !toTxt.Disabled() {
			outDir = other.fs.(vfs.LocalPather).LocalPath(other.path)
		}
		a.ocrRun(f, items, bin, langs, outDir)
	}, a.win)
	d.Resize(fyne.NewSize(620, 0))
	entry.onEnter = d.Confirm
	entry.onEsc = d.Hide
	showDialog(a.win, d)
	a.win.Canvas().Focus(entry)
}

// ocrRun reads the files in a job and shows their text; outDir, when set,
// gets a .txt for each, never over a file there.
func (a *App) ocrRun(f vfs.FS, items []ops.Item, bin, langs, outDir string) {
	var b strings.Builder
	var written []string
	a.runJob(tr("Reading text (OCR)"), func(ctx context.Context, pr *ops.Progress) error {
		pr.TotalFiles.Store(int64(len(items)))
		fmt.Fprintf(&b, tr("Read by tesseract (%s): check names and numbers against the picture."), langs)
		b.WriteString("\n")
		for _, it := range items {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			pr.SetCurrent(it.Path)
			fmt.Fprintf(&b, "\n══ %s ══\n", it.Entry.Name)
			text, err := a.ocrOne(ctx, f, it, bin, langs, func(page, pages int) {
				pr.SetCurrent(fmt.Sprintf(tr("%s: page %d of %d"), it.Entry.Name, page, pages))
			})
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				fmt.Fprintf(&b, tr("Could not be read: %v"), err)
				b.WriteString("\n")
				pr.DoneFiles.Add(1)
				continue
			}
			b.WriteString(text + "\n")
			if outDir != "" {
				name := ops.UniqueName(vfs.NewLocal(), vfs.FromOS(outDir), it.Entry.Name+".txt")
				if _, err := os.Stat(filepath.Join(outDir, it.Entry.Name+".txt")); err != nil {
					name = it.Entry.Name + ".txt"
				}
				dst := filepath.Join(outDir, name)
				fd, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
				if err == nil {
					_, err = fd.WriteString(text + "\n")
					if cerr := fd.Close(); err == nil {
						err = cerr
					}
				}
				if err != nil {
					fmt.Fprintf(&b, tr("Not written to %s: %v"), dst, err)
					b.WriteString("\n")
				} else {
					written = append(written, name)
				}
			}
			pr.DoneFiles.Add(1)
		}
		return nil
	}, func(err error) {
		if len(written) > 0 {
			a.refreshBoth()
			fmt.Fprintf(&b, "\n"+tr("Written in %s: %s"), outDir, strings.Join(written, ", "))
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			a.showError(err)
		}
		if b.Len() > 0 {
			a.showTextDoc(tr("Text in the pictures"), b.String(), false)
		}
	})
}

// ocrOne gives the text of one file, a PDF's pages headed.
func (a *App) ocrOne(ctx context.Context, f vfs.FS, it ops.Item, bin, langs string, progress func(page, pages int)) (string, error) {
	path, err := a.localCopy(f, it.Path)
	if _, local := f.(vfs.LocalPather); !local && path != "" {
		defer os.RemoveAll(filepath.Dir(path)) // the copy from a server or an archive
	}
	if err != nil {
		return "", err
	}
	parts, err := ocr.File(ctx, bin, langs, path, progress)
	if err != nil && len(parts) == 0 {
		return "", err
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Kind == ocr.Cut {
			fmt.Fprintf(&b, "\n"+tr("Only the first %d of its %d pages were read."), ocr.MaxPages, p.Page)
			b.WriteString("\n")
			continue
		}
		if p.Page > 0 {
			kind := tr("read from its picture")
			if p.Kind == ocr.FromPDF {
				kind = tr("its own text, taken from the PDF")
			}
			fmt.Fprintf(&b, "\n— "+tr("page %d (%s)")+" —\n", p.Page, kind)
		}
		if p.Kind == ocr.Nothing {
			b.WriteString(tr("(no text found)") + "\n")
			continue
		}
		b.WriteString(p.Text + "\n")
	}
	if err != nil {
		fmt.Fprintf(&b, tr("Stopped: %v"), err)
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String()), nil
}
