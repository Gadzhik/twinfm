package harden

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, root, p, data string) {
	t.Helper()
	f := filepath.Join(root, filepath.FromSlash(p))
	os.MkdirAll(filepath.Dir(f), 0o755)
	if err := os.WriteFile(f, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

type fakeRun map[string]string

func (f fakeRun) run(_ context.Context, name string, args ...string) (string, error) {
	k := name + " " + strings.Join(args, " ")
	if v, ok := f[k]; ok {
		return v, nil
	}
	return "", errors.New("no " + k)
}

func setup(t *testing.T, root string, cmds fakeRun) {
	oldRoot, oldRun, oldNow := Root, run, now
	Root, run = root, cmds.run
	now = func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { Root, run, now = oldRoot, oldRun, oldNow })
}

func sysctlTree(t *testing.T, root string, vals map[string]string) {
	for k, v := range vals {
		put(t, root, "proc/sys/"+strings.ReplaceAll(k, ".", "/"), v+"\n")
	}
}

func byTitle(r *Report) map[string]Check {
	m := map[string]Check{}
	for _, c := range r.Checks {
		if _, ok := m[c.Title]; !ok {
			m[c.Title] = c
		}
	}
	return m
}

func checkTexts(t *testing.T, r *Report) {
	t.Helper()
	for _, c := range r.Checks {
		for _, s := range []string{c.Area, c.Title, c.Detail} {
			if s != "%s" && s != "%s: %s" && s != "PermitRootLogin %s" && !slices.Contains(Texts, s) {
				t.Errorf("%q is not in Texts", s)
			}
		}
	}
}

var hardened = map[string]string{
	"kernel.randomize_va_space": "2", "kernel.kptr_restrict": "1", "kernel.dmesg_restrict": "1", "kernel.yama.ptrace_scope": "1",
	"kernel.unprivileged_bpf_disabled": "2", "kernel.perf_event_paranoid": "3", "kernel.kexec_load_disabled": "1", "kernel.sysrq": "0",
	"fs.protected_symlinks": "1", "fs.protected_hardlinks": "1", "fs.protected_fifos": "2", "fs.protected_regular": "2", "fs.suid_dumpable": "0",
	"net.ipv4.tcp_syncookies": "1", "net.ipv4.conf.all.accept_redirects": "0", "net.ipv6.conf.all.accept_redirects": "0",
	"net.ipv4.conf.all.accept_source_route": "0", "net.ipv4.conf.all.rp_filter": "1", "net.ipv4.icmp_echo_ignore_broadcasts": "1",
	"net.ipv4.ip_forward": "0", "net.ipv4.conf.all.send_redirects": "0", "kernel.osrelease": "6.1.0-test",
}

func TestHardened(t *testing.T) {
	root := t.TempDir()
	sysctlTree(t, root, hardened)
	put(t, root, "sys/firmware/efi/efivars/SecureBoot-"+efiGlobal, "\x06\x00\x00\x00\x01")
	put(t, root, "sys/kernel/security/lockdown", "none [integrity] confidentiality\n")
	put(t, root, "sys/kernel/security/lsm", "lockdown,capability,landlock,yama,apparmor,bpf\n")
	put(t, root, "usr/lib/modules/6.1.0-test/modules.dep", "")
	put(t, root, "sys/devices/system/cpu/vulnerabilities/meltdown", "Not affected\n")
	put(t, root, "sys/devices/system/cpu/vulnerabilities/spectre_v2", "Mitigation: Enhanced IBRS\n")
	put(t, root, "proc/swaps", "Filename Type Size Used Priority\n/dev/zram0 partition 8388604 0 100\n/swap/swapfile file 100 0 0\n")
	put(t, root, "etc/passwd", "root:x:0:0::/root:/bin/bash\nme:x:1000:1000::/home/me:/bin/zsh\n")
	put(t, root, "proc/self/status", "Name:\tx\nUmask:\t0022\n")
	put(t, root, "var/log/pacman.log", "[2026-11-01T10:00:00+0100] [PACMAN] starting full system upgrade\n[2026-12-20T09:30:00+0100] [PACMAN] starting full system upgrade\n[2026-12-21T09:30:00+0100] [ALPM] upgraded x\n")
	put(t, root, "etc/ssh/sshd_config", "# a comment\nInclude /etc/ssh/sshd_config.d/*.conf\nPermitRootLogin yes\n")
	put(t, root, "etc/ssh/sshd_config.d/10-keys.conf", "PasswordAuthentication no\nPermitRootLogin no\n")
	setup(t, root, fakeRun{
		"findmnt -n -o SOURCE,FSTYPE -T /":              "/dev/mapper/root[/@] btrfs",
		"findmnt -n -o SOURCE,FSTYPE -T /home":          "/dev/mapper/root[/@home] btrfs",
		"findmnt -n -o SOURCE,FSTYPE -T /swap/swapfile": "/dev/mapper/root[/@swap] btrfs",
		"lsblk -s -n -o TYPE /dev/mapper/root":          "crypt\npart\ndisk",
		"systemctl is-active ufw":                       "active",
		"systemctl is-active sshd":                      "active",
		"timedatectl show -p NTPSynchronized --value":   "yes",
	})
	r := &Report{Checks: linuxChecks(context.Background())} // Linux files, on every system
	checkTexts(t, r)
	for _, c := range r.Checks {
		if c.Status != Good {
			t.Errorf("%s: %v %q %v", c.Title, c.Status, c.Detail, c.Args)
		}
	}
	m := byTitle(r)
	// the Include comes first: its values win over the later lines
	if c := m["SSH: administrator sign-in"]; c.Args[0] != "no" {
		t.Errorf("%+v", c)
	}
	if c := m["System updated"]; c.Args[1] != 2 {
		t.Errorf("%+v", c)
	}
	if _, ok := m["Home folder encrypted"]; ok {
		t.Error("/home on the same device checked twice")
	}
	if g, n := r.Score(); g != n || n < 25 {
		t.Errorf("%d/%d", g, n)
	}
	if r.Fixes() != "" {
		t.Errorf("%q", r.Fixes())
	}
}

func TestWeak(t *testing.T) {
	root := t.TempDir()
	weak := map[string]string{}
	for k, v := range hardened {
		weak[k] = v
	}
	for k, v := range map[string]string{"kernel.randomize_va_space": "0", "kernel.kptr_restrict": "0", "kernel.yama.ptrace_scope": "0", "kernel.sysrq": "1",
		"fs.protected_symlinks": "0", "fs.suid_dumpable": "1", "net.ipv4.ip_forward": "1", "kernel.osrelease": "6.2.0-new"} {
		weak[k] = v
	}
	delete(weak, "kernel.unprivileged_bpf_disabled")
	sysctlTree(t, root, weak)
	put(t, root, "sys/firmware/efi/efivars/SecureBoot-"+efiGlobal, "\x06\x00\x00\x00\x00")
	put(t, root, "sys/firmware/efi/efivars/SetupMode-"+efiGlobal, "\x06\x00\x00\x00\x01")
	put(t, root, "sys/kernel/security/lockdown", "[none] integrity confidentiality\n")
	put(t, root, "sys/kernel/security/lsm", "capability,landlock,yama,bpf\n")
	put(t, root, "usr/lib/modules/6.1.0-old/modules.dep", "")
	put(t, root, "sys/devices/system/cpu/vulnerabilities/mds", "Vulnerable: Clear CPU buffers attempted, no microcode\n")
	put(t, root, "sys/devices/system/cpu/vulnerabilities/l1tf", "Mitigation: PTE Inversion; VMX: SMT vulnerable\n")
	put(t, root, "proc/swaps", "Filename Type Size Used Priority\n/dev/sda3 partition 8388604 0 -2\n")
	put(t, root, "etc/passwd", "root:x:0:0::/root:/bin/bash\ntoor:x:0:0::/root:/bin/sh\n")
	put(t, root, "proc/self/status", "Umask:\t0000\n")
	put(t, root, "var/log/pacman.log", "[2026-08-01T10:00:00+0200] [PACMAN] starting full system upgrade\n")
	put(t, root, "etc/ssh/sshd_config", "PermitRootLogin yes\nPermitEmptyPasswords yes\nMatch User x\n  PasswordAuthentication no\n")
	setup(t, root, fakeRun{
		"findmnt -n -o SOURCE,FSTYPE -T /":            "/dev/sda2 ext4",
		"findmnt -n -o SOURCE,FSTYPE -T /home":        "/dev/sda4 ext4",
		"lsblk -s -n -o TYPE /dev/sda2":               "part\ndisk",
		"lsblk -s -n -o TYPE /dev/sda4":               "part\ndisk",
		"lsblk -s -n -o TYPE /dev/sda3":               "part\ndisk",
		"systemctl is-active ssh":                     "active",
		"timedatectl show -p NTPSynchronized --value": "no",
	})
	r := &Report{Checks: linuxChecks(context.Background())} // Linux files, on every system
	checkTexts(t, r)
	want := map[string]Status{
		"Address space randomization (ASLR)": Bad, "Kernel addresses hidden (kptr_restrict)": Warn, "Programs may not read each other (ptrace_scope)": Warn,
		"BPF for administrators only": Unknown, "Magic SysRq keys": Warn, "Protected symbolic links": Bad, "Memory dumps of privileged programs (suid_dumpable)": Bad,
		"Routing between networks (ip_forward)": Info, "Secure Boot": Warn, "Kernel lockdown": Info, "Mandatory access control (AppArmor, SELinux)": Warn,
		"Running kernel is the installed one": Warn, "Processor flaw not mitigated": Bad, "Processor flaw partly mitigated": Warn,
		"System disk encrypted": Bad, "Home folder encrypted": Bad, "Swap encrypted": Bad, "Firewall": Warn,
		"SSH: administrator sign-in": Bad, "SSH: password sign-in": Warn, "SSH: empty passwords": Bad, "Clock synchronized": Warn,
		"Second administrator account": Bad, "Rights of new files (umask)": Bad, "System updated": Bad,
	}
	m := byTitle(r)
	for title, st := range want {
		if c, ok := m[title]; !ok || c.Status != st {
			t.Errorf("%s: got %v %q, want %v", title, c.Status, c.Detail, st)
		}
	}
	if !strings.Contains(m["Secure Boot"].Detail, "setup mode") {
		t.Error(m["Secure Boot"].Detail)
	}
	fx := r.Fixes()
	for _, s := range []string{"/etc/sysctl.d/99-hardening.conf", "kernel.randomize_va_space = 2", "fs.protected_symlinks = 1", "PermitRootLogin no", "sudo timedatectl set-ntp true"} {
		if !strings.Contains(fx, s) {
			t.Errorf("no %q in\n%s", s, fx)
		}
	}
	if strings.Contains(fx, "ip_forward") {
		t.Error("an Info setting in the fixes")
	}
}

func TestWindows(t *testing.T) {
	setup(t, t.TempDir(), fakeRun{
		"powershell -NoProfile -NonInteractive -Command Get-MpComputerStatus | Select-Object AMServiceEnabled,AntivirusEnabled,RealTimeProtectionEnabled,AntivirusSignatureAge | ConvertTo-Json":   `{"AMServiceEnabled":true,"AntivirusEnabled":true,"RealTimeProtectionEnabled":true,"AntivirusSignatureAge":12}`,
		"powershell -NoProfile -NonInteractive -Command Get-NetFirewallProfile | Select-Object Name,Enabled | ConvertTo-Json":                                                                      `[{"Name":"Domain","Enabled":true},{"Name":"Private","Enabled":1},{"Name":"Public","Enabled":false}]`,
		`reg query HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System /v EnableLUA`:                                                                                                    "\r\nHKEY_LOCAL_MACHINE\\SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Policies\\System\r\n    EnableLUA    REG_DWORD    0x1\r\n",
		`reg query HKLM\SYSTEM\CurrentControlSet\Control\Terminal Server /v fDenyTSConnections`:                                                                                                    "    fDenyTSConnections    REG_DWORD    0x0\r\n",
		`reg query HKLM\SYSTEM\CurrentControlSet\Control\SecureBoot\State /v UEFISecureBootEnabled`:                                                                                                "    UEFISecureBootEnabled    REG_DWORD    0x1\r\n",
		"powershell -NoProfile -NonInteractive -Command (New-Object -ComObject Shell.Application).NameSpace('C:').Self.ExtendedProperty('System.Volume.BitLockerProtection')":                      "2\r\n",
		"powershell -NoProfile -NonInteractive -Command (Get-HotFix | Where-Object InstalledOn | Sort-Object InstalledOn -Descending | Select-Object -First 1).InstalledOn.ToString('yyyy-MM-dd')": "2026-12-10\r\n",
	})
	r := &Report{Checks: windowsChecks(context.Background())}
	checkTexts(t, r)
	var got []string
	for _, c := range r.Checks {
		got = append(got, c.Title+":"+[]string{"good", "warn", "bad", "info", "unknown"}[c.Status])
	}
	if s := strings.Join(got, " "); s != "Microsoft Defender:warn Firewall:good Firewall:good Firewall:bad User Account Control (UAC):good Remote Desktop:info Secure Boot:good System disk encrypted:bad System updated:good" {
		t.Errorf("%s", s)
	}
	if !strings.Contains(r.Fixes(), "Set-NetFirewallProfile -Profile Public -Enabled True") {
		t.Error(r.Fixes())
	}
}
