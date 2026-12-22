package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"twinfm/internal/sbom"
)

// writeNew writes data as name in dir, never over a file: name-1, name-2…
// It returns the name it used, not the path.
func writeNew(dir, name string, data []byte) (string, error) {
	ext := ""
	for _, e := range []string{".cdx.json", ".spdx.json"} {
		if strings.HasSuffix(name, e) {
			ext = e
		}
	}
	if ext == "" {
		ext = filepath.Ext(name)
	}
	base := strings.TrimSuffix(name, ext)
	for i := 0; i < 1000; i++ {
		n := name
		if i > 0 {
			n = fmt.Sprintf("%s-%d%s", base, i, ext)
		}
		p := filepath.Join(dir, n)
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(p)
			return "", err
		}
		return n, nil
	}
	return "", errors.New("too many files of that name")
}

// showSBOM writes the project's bill of materials as CycloneDX and SPDX
// into the other panel's folder (or the project's).
func (a *App) showSBOM() {
	p := a.activePanel()
	dir, files, pkgs, errs, ok := a.projectPackages(p)
	if !ok {
		return
	}
	out, ok := p.other().currentDirLocal()
	if !ok {
		out = dir
	}
	project := filepath.Base(dir)
	cdx, err := sbom.CycloneDX(project, Version, pkgs)
	if err != nil {
		a.showError(err)
		return
	}
	spdx, err := sbom.SPDX(project, Version, pkgs)
	if err != nil {
		a.showError(err)
		return
	}
	n1, err := writeNew(out, project+".cdx.json", cdx)
	if err != nil {
		a.showError(err)
		return
	}
	n2, err := writeNew(out, project+".spdx.json", spdx)
	if err != nil {
		a.showError(err)
		return
	}
	msg := fmt.Sprintf(tr("Bill of materials of %d packages from %d files written: %s (CycloneDX 1.6) and %s (SPDX 2.3)"), len(pkgs), len(files), n1, n2)
	if len(errs) > 0 {
		msg += "; " + strings.Join(errs, "; ")
	}
	a.setStatusNote(msg)
	a.refreshBoth()
}
