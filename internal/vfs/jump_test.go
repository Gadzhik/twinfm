package vfs

import (
	"fmt"
	"strings"
	"testing"

	"twinfm/internal/vfs/sshtest"
)

// ProxyJump: the target is reached through the jump host, and both host
// keys are checked.
func TestDialSSHJump(t *testing.T) {
	isolateSSH(t)
	jump, err := sshtest.Start("j", "jpw")
	if err != nil {
		t.Fatal(err)
	}
	defer jump.Close()
	target, err := sshtest.Start("u", "pw")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	var asked []string
	prompt := func(host, fp string, changed bool) bool { asked = append(asked, host); return true }
	p := ConnParams{Proto: "sftp", Host: "127.0.0.1", Port: target.Port(), User: "u", Password: "pw",
		Jumps: []ConnParams{{Host: "127.0.0.1", Port: jump.Port(), User: "j", Password: "jpw"}}}
	c, err := DialSSH(p, prompt)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	want := fmt.Sprintf("127.0.0.1:%d", target.Port())
	if d := jump.Dials(); len(d) != 1 || d[0] != want {
		t.Errorf("jump host dialled %v", d)
	}
	if len(asked) != 2 {
		t.Errorf("host keys asked for %v", asked)
	}
	s, err := DialSFTP(p, prompt)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	// a wrong password on the jump host says which host failed
	p.Jumps[0].Password = "no"
	if _, err := DialSSH(p, prompt); err == nil || !strings.Contains(err.Error(), "jump host") {
		t.Errorf("%v", err)
	}
}
