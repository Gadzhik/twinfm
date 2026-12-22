package harden

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// regDWORD reads "reg query … /v Name" output: "    Name    REG_DWORD    0x1".
func regDWORD(out, name string) (int, bool) {
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) >= 3 && strings.EqualFold(f[0], name) && f[1] == "REG_DWORD" {
			v, err := strconv.ParseInt(strings.TrimPrefix(strings.ToLower(f[2]), "0x"), 16, 64)
			return int(v), err == nil
		}
	}
	return 0, false
}

type defender struct {
	AMServiceEnabled          bool
	AntivirusEnabled          bool
	RealTimeProtectionEnabled bool
	AntivirusSignatureAge     int
}

func parseDefender(js string) (defender, bool) {
	var d defender
	return d, json.Unmarshal([]byte(js), &d) == nil && js != ""
}

type fwProfile struct {
	Name    string
	Enabled any // true/false, or 1/0 from older PowerShell
}

func parseFirewall(js string) []fwProfile {
	var ps []fwProfile
	if err := json.Unmarshal([]byte(js), &ps); err != nil {
		var p fwProfile
		if json.Unmarshal([]byte(js), &p) == nil && p.Name != "" {
			return []fwProfile{p}
		}
		return nil
	}
	return ps
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return strings.EqualFold(x, "true") || x == "1"
	}
	return false
}

func ps(ctx context.Context, script string) (string, error) {
	return run(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script)
}

func reg(ctx context.Context, key, name string) (int, bool) {
	out, err := run(ctx, "reg", "query", key, "/v", name)
	if err != nil {
		return 0, false
	}
	return regDWORD(out, name)
}

func windowsChecks(ctx context.Context) []Check {
	var out []Check
	dc := Check{Area: "Services", Title: "Microsoft Defender"}
	if js, err := ps(ctx, "Get-MpComputerStatus | Select-Object AMServiceEnabled,AntivirusEnabled,RealTimeProtectionEnabled,AntivirusSignatureAge | ConvertTo-Json"); err != nil {
		dc.Status, dc.Detail = Unknown, "could not be read (another antivirus may be in charge)"
	} else if d, ok := parseDefender(js); !ok {
		dc.Status, dc.Detail = Unknown, "could not be read (another antivirus may be in charge)"
	} else if !d.AntivirusEnabled || !d.RealTimeProtectionEnabled {
		dc.Status, dc.Detail = Bad, "real-time protection is off"
	} else if d.AntivirusSignatureAge > 7 {
		dc.Status, dc.Detail, dc.Args = Warn, "on, but its signatures are %d days old", []any{d.AntivirusSignatureAge}
	} else {
		dc.Status, dc.Detail = Good, "on, with fresh signatures"
	}
	out = append(out, dc)
	if js, err := ps(ctx, "Get-NetFirewallProfile | Select-Object Name,Enabled | ConvertTo-Json"); err == nil {
		for _, p := range parseFirewall(js) {
			c := Check{Area: "Services", Title: "Firewall", Args: []any{p.Name}}
			if truthy(p.Enabled) {
				c.Status, c.Detail = Good, "%s profile: on"
			} else {
				c.Status, c.Detail, c.Fix = Bad, "%s profile: off", "Set-NetFirewallProfile -Profile "+p.Name+" -Enabled True  # PowerShell as administrator"
			}
			out = append(out, c)
		}
	}
	if v, ok := reg(ctx, `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, "EnableLUA"); ok {
		c := Check{Area: "Accounts", Title: "User Account Control (UAC)"}
		if v == 1 {
			c.Status, c.Detail = Good, "on"
		} else {
			c.Status, c.Detail = Bad, "off: every program runs with full rights"
		}
		out = append(out, c)
	}
	if v, ok := reg(ctx, `HKLM\SYSTEM\CurrentControlSet\Control\Terminal Server`, "fDenyTSConnections"); ok {
		c := Check{Area: "Services", Title: "Remote Desktop"}
		if v == 1 {
			c.Status, c.Detail = Good, "off"
		} else {
			c.Status, c.Detail = Info, "on: others may sign in to this computer over the network"
		}
		out = append(out, c)
	}
	if v, ok := reg(ctx, `HKLM\SYSTEM\CurrentControlSet\Control\SecureBoot\State`, "UEFISecureBootEnabled"); ok {
		c := Check{Area: "Boot", Title: "Secure Boot"}
		if v == 1 {
			c.Status, c.Detail = Good, "on: only signed boot loaders and kernels start"
		} else {
			c.Status, c.Detail = Warn, "off: a changed boot loader or kernel would start unnoticed"
		}
		out = append(out, c)
	}
	// readable without an administrator through the shell's property
	if s, err := ps(ctx, "(New-Object -ComObject Shell.Application).NameSpace('C:').Self.ExtendedProperty('System.Volume.BitLockerProtection')"); err == nil {
		c := Check{Area: "Disks", Title: "System disk encrypted"}
		switch strings.TrimSpace(s) {
		case "1":
			c.Status, c.Detail, c.Args = Good, "encrypted (%s)", []any{"BitLocker"}
		case "2":
			c.Status, c.Detail, c.Args = Bad, "not encrypted (%s): a lost or stolen computer gives the files away", []any{"C:"}
		default:
			c.Status, c.Detail = Unknown, "could not be read"
		}
		out = append(out, c)
	}
	if s, err := ps(ctx, "(Get-HotFix | Where-Object InstalledOn | Sort-Object InstalledOn -Descending | Select-Object -First 1).InstalledOn.ToString('yyyy-MM-dd')"); err == nil {
		if t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(s), time.Local); err == nil {
			days := int(now().Sub(t).Hours() / 24)
			c := Check{Area: "Updates", Title: "System updated", Args: []any{t.Format("2006-01-02"), days}}
			switch {
			case days <= 45:
				c.Status, c.Detail = Good, "last full update %s (%d days ago)"
			default:
				c.Status, c.Detail = Warn, "last full update %s (%d days ago): fixes for known holes are waiting"
			}
			out = append(out, c)
		}
	}
	return out
}
