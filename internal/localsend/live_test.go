//go:build livels

// A check against the real LocalSend app, by hand: start LocalSend on
// this computer, then go test -tags livels -run TestLiveApp -v
// ./internal/localsend. Nothing is accepted there: the offer times out.
package localsend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLiveApp(t *testing.T) {
	n, err := Start(Config{Alias: "TwinFM check", CertFile: filepath.Join(t.TempDir(), "c.pem"),
		Ask: func(o Offer) (string, bool) {
			t.Logf("offer from %s: %d files", o.From.Alias, len(o.Files))
			return "", false
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	t.Logf("my port %d, multicast %v", n.Port(), n.Multicast())
	var dev *Device
	for i := 0; i < 40 && dev == nil; i++ {
		time.Sleep(250 * time.Millisecond)
		for _, d := range n.Devices() {
			if d.IP == "127.0.0.1" || d.Fingerprint != "" {
				dd := d
				dev = &dd
			}
		}
	}
	if dev == nil {
		t.Log("not found by multicast in 10 s; asking directly")
		if k := n.Scan(context.Background(), []string{"127.0.0.1"}, DefaultPort); k == 0 {
			t.Fatal("not found directly either")
		}
		d := n.Devices()[0]
		dev = &d
	} else {
		t.Log("found by multicast or its register")
	}
	t.Logf("device: version %q protocol %q type %q model %q fp len %d port %d ip %s", dev.Version, dev.Protocol, dev.Type(), dev.Model(), len(dev.Fingerprint), dev.Port, dev.IP)
	// over HTTPS the fingerprint it announced is its certificate's
	if _, err := n.registerAt(context.Background(), dev.IP, dev.Port, dev.Protocol); err != nil {
		t.Fatal("register:", err)
	}
	f := filepath.Join(t.TempDir(), "twinfm-check.txt")
	os.WriteFile(f, []byte("a made-up check file\n"), 0o644)
	it, _ := Items([]string{f})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	err = n.Send(ctx, *dev, it, "", nil)
	t.Logf("send without an answer there: %v (deadline: %v)", err, errors.Is(err, context.DeadlineExceeded))
}
