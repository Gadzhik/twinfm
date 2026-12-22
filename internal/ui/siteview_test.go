package ui

import (
	"crypto/x509"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"twinfm/internal/sitecheck"
)

func TestSiteCheckView(t *testing.T) {
	asked := 0
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Path == "/.env" {
			w.Write([]byte("A_PASSWORD=made-up\nB=2\n"))
			return
		}
		http.NotFound(w, r)
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	old := siteOptions
	siteOptions = sitecheck.Options{Roots: pool, HTTPAddr: "127.0.0.1:1", Timeout: 3 * time.Second}
	t.Cleanup(func() { siteOptions = old })
	app := duApp(t, t.TempDir())
	app.lastSite = srv.URL
	uiDoWait(func() { app.runAction("sitecheck") })
	tapButton(t, app, "Next")
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "TwinFM will make these requests to") })
	if o := overlayText(app); !strings.Contains(o, "/.git/HEAD") || !strings.Contains(o, "(CORS)") {
		t.Error(o)
	}
	if asked != 0 {
		t.Fatal("asked the site before the yes")
	}
	tapButton(t, app, "Check")
	waitFor(t, func() bool { return app.panels[1].doc != nil && strings.Contains(docText(app), "Site check") })
	rows := listRows(app, 1)
	for _, w := range []string{"Certificate", "i  the certificate is valid for 127.0.0.1", "Files open to everyone", "✗  the .env file is open to everyone", "!  no HSTS"} {
		if !strings.Contains(rows, w) {
			t.Errorf("no %q in\n%s", w, rows)
		}
	}
	if strings.Contains(rows, "made-up") {
		t.Error("a value shown")
	}
}
