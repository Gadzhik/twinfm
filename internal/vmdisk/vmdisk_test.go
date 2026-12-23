package vmdisk

import (
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func need(t *testing.T, progs ...string) {
	t.Helper()
	for _, p := range progs {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip("no " + p)
		}
	}
}

// a made-up disk: GPT, a FAT32 EFI partition and an ext4 one with files
func makeDisk(t *testing.T, dir string) (string, []byte) {
	need(t, "mkfs.ext4", "mkfs.fat", "sfdisk")
	src := filepath.Join(dir, "src")
	os.MkdirAll(filepath.Join(src, "etc"), 0o755)
	os.MkdirAll(filepath.Join(src, "home", "user"), 0o755)
	os.WriteFile(filepath.Join(src, "etc", "hostname"), []byte("made-up-host\n"), 0o644)
	big := make([]byte, 3<<20+123)
	rand.Read(big)
	os.WriteFile(filepath.Join(src, "home", "user", "big.bin"), big, 0o644)
	os.Symlink("../etc/hostname", filepath.Join(src, "home", "link"))

	img := filepath.Join(dir, "disk.img")
	f, _ := os.Create(img)
	f.Truncate(100 << 20)
	f.Close()
	// p1 from 1 MiB, 40 MiB, EFI; p2 from 41 MiB to the end, Linux
	cmd := exec.Command("sfdisk", "-q", img)
	cmd.Stdin = strings.NewReader("label: gpt\nstart=2048, size=81920, type=C12A7328-F81F-11D2-BA4B-00A0C93EC93B, name=\"EFI system\"\nstart=83968, type=0FC63DAF-8483-4772-8E79-3D69D8477DE4\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	fat, e4 := filepath.Join(dir, "p1"), filepath.Join(dir, "p2")
	run(t, "truncate", "-s", "40M", fat)
	run(t, "mkfs.fat", "-F", "32", fat)
	st, _ := os.Stat(img)
	run(t, "truncate", "-s", strconv.FormatInt(st.Size()-83968*512-34*512, 10), e4)
	run(t, "mkfs.ext4", "-q", "-F", "-d", src, e4)
	put := func(part string, at int64) {
		b, _ := os.ReadFile(part)
		w, _ := os.OpenFile(img, os.O_WRONLY, 0)
		w.WriteAt(b, at)
		w.Close()
	}
	put(fat, 2048*512)
	put(e4, 83968*512)
	return img, big
}

func names(t *testing.T, d *Disk, dir string) string {
	t.Helper()
	es, err := d.List(dir)
	if err != nil {
		t.Fatalf("%s: %v", dir, err)
	}
	var n []string
	for _, e := range es {
		n = append(n, e.Name)
	}
	return strings.Join(n, ",")
}

func check(t *testing.T, d *Disk, big []byte) {
	t.Helper()
	if got := names(t, d, "/"); got != "1 fat32 EFI system,2 ext4" {
		t.Fatal(got)
	}
	if got := names(t, d, "/1 fat32 EFI system"); got != "" {
		t.Error("fat:", got)
	}
	if got := names(t, d, "/2 ext4"); got != "etc,home" {
		t.Error(got)
	}
	if got := names(t, d, "/2 ext4/home"); got != "link,user" {
		t.Error(got)
	}
	e, err := d.Stat("/2 ext4/home/user/big.bin")
	if err != nil || e.Size != int64(len(big)) || e.IsDir {
		t.Error(e, err)
	}
	if e, _ := d.Stat("/2 ext4/home/link"); !e.IsLink {
		t.Error("link", e)
	}
	r, err := d.Open("/2 ext4/home/user/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	r.Close()
	if err != nil || !bytes.Equal(got, big) {
		t.Errorf("big.bin: %v, %d bytes, same %v", err, len(got), bytes.Equal(got, big))
	}
	r, _ = d.Open("/2 ext4/etc/hostname")
	if b, _ := io.ReadAll(r); string(b) != "made-up-host\n" {
		t.Errorf("%q", b)
	}
	if _, err := d.Create("/2 ext4/x"); err == nil || !d.ReadOnly() {
		t.Error("writable")
	}
}

func TestRaw(t *testing.T) {
	dir := t.TempDir()
	img, big := makeDisk(t, dir)
	d, err := Open("local", img)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Format() != "raw" {
		t.Error(d.Format())
	}
	check(t, d, big)
}

// the same disk as qcow2, VMDK, VDI, VHD and VHDX, read through qemu-nbd
func TestFormats(t *testing.T) {
	need(t, "qemu-img", "qemu-nbd")
	dir := t.TempDir()
	img, big := makeDisk(t, dir)
	for _, c := range []struct{ fmt, ext, want string }{
		{"qcow2", "qcow2", "qcow2"}, {"vmdk", "vmdk", "vmdk"}, {"vdi", "vdi", "vdi"},
		{"vpc", "vhd", "vpc"}, {"vhdx", "vhdx", "vhdx"},
	} {
		t.Run(c.ext, func(t *testing.T) {
			out := filepath.Join(dir, "disk."+c.ext)
			run(t, "qemu-img", "convert", "-O", c.fmt, img, out)
			d, err := Open("local", out)
			if err != nil {
				t.Fatal(err)
			}
			if d.Format() != c.want {
				t.Error(d.Format())
			}
			check(t, d, big)
			d.Close()
		})
	}
	// a fixed VHD is read directly
	out := filepath.Join(dir, "fixed.vhd")
	run(t, "qemu-img", "convert", "-O", "vpc", "-o", "subformat=fixed", img, out)
	d, err := Open("local", out)
	if err != nil {
		t.Fatal(err)
	}
	if d.Format() != "vhd (fixed)" {
		t.Error(d.Format())
	}
	check(t, d, big)
	d.Close()
}

// an image a running machine holds is refused, not read under it
func TestLocked(t *testing.T) {
	need(t, "qemu-img", "qemu-nbd")
	dir := t.TempDir()
	img := filepath.Join(dir, "x.qcow2")
	run(t, "qemu-img", "create", "-q", "-f", "qcow2", img, "10M")
	// a writer holds it as a machine would
	sock := filepath.Join(dir, "s")
	w := exec.Command("qemu-nbd", "--format=qcow2", "--socket="+sock, img)
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { w.Process.Kill(); w.Wait() }()
	for range 100 {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		exec.Command("sleep", "0.05").Run()
	}
	_, err := Open("local", img)
	if !errors.Is(err, ErrInUse) {
		t.Error(err)
	}
}

func TestNTFS(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "www.velocidex.com/golang/go-ntfs").Output()
	if err != nil {
		t.Skip("go-ntfs's sources are not here")
	}
	img := filepath.Join(strings.TrimSpace(string(out)), "parser", "test_data", "test.ntfs.dd")
	vol, err := os.ReadFile(img)
	if err != nil {
		t.Skip(err)
	}
	// the bare volume, and the same volume as the one partition of a disk,
	// 1 MiB in as on any real one (go-ntfs read such a volume's files from
	// the disk's start)
	vol = append(vol, make([]byte, -len(vol)&511)...)
	disk := make([]byte, 1<<20, 1<<20+len(vol)+1<<20)
	disk[446+4] = 0x07
	binary.LittleEndian.PutUint32(disk[446+8:], 2048)
	binary.LittleEndian.PutUint32(disk[446+12:], uint32(len(vol)/512))
	disk[510], disk[511] = 0x55, 0xaa
	disk = append(append(disk, vol...), make([]byte, 1<<20)...)
	parted := filepath.Join(t.TempDir(), "disk.img")
	if err := os.WriteFile(parted, disk, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, img := range []string{img, parted} {
		t.Run(filepath.Base(img), func(t *testing.T) { checkNTFS(t, img) })
	}

	// the MFT wiped: a damaged volume, said as such
	mft := int64(binary.LittleEndian.Uint64(vol[0x30:])) * int64(binary.LittleEndian.Uint16(vol[0x0b:])) * int64(vol[0x0d])
	bad := slices.Clone(vol)
	clear(bad[mft : mft+64<<10])
	damaged := filepath.Join(t.TempDir(), "damaged.dd")
	if err := os.WriteFile(damaged, bad, 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Open("local", damaged)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	_, err = d.List("/1 ntfs")
	var de *DamagedError
	if !errors.As(err, &de) || de.FS != "ntfs" {
		t.Errorf("%T %v", err, err)
	}
}

func checkNTFS(t *testing.T, img string) {
	d, err := Open("local", img)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if got := names(t, d, "/"); got != "1 ntfs" {
		t.Fatal(got)
	}
	if got := names(t, d, "/1 ntfs"); got != "Folder A,System Volume Information,ones.bin" {
		t.Error(got)
	}
	r, err := d.Open("/1 ntfs/Folder A/Folder B/Hello world text document.txt")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	if string(b) != "Hello world!" {
		t.Errorf("%q", b)
	}
	r, _ = d.Open("/1 ntfs/ones.bin")
	b, _ = io.ReadAll(r)
	// a compressed file in several runs: the hash go-ntfs's own test knows
	if h := sha1.Sum(b); len(b) != 2949120 || hex.EncodeToString(h[:]) != "f581eebdb9a49a622c305d4e44977bc91a4a1204" {
		t.Errorf("%d bytes, %x", len(b), h)
	}
}

func TestUnsupported(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "x.img")
	b := make([]byte, 1<<20)
	copy(b, "XFSB")
	os.WriteFile(img, b, 0o644)
	d, err := Open("local", img)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if got := names(t, d, "/"); got != "1 xfs" {
		t.Fatal(got)
	}
	if _, err := d.List("/1 xfs"); err == nil || !strings.Contains(err.Error(), "xfs is not read here") {
		t.Error(err)
	}
}

func TestSweep(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	empty, _ := os.MkdirTemp("", "twinfm-nbd-")
	busy, _ := os.MkdirTemp("", "twinfm-nbd-")
	os.WriteFile(filepath.Join(busy, "s"), nil, 0o600)
	sweepSockets()
	if _, err := os.Stat(empty); !os.IsNotExist(err) {
		t.Error("the empty one stayed")
	}
	if _, err := os.Stat(busy); err != nil {
		t.Error("the busy one went")
	}
}
