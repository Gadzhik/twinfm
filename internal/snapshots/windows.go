//go:build windows

package snapshots

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"twinfm/internal/platform"
)

// the shadow copies and the volumes, from WMI (no text in the user's
// language to read)
const shadowScript = `$ErrorActionPreference='Stop'
$s = @(Get-CimInstance Win32_ShadowCopy | ForEach-Object { [pscustomobject]@{Id=[string]$_.ID; Device=[string]$_.DeviceObject; Volume=[string]$_.VolumeName; Time=$_.InstallDate.ToUniversalTime().ToString('o')} })
$v = @(Get-CimInstance Win32_Volume | ForEach-Object { [pscustomobject]@{Id=[string]$_.DeviceID; Name=[string]$_.Name} })
[pscustomobject]@{Shadows=$s; Volumes=$v} | ConvertTo-Json -Compress -Depth 3`

type wmiOut struct {
	Shadows []struct{ Id, Device, Volume, Time string }
	Volumes []struct{ Id, Name string }
}

func forOS(p string) ([]Snap, error) {
	vol := filepath.VolumeName(p) + `\` // C:\
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", shadowScript)
	platform.HideWindow(cmd)
	b, err := cmd.Output()
	if err != nil {
		// mostly "access denied" (not an administrator); WMI may also be off
		return nil, &Problem{Err: ErrNoAccess, Where: vol, Hint: hintShadowAdmin}
	}
	var out wmiOut
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	ids := map[string]bool{} // the volume ids of this drive
	for _, v := range out.Volumes {
		if strings.EqualFold(v.Name, vol) {
			ids[strings.ToLower(v.Id)] = true
		}
	}
	var snaps []Snap
	for _, s := range out.Shadows {
		if !ids[strings.ToLower(s.Volume)] {
			continue
		}
		t, _ := time.Parse(time.RFC3339Nano, s.Time)
		id := s.Device[strings.LastIndex(s.Device, "Copy")+4:]
		if id == "" {
			id = strings.Trim(s.Id, "{}")
		}
		snaps = append(snaps, Snap{ID: id, Time: t.Local(), Kind: "shadow", vol: vol, base: s.Device, raw: true})
	}
	if len(snaps) == 0 {
		if len(out.Shadows) == 0 && len(out.Volumes) == 0 {
			return nil, &Problem{Err: ErrNoAccess, Where: vol, Hint: hintShadowAdmin}
		}
		return nil, &Problem{Err: ErrNone, Where: vol, Hint: hintShadowNone}
	}
	return snaps, nil
}
