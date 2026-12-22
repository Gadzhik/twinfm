package ui

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2/widget"

	"twinfm/internal/malscan"
)

func TestMalscanView(t *testing.T) {
	if malscan.ClamAV() == "" || malscan.YARA() == "" {
		t.Skip("no clamscan or yara")
	}
	dir := t.TempDir()
	data := []byte("harmless test payload TWINFM-TEST-" + "MARKER-1234\n")
	bad := filepath.Join(dir, "scan", "bad.bin")
	put(t, bad, data)
	put(t, filepath.Join(dir, "scan", "ok.txt"), []byte("clean\n"))
	db := filepath.Join(t.TempDir(), "t.hdb")
	sum := md5.Sum(data)
	os.WriteFile(db, []byte(fmt.Sprintf("%s:%d:TwinFM.Test.Hash\n", hex.EncodeToString(sum[:]), len(data))), 0o644)
	old := malscanDB
	malscanDB = db
	defer func() { malscanDB = old }()

	app := duApp(t, dir)
	put(t, filepath.Join(app.yaraDir(), "t.yar"), []byte(`rule TestMarker { meta: description = "test marker" strings: $a = "TWINFM-TEST-MARKER" condition: $a }`))
	cursorOn(t, app.panels[0], "scan")
	uiDoWait(func() { app.runAction("malscan") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "nothing is sent") })
	tapButton(t, app, "Scan")
	var text string
	waitFor(t, func() bool {
		text = docText(app)
		return strings.Contains(text, "found") || strings.Contains(text, "Nothing")
	})
	for _, w := range []string{"Scanned with ClamAV, YARA (1 rules files).", "ClamAV read 2 files.", "2 found."} {
		if !strings.Contains(text, w) {
			t.Errorf("no %q in\n%s", w, text)
		}
	}
	var lines []string
	uiDoWait(func() {
		l := app.panels[1].doc.owner.(*docList)
		for i := 0; i < l.Length(); i++ {
			o := l.CreateItem()
			l.UpdateItem(i, o)
			lines = append(lines, o.(*widget.Label).Text)
		}
	})
	want := []string{"✗  ClamAV: TwinFM.Test.Hash.UNOFFICIAL — bad.bin", "✗  YARA: TestMarker — bad.bin  · test marker (t.yar)"}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("%q", lines)
	}
	uiDoWait(func() { app.panels[1].doc.onRune('q') })
	tapButton(t, app, "Quarantine")
	waitFor(t, func() bool { _, err := os.Stat(bad); return os.IsNotExist(err) })
	es, err := app.quarantineStore().List()
	if err != nil || len(es) != 1 || es[0].Reason != "ClamAV: TwinFM.Test.Hash.UNOFFICIAL" {
		t.Errorf("%v %+v", err, es)
	}
	uiDoWait(func() {
		if n := app.panels[1].doc.owner.(*docList).Length(); n != 0 {
			t.Errorf("%d findings left", n)
		}
	})
}
