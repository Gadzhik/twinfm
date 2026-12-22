package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"twinfm/internal/maldoc"
)

// A made-up trace: the wrapper shell, then a program that reads, writes,
// renames, looks for an SSH key and a wallet, and tries the network.
const madeUp = `10 execve("/usr/bin/sh", ["sh", "-c", "exec 3>&-; exec \"$@\"", "sh", "./x"], 0x1 /* 3 vars */) = 0
10 openat(AT_FDCWD, "/etc/passwd", O_RDONLY|O_CLOEXEC) = 3</etc/passwd>
10 execve("/sandbox/in/x", ["/sandbox/in/x", "--go"], 0x2 /* 4 vars */) = 0
10 openat(AT_FDCWD, "/usr/lib/libc.so.6", O_RDONLY|O_CLOEXEC) = 3</usr/lib/libc.so.6>
10 openat(AT_FDCWD, "/sandbox/in/data.txt", O_RDONLY) = 3</sandbox/in/data.txt>
10 openat(AT_FDCWD, "/home/someone/.ssh/id_ed25519", O_RDONLY) = -1 ENOENT (No such file or directory)
10 openat(AT_FDCWD, "/home/someone/.ssh/known_hosts", O_RDONLY) = -1 ENOENT (No such file or directory)
10 clone(child_stack=NULL, flags=CLONE_CHILD_CLEARTID|SIGCHLD, child_tidptr=0x1) = 11
11 execve("/usr/local/bin/curl", ["curl"], 0x3 /* 4 vars */) = -1 ENOENT (No such file or directory)
11 execve("/usr/bin/curl", ["curl", "http://192.0.2.7/"], 0x3 /* 4 vars */) = 0
11 connect(5<socket:[9]>, {sa_family=AF_INET, sin_port=htons(80), sin_addr=inet_addr("192.0.2.7")}, 16 <unfinished ...>
10 openat(AT_FDCWD, "out.bin", O_WRONLY|O_CREAT|O_TRUNC, 0666) = 4</sandbox/work/out.bin>
10 openat(AT_FDCWD, "/dev/null", O_WRONLY|O_CREAT|O_TRUNC, 0666) = 5</dev/null<char 1:3>>
11 <... connect resumed>) = -1 ENETUNREACH (Network is unreachable)
10 openat(AT_FDCWD, "/home/someone/.bashrc", O_WRONLY|O_APPEND) = -1 ENOENT (No such file or directory)
10 openat(AT_FDCWD, "/usr/bin/ls", O_WRONLY) = -1 EROFS (Read-only file system)
10 chdir("sub") = 0
10 unlinkat(4</sandbox/work/sub>, "gone.txt", 0) = 0
10 renameat2(AT_FDCWD, "a.doc", AT_FDCWD, "a.doc.locked", 0) = 0
10 openat(AT_FDCWD, "/home/someone/.electrum/wallets/default_wallet", O_RDONLY) = -1 ENOENT (No such file or directory)
10 connect(6<socket:[10]>, {sa_family=AF_UNIX, sun_path="/run/x.sock"}, 110) = -1 ENOENT (No such file or directory)
`

func TestParseTrace(t *testing.T) {
	tr := ParseTrace([]byte(madeUp), "/sandbox/work")
	if len(tr.Execs) != 2 || tr.Execs[0].Path != "/sandbox/in/x" || tr.Execs[1].Path != "/usr/bin/curl" || tr.Execs[1].Args[1] != "http://192.0.2.7/" {
		t.Errorf("programs: %+v", tr.Execs)
	}
	if !slices.Equal(tr.Read, []string{"/sandbox/in/data.txt"}) || tr.System != 1 {
		t.Errorf("read %v, system %d (the shell's /etc/passwd is not the program's)", tr.Read, tr.System)
	}
	if !slices.Equal(tr.Written, []string{"/sandbox/work/out.bin"}) {
		t.Errorf("written %v", tr.Written)
	}
	if !slices.Equal(tr.Refused, []string{"/usr/bin/ls"}) {
		t.Errorf("refused %v", tr.Refused)
	}
	if !slices.Equal(tr.Deleted, []string{"/sandbox/work/sub/gone.txt"}) {
		t.Errorf("deleted %v", tr.Deleted)
	}
	if len(tr.Renamed) != 1 || tr.Renamed[0] != [2]string{"/sandbox/work/sub/a.doc", "/sandbox/work/sub/a.doc.locked"} {
		t.Errorf("renamed %v", tr.Renamed)
	}
	if len(tr.Connects) != 2 || tr.Connects[0] != (Connect{To: "192.0.2.7:80", Err: "ENETUNREACH"}) || tr.Connects[1].To != "/run/x.sock" {
		t.Errorf("connects %+v", tr.Connects)
	}
	if tr.Processes != 1 {
		t.Errorf("processes %d", tr.Processes)
	}
	var got []string
	for _, f := range tr.Findings {
		got = append(got, f.Text)
		if f.Level == maldoc.Bad && strings.Contains(strings.Join(strings.Fields(f.Text), " "), "known_hosts") {
			t.Error("known_hosts, which curl opens too, was taken for a theft")
		}
	}
	for _, f := range tr.Findings {
		if len(f.Args) > 1 && strings.Contains(f.Args[1].(string), "known_hosts") {
			t.Error("known_hosts made a finding")
		}
	}
	want := map[string]int{"it tried to open %s: %s (%s)": 2, "it tried to write where programs start from at login or by schedule: %s": 1, "it tried to connect over the network: %s": 1}
	for w, n := range want {
		c := 0
		for _, g := range got {
			if g == w {
				c++
			}
		}
		if c != n {
			t.Errorf("%d × %q in %v", c, w, got)
		}
	}
}

// Many files given one new ending is told as ransomware's work.
func TestParseTraceRansom(t *testing.T) {
	var b strings.Builder
	b.WriteString("5 execve(\"/sandbox/in/r\", [\"r\"], 0x1 /* 1 var */) = 0\n")
	for i := range 12 {
		b.WriteString("5 rename(\"f" + string(rune('a'+i)) + ".jpg\", \"f" + string(rune('a'+i)) + ".jpg.crypt\") = 0\n")
	}
	tr := ParseTrace([]byte(b.String()), "/sandbox/work")
	if len(tr.Renamed) != 12 || len(tr.Findings) != 1 || tr.Findings[0].Args[1] != ".crypt" {
		t.Fatalf("%+v", tr.Findings)
	}
}

// A real run under strace in the sandbox.
func TestRunTraced(t *testing.T) {
	if !Available() || !CanTrace() || exec.Command("bwrap", "--ro-bind", "/", "/", "--unshare-all", "true").Run() != nil {
		t.Skip("no working bwrap or strace")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "t.sh"), []byte("cat /sandbox/in/data.txt; echo x > made.txt; rm made.txt; cat /nonexistent/.ssh/id_rsa 2>/dev/null; exit 4\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "data.txt"), []byte("hello-data\n"), 0o644)
	r, err := Run(context.Background(), Options{Dir: dir, Command: []string{"sh", "t.sh"}, Work: t.TempDir(), Trace: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Exit != 4 || !strings.Contains(string(r.Output), "hello-data") {
		t.Fatalf("exit %d, output %q", r.Exit, r.Output)
	}
	tr := r.Trace
	if tr == nil || tr.Events == 0 {
		t.Fatal("no trace")
	}
	if !slices.Contains(tr.Read, "/sandbox/in/data.txt") || !slices.Contains(tr.Written, "/sandbox/work/made.txt") || !slices.Contains(tr.Deleted, "/sandbox/work/made.txt") {
		t.Errorf("%s: read %v written %v deleted %v", tr, tr.Read, tr.Written, tr.Deleted)
	}
	cat := false
	for _, e := range tr.Execs {
		cat = cat || e.Path == "/usr/bin/cat"
	}
	if !cat {
		t.Errorf("cat not seen: %+v", tr.Execs)
	}
	if len(tr.Findings) != 1 || tr.Findings[0].Args[0] != "an SSH private key" {
		t.Errorf("findings %+v", tr.Findings)
	}
	for _, e := range tr.Execs {
		if strings.Contains(strings.Join(e.Args, " "), "exec 3>&-") {
			t.Error("the wrapper shell is in the trace")
		}
	}
}

// Every text of a finding and every secret's name is in Texts.
func TestTexts(t *testing.T) {
	src, err := os.ReadFile("trace.go")
	if err != nil {
		t.Fatal(err)
	}
	in := map[string]bool{}
	for _, s := range Texts {
		in[s] = true
	}
	n := 0
	for _, m := range regexp.MustCompile(`Text: "([^"]+)"`).FindAllStringSubmatch(string(src), -1) {
		n++
		if !in[m[1]] {
			t.Errorf("not in Texts: %q", m[1])
		}
	}
	for _, s := range secrets {
		n++
		if !in[s.what] {
			t.Errorf("not in Texts: %q", s.what)
		}
	}
	if n < 25 || !in[ErrNoStrace.Error()] || !in["it was there"] {
		t.Errorf("%d texts checked", n)
	}
}
