package harden

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type sysctlRule struct {
	key, area, title string
	// rate gives the status and the detail for a value
	rate func(v int) (Status, string)
	fix  string
}

func atLeast(min int, good, bad string, badStatus Status) func(int) (Status, string) {
	return func(v int) (Status, string) {
		if v >= min {
			return Good, good
		}
		return badStatus, bad
	}
}

func exactly(want int, good, bad string, badStatus Status) func(int) (Status, string) {
	return func(v int) (Status, string) {
		if v == want {
			return Good, good
		}
		return badStatus, bad
	}
}

var sysctls = []sysctlRule{
	{"kernel.randomize_va_space", "Kernel", "Address space randomization (ASLR)", func(v int) (Status, string) {
		switch v {
		case 2:
			return Good, "full: programs are loaded at random addresses"
		case 1:
			return Warn, "partial: the heap is not randomized"
		}
		return Bad, "off: exploits find their targets at fixed addresses"
	}, "kernel.randomize_va_space = 2"},
	{"kernel.kptr_restrict", "Kernel", "Kernel addresses hidden (kptr_restrict)", atLeast(1, "hidden from users", "shown to every user in /proc: they help kernel exploits", Warn), "kernel.kptr_restrict = 1"},
	{"kernel.dmesg_restrict", "Kernel", "Kernel log closed to users (dmesg_restrict)", atLeast(1, "only an administrator reads it", "any user may read the kernel log", Warn), "kernel.dmesg_restrict = 1"},
	{"kernel.yama.ptrace_scope", "Kernel", "Programs may not read each other (ptrace_scope)", atLeast(1, "only a program's parent may trace it", "any program may read the memory of the user's other programs: a browser's, a password manager's", Warn), "kernel.yama.ptrace_scope = 1"},
	{"kernel.unprivileged_bpf_disabled", "Kernel", "BPF for administrators only", atLeast(1, "users may not load BPF programs", "any user may load BPF programs into the kernel, a frequent way in", Warn), "kernel.unprivileged_bpf_disabled = 1"},
	{"kernel.perf_event_paranoid", "Kernel", "Performance counters limited (perf_event_paranoid)", atLeast(2, "users see only their own programs", "users may watch the kernel and other programs", Warn), "kernel.perf_event_paranoid = 2"},
	{"kernel.kexec_load_disabled", "Kernel", "Replacing the running kernel (kexec)", func(v int) (Status, string) {
		if v == 1 {
			return Good, "turned off until the next start"
		}
		return Info, "possible for an administrator; turning it off also stops kdump"
	}, ""},
	{"kernel.sysrq", "Kernel", "Magic SysRq keys", func(v int) (Status, string) {
		switch {
		case v == 0:
			return Good, "off"
		case v == 1:
			return Warn, "all on: anyone at the keyboard may kill programs or reboot, even on a locked screen"
		}
		return Info, "some on (mask %d)"
	}, "kernel.sysrq = 0"},
	{"fs.protected_symlinks", "Files", "Protected symbolic links", exactly(1, "a link in a shared folder is followed only by its owner", "links in /tmp may trick a program into writing elsewhere", Bad), "fs.protected_symlinks = 1"},
	{"fs.protected_hardlinks", "Files", "Protected hard links", exactly(1, "users may link only to their own files", "users may hard-link to others' files", Bad), "fs.protected_hardlinks = 1"},
	{"fs.protected_fifos", "Files", "Protected FIFOs in shared folders", atLeast(1, "on", "off", Warn), "fs.protected_fifos = 1"},
	{"fs.protected_regular", "Files", "Protected files in shared folders", atLeast(1, "on", "off", Warn), "fs.protected_regular = 1"},
	{"fs.suid_dumpable", "Files", "Memory dumps of privileged programs (suid_dumpable)", func(v int) (Status, string) {
		switch v {
		case 0:
			return Good, "not written"
		case 2:
			return Info, "written readable by the administrator only (systemd-coredump keeps them)"
		}
		return Bad, "written readable by the user: secrets of setuid programs may leak"
	}, "fs.suid_dumpable = 0"},
	{"net.ipv4.tcp_syncookies", "Network", "SYN flood protection (syncookies)", atLeast(1, "on", "off: a flood of half-open connections can block the computer", Warn), "net.ipv4.tcp_syncookies = 1"},
	{"net.ipv4.conf.all.accept_redirects", "Network", "ICMP redirects refused (IPv4)", exactly(0, "refused", "accepted: a computer on the network may reroute traffic", Warn), "net.ipv4.conf.all.accept_redirects = 0"},
	{"net.ipv6.conf.all.accept_redirects", "Network", "ICMP redirects refused (IPv6)", exactly(0, "refused", "accepted: a computer on the network may reroute traffic", Warn), "net.ipv6.conf.all.accept_redirects = 0"},
	{"net.ipv4.conf.all.accept_source_route", "Network", "Source-routed packets refused", exactly(0, "refused", "accepted: a sender may choose the way packets take", Warn), "net.ipv4.conf.all.accept_source_route = 0"},
	{"net.ipv4.conf.all.rp_filter", "Network", "Spoofed addresses dropped (rp_filter)", atLeast(1, "on", "off: packets with forged sender addresses are taken", Warn), "net.ipv4.conf.all.rp_filter = 1"},
	{"net.ipv4.icmp_echo_ignore_broadcasts", "Network", "Broadcast pings ignored", atLeast(1, "ignored", "answered: the computer can be used to amplify an attack", Warn), "net.ipv4.icmp_echo_ignore_broadcasts = 1"},
	{"net.ipv4.ip_forward", "Network", "Routing between networks (ip_forward)", func(v int) (Status, string) {
		if v == 0 {
			return Good, "off"
		}
		return Info, "on: Docker, virtual machines and hotspots need it; the computer passes packets between its networks"
	}, ""},
	{"net.ipv4.conf.all.send_redirects", "Network", "Sending ICMP redirects", func(v int) (Status, string) {
		if v == 0 {
			return Good, "off"
		}
		return Info, "on: matters only when the computer routes"
	}, ""},
}

func linuxChecks(ctx context.Context) []Check {
	var out []Check
	for _, r := range sysctls {
		s, err := readFile("proc/sys/" + strings.ReplaceAll(r.key, ".", "/"))
		v, perr := strconv.Atoi(strings.Fields(s + " x")[0])
		if err != nil || perr != nil {
			out = append(out, Check{Area: r.area, Title: r.title, Status: Unknown, Detail: "not in this kernel"})
			continue
		}
		st, d := r.rate(v)
		c := Check{Area: r.area, Title: r.title, Status: st, Detail: d, Fix: r.fix, Sysctl: true}
		if strings.Contains(d, "%d") {
			c.Args = []any{v}
		}
		out = append(out, c)
	}
	out = append(out, bootChecks()...)
	out = append(out, cpuChecks()...)
	out = append(out, diskChecks(ctx)...)
	out = append(out, serviceChecks(ctx)...)
	out = append(out, accountChecks()...)
	out = append(out, updateChecks()...)
	return out
}

const efiGlobal = "8be4df61-93ca-11d2-aa0d-00e098032b8c"

// efiVar reads a one-byte EFI variable (after its 4 attribute bytes).
func efiVar(name string) (int, bool) {
	b, err := os.ReadFile(path("sys/firmware/efi/efivars/" + name + "-" + efiGlobal))
	if err != nil || len(b) < 5 {
		return 0, false
	}
	return int(b[4]), true
}

func bootChecks() []Check {
	var out []Check
	sb := Check{Area: "Boot", Title: "Secure Boot"}
	if _, err := os.Stat(path("sys/firmware/efi")); err != nil {
		sb.Status, sb.Detail = Info, "the computer starts the old way (BIOS): there is no Secure Boot"
	} else if v, ok := efiVar("SecureBoot"); !ok {
		sb.Status, sb.Detail = Unknown, "the firmware does not say"
	} else if v == 1 {
		sb.Status, sb.Detail = Good, "on: only signed boot loaders and kernels start"
	} else {
		sb.Status, sb.Detail = Warn, "off: a changed boot loader or kernel would start unnoticed"
		if m, ok := efiVar("SetupMode"); ok && m == 1 {
			sb.Detail = "off, in setup mode (no keys enrolled): a changed boot loader or kernel would start unnoticed"
		}
		sb.Fix = "# Secure Boot: enroll your own keys (sbctl) and turn it on in the firmware settings"
	}
	out = append(out, sb)
	if s, err := readFile("sys/kernel/security/lockdown"); err == nil {
		mode := ""
		if i, j := strings.Index(s, "["), strings.Index(s, "]"); i >= 0 && j > i {
			mode = s[i+1 : j]
		}
		c := Check{Area: "Boot", Title: "Kernel lockdown"}
		if mode == "none" || mode == "" {
			c.Status, c.Detail = Info, "off: an administrator may change the running kernel (usual without Secure Boot)"
		} else {
			c.Status, c.Detail, c.Args = Good, "on (%s)", []any{mode}
		}
		out = append(out, c)
	}
	if s, err := readFile("sys/kernel/security/lsm"); err == nil {
		c := Check{Area: "Boot", Title: "Mandatory access control (AppArmor, SELinux)"}
		var mac []string
		for _, m := range strings.Split(s, ",") {
			switch m {
			case "apparmor", "selinux", "smack", "tomoyo":
				mac = append(mac, m)
			}
		}
		if len(mac) > 0 {
			c.Status, c.Detail, c.Args = Good, "%s", []any{strings.Join(mac, ", ")}
		} else {
			c.Status, c.Detail = Warn, "none: programs are held back only by the rights of their user"
		}
		out = append(out, c)
	}
	if rel, err := readFile("proc/sys/kernel/osrelease"); err == nil {
		if _, err := os.Stat(path("usr/lib/modules")); err == nil {
			c := Check{Area: "Boot", Title: "Running kernel is the installed one"}
			if _, err := os.Stat(path("usr/lib/modules/" + rel)); err != nil {
				c.Status, c.Detail, c.Args = Warn, "the kernel was updated: restart to run the new one (%s runs now)", []any{rel}
				c.Fix = "# restart the computer"
			} else {
				c.Status, c.Detail, c.Args = Good, "%s", []any{rel}
			}
			out = append(out, c)
		}
	}
	return out
}

func cpuChecks() []Check {
	fs, _ := filepath.Glob(path("sys/devices/system/cpu/vulnerabilities/*"))
	if len(fs) == 0 {
		return nil
	}
	var out []Check
	for _, f := range fs {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		s := strings.TrimSpace(string(b))
		name := filepath.Base(f)
		switch {
		case strings.HasPrefix(s, "Vulnerable"):
			out = append(out, Check{Area: "Processor", Title: "Processor flaw not mitigated", Status: Bad, Detail: "%s: %s", Args: []any{name, s}, Fix: "# update the microcode package and the kernel, and check the firmware (BIOS) for an update"})
		case strings.Contains(s, "Vulnerable") || strings.Contains(s, "vulnerable"):
			out = append(out, Check{Area: "Processor", Title: "Processor flaw partly mitigated", Status: Warn, Detail: "%s: %s", Args: []any{name, s}})
		}
	}
	if len(out) == 0 {
		out = append(out, Check{Area: "Processor", Title: "Processor flaws (Spectre, Meltdown…)", Status: Good, Detail: "all %d known are mitigated or do not apply", Args: []any{len(fs)}})
	}
	return out
}

// encrypted says whether a block device sits on an encrypted one.
func encrypted(ctx context.Context, dev string) (bool, error) {
	out, err := run(ctx, "lsblk", "-s", "-n", "-o", "TYPE", dev)
	if err != nil {
		return false, err
	}
	for _, t := range strings.Fields(out) {
		if t == "crypt" {
			return true, nil
		}
	}
	return false, nil
}

func source(ctx context.Context, target string) (string, string, error) {
	out, err := run(ctx, "findmnt", "-n", "-o", "SOURCE,FSTYPE", "-T", target)
	if err != nil {
		return "", "", err
	}
	f := strings.Fields(out)
	if len(f) < 2 {
		return "", "", fmt.Errorf("findmnt: %q", out)
	}
	src := f[0]
	if i := strings.Index(src, "["); i > 0 { // a btrfs subvolume
		src = src[:i]
	}
	return src, f[1], nil
}

func diskChecks(ctx context.Context) []Check {
	var out []Check
	check := func(title, target string) string {
		c := Check{Area: "Disks", Title: title}
		src, fstype, err := source(ctx, target)
		if err == nil && !strings.HasPrefix(src, "/dev/") {
			c.Status, c.Detail, c.Args = Info, "on %s (%s)", []any{src, fstype}
			out = append(out, c)
			return src
		}
		enc := false
		if err == nil {
			enc, err = encrypted(ctx, src)
		}
		switch {
		case err != nil:
			c.Status, c.Detail = Unknown, "could not be read"
		case enc:
			c.Status, c.Detail, c.Args = Good, "encrypted (%s)", []any{src}
		default:
			c.Status, c.Detail, c.Args = Bad, "not encrypted (%s): a lost or stolen computer gives the files away", []any{src}
			c.Fix = "# disk encryption (LUKS) is set up when installing; back up and reinstall with encryption"
		}
		out = append(out, c)
		return src
	}
	rootSrc := check("System disk encrypted", "/")
	if s, _, err := source(ctx, "/home"); err == nil && s != rootSrc {
		check("Home folder encrypted", "/home")
	}
	if sw, err := readFile("proc/swaps"); err == nil {
		for _, l := range strings.Split(sw, "\n")[1:] {
			f := strings.Fields(l)
			if len(f) < 2 {
				continue
			}
			c := Check{Area: "Disks", Title: "Swap encrypted"}
			switch {
			case strings.Contains(f[0], "zram"):
				continue // in memory
			case f[1] == "file":
				src, _, err := source(ctx, f[0])
				if err == nil {
					var enc bool
					if enc, err = encrypted(ctx, src); err == nil {
						if enc {
							c.Status, c.Detail, c.Args = Good, "encrypted (%s)", []any{f[0]}
						} else {
							c.Status, c.Detail, c.Args = Bad, "not encrypted (%s): what memory puts there stays on the disk", []any{f[0]}
						}
					}
				}
				if err != nil {
					c.Status, c.Detail = Unknown, "could not be read"
				}
			default:
				enc, err := encrypted(ctx, f[0])
				switch {
				case err != nil:
					c.Status, c.Detail = Unknown, "could not be read"
				case enc:
					c.Status, c.Detail, c.Args = Good, "encrypted (%s)", []any{f[0]}
				default:
					c.Status, c.Detail, c.Args = Bad, "not encrypted (%s): what memory puts there stays on the disk", []any{f[0]}
				}
			}
			out = append(out, c)
		}
	}
	return out
}

func active(ctx context.Context, unit string) bool {
	s, _ := run(ctx, "systemctl", "is-active", unit)
	return s == "active"
}

func serviceChecks(ctx context.Context) []Check {
	var out []Check
	fw := Check{Area: "Services", Title: "Firewall"}
	for _, u := range []string{"ufw", "firewalld", "nftables", "iptables", "ip6tables"} {
		if active(ctx, u) {
			fw.Status, fw.Detail, fw.Args = Good, "%s is running (reading its rules needs an administrator)", []any{u}
			break
		}
	}
	if fw.Detail == "" {
		fw.Status, fw.Detail = Warn, "no firewall service is running (ufw, firewalld, nftables): what listens on the network is open to it"
		fw.Fix = "sudo pacman -S ufw && sudo ufw enable && sudo systemctl enable --now ufw  # or your system's package manager"
	}
	out = append(out, fw)
	sshOn := active(ctx, "sshd") || active(ctx, "ssh")
	if !sshOn {
		out = append(out, Check{Area: "Services", Title: "SSH server", Status: Good, Detail: "not running"})
	} else {
		cfg := sshdConfig("etc/ssh/sshd_config", 0)
		root := cfg["permitrootlogin"]
		if root == "" {
			root = "prohibit-password"
		}
		c := Check{Area: "Services", Title: "SSH: administrator sign-in"}
		if root == "yes" {
			c.Status, c.Detail, c.Fix = Bad, "root may sign in with a password", "# in /etc/ssh/sshd_config: PermitRootLogin no"
		} else {
			c.Status, c.Detail, c.Args = Good, "PermitRootLogin %s", []any{root}
		}
		out = append(out, c)
		pw := cfg["passwordauthentication"]
		c = Check{Area: "Services", Title: "SSH: password sign-in"}
		if pw == "no" {
			c.Status, c.Detail = Good, "keys only"
		} else {
			c.Status, c.Detail, c.Fix = Warn, "passwords are taken: they can be guessed, keys cannot", "# in /etc/ssh/sshd_config: PasswordAuthentication no (after adding your key)"
		}
		out = append(out, c)
		if cfg["permitemptypasswords"] == "yes" {
			out = append(out, Check{Area: "Services", Title: "SSH: empty passwords", Status: Bad, Detail: "accounts without a password may sign in", Fix: "# in /etc/ssh/sshd_config: PermitEmptyPasswords no"})
		}
	}
	if s, err := run(ctx, "timedatectl", "show", "-p", "NTPSynchronized", "--value"); err == nil {
		c := Check{Area: "Services", Title: "Clock synchronized"}
		if s == "yes" {
			c.Status, c.Detail = Good, "yes"
		} else {
			c.Status, c.Detail, c.Fix = Warn, "no: certificates and logs depend on the right time", "sudo timedatectl set-ntp true"
		}
		out = append(out, c)
	}
	return out
}

// sshdConfig reads the settings as sshd does: the first value of a
// keyword wins, Include is read in place, Match blocks are left out.
func sshdConfig(p string, depth int) map[string]string {
	cfg := map[string]string{}
	s, err := readFile(p)
	if err != nil || depth > 4 {
		return cfg
	}
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		f := strings.Fields(strings.Replace(l, "=", " ", 1))
		if len(f) < 2 {
			continue
		}
		k := strings.ToLower(f[0])
		if k == "match" {
			break
		}
		if k == "include" {
			for _, pat := range f[1:] {
				if !strings.HasPrefix(pat, "/") {
					pat = "/etc/ssh/" + pat
				}
				ms, _ := filepath.Glob(path(pat))
				for _, m := range ms {
					rel, _ := filepath.Rel(Root, m)
					for kk, vv := range sshdConfig(filepath.ToSlash(rel), depth+1) {
						if _, ok := cfg[kk]; !ok {
							cfg[kk] = vv
						}
					}
				}
			}
			continue
		}
		if _, ok := cfg[k]; !ok {
			cfg[k] = strings.ToLower(f[1])
		}
	}
	return cfg
}

func accountChecks() []Check {
	var out []Check
	if s, err := readFile("etc/passwd"); err == nil {
		extra := 0
		for _, l := range strings.Split(s, "\n") {
			f := strings.Split(l, ":")
			if len(f) >= 3 && f[2] == "0" && f[0] != "root" {
				extra++
				out = append(out, Check{Area: "Accounts", Title: "Second administrator account", Status: Bad, Detail: "%s has user number 0: it is root under another name", Args: []any{f[0]}})
			}
		}
		if extra == 0 {
			out = append(out, Check{Area: "Accounts", Title: "Administrator accounts", Status: Good, Detail: "only root has user number 0"})
		}
	}
	if s, err := readFile("proc/self/status"); err == nil {
		for _, l := range strings.Split(s, "\n") {
			if v, ok := strings.CutPrefix(l, "Umask:"); ok {
				m, err := strconv.ParseInt(strings.TrimSpace(v), 8, 32)
				if err != nil {
					break
				}
				c := Check{Area: "Accounts", Title: "Rights of new files (umask)", Args: []any{fmt.Sprintf("%04o", m)}}
				switch {
				case m&0o002 == 0:
					c.Status, c.Detail, c.Fix = Bad, "%s: everyone may change your new files", "# in ~/.profile: umask 022"
				case m&0o020 == 0:
					c.Status, c.Detail = Info, "%s: your group may change your new files"
				default:
					c.Status, c.Detail = Good, "%s"
				}
				out = append(out, c)
				break
			}
		}
	}
	return out
}

func updateChecks() []Check {
	c := Check{Area: "Updates", Title: "System updated"}
	var last time.Time
	if s, err := readFile("var/log/pacman.log"); err == nil {
		i := strings.LastIndex(s, "[PACMAN] starting full system upgrade")
		if i >= 0 {
			if j := strings.LastIndex(s[:i], "["); j >= 0 {
				if k := strings.Index(s[j:], "]"); k > 0 {
					stamp := s[j+1 : j+k]
					for _, layout := range []string{"2006-01-02T15:04:05-0700", "2006-01-02 15:04"} {
						if t, err := time.Parse(layout, stamp); err == nil {
							last = t
							break
						}
					}
				}
			}
		}
	} else if s, err := readFile("var/log/apt/history.log"); err == nil {
		i := strings.LastIndex(s, "Start-Date: ")
		if i >= 0 {
			line := strings.SplitN(s[i+len("Start-Date: "):], "\n", 2)[0]
			if t, err := time.ParseInLocation("2006-01-02  15:04:05", strings.TrimSpace(line), time.Local); err == nil {
				last = t
			}
		}
	}
	if last.IsZero() {
		c.Status, c.Detail = Unknown, "the package manager's log was not found"
		return []Check{c}
	}
	days := int(now().Sub(last).Hours() / 24)
	c.Args = []any{last.Local().Format("2006-01-02"), days}
	switch {
	case days <= 14:
		c.Status, c.Detail = Good, "last full update %s (%d days ago)"
	case days <= 45:
		c.Status, c.Detail, c.Fix = Warn, "last full update %s (%d days ago): fixes for known holes are waiting", "sudo pacman -Syu  # or your system's update"
	default:
		c.Status, c.Detail, c.Fix = Bad, "last full update %s (%d days ago): fixes for known holes are waiting", "sudo pacman -Syu  # or your system's update"
	}
	return []Check{c}
}
