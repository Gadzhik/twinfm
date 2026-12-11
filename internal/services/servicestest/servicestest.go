// Package servicestest is a fake systemctl and journalctl for tests, run
// as the test binary itself (see containerstest). Units live in
// $FAKE_SYSTEMD_DIR/state.json; calls go to $FAKE_SYSTEMD_DIR/calls.
package servicestest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Unit is a fake service.
type Unit struct {
	Unit, Description, Active, Sub, Enabled string
	Journal                                 []string
}

// Setup writes the initial units.
func Setup(dir string, us []Unit) error {
	b, _ := json.Marshal(us)
	return os.WriteFile(filepath.Join(dir, "state.json"), b, 0o644)
}

// Calls returns the commands run so far, spaces as "_".
func Calls(dir string) []string {
	b, _ := os.ReadFile(filepath.Join(dir, "calls"))
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(b)), " ", "_"))
}

// Install copies the running test binary into dir as systemctl and
// journalctl and returns their paths.
func Install(dir string) (systemctl, journalctl string, err error) {
	exe, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		return "", "", err
	}
	ext := filepath.Ext(exe) // .exe on Windows
	systemctl, journalctl = filepath.Join(dir, "systemctl"+ext), filepath.Join(dir, "journalctl"+ext)
	for _, p := range []string{systemctl, journalctl} {
		if err := os.WriteFile(p, b, 0o755); err != nil {
			return "", "", err
		}
	}
	return systemctl, journalctl, nil
}

// Main answers like systemctl or journalctl (by the name the binary runs
// under) and exits; false when not a fake.
func Main(args []string) bool {
	dir := os.Getenv("FAKE_SYSTEMD_DIR")
	as := strings.TrimSuffix(filepath.Base(os.Args[0]), filepath.Ext(os.Args[0]))
	if dir == "" || (as != "systemctl" && as != "journalctl") {
		return false
	}
	f, _ := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	fmt.Fprintln(f, as+" "+strings.Join(args, " "))
	f.Close()
	var us []Unit
	b, _ := os.ReadFile(filepath.Join(dir, "state.json"))
	json.Unmarshal(b, &us)
	if len(args) > 0 && args[0] == "--user" {
		args = args[1:]
	}
	last := ""
	if len(args) > 0 {
		last = args[len(args)-1]
	}
	find := func(name string) *Unit {
		for i := range us {
			if us[i].Unit == name {
				return &us[i]
			}
		}
		fmt.Fprintf(os.Stderr, "Unit %s not found.\n", name)
		os.Exit(5)
		return nil
	}
	save := func() {
		b, _ := json.Marshal(us)
		os.WriteFile(filepath.Join(dir, "state.json"), b, 0o644)
	}
	if as == "journalctl" {
		unit, follow := "", false
		for i, a := range args {
			if (a == "-u" || a == "--user-unit") && i+1 < len(args) {
				unit = args[i+1]
			}
			follow = follow || a == "-f"
		}
		if unit == "" { // the whole journal
			for _, u := range us {
				for _, l := range u.Journal {
					fmt.Println(u.Unit + ": " + l)
				}
			}
		} else {
			for _, l := range find(unit).Journal {
				fmt.Println(l)
			}
		}
		for i := 1; follow; i++ {
			time.Sleep(100 * time.Millisecond)
			fmt.Printf("journal tick %d\n", i)
		}
		os.Exit(0)
	}
	switch args[0] {
	case "list-units":
		var out []map[string]string
		for _, u := range us {
			if u.Active != "" { // "" = only a unit file
				out = append(out, map[string]string{"unit": u.Unit, "load": "loaded", "active": u.Active, "sub": u.Sub, "description": u.Description})
			}
		}
		j, _ := json.Marshal(out)
		fmt.Println(string(j))
	case "list-unit-files":
		var out []map[string]any
		for _, u := range us {
			out = append(out, map[string]any{"unit_file": u.Unit, "state": u.Enabled, "preset": nil})
		}
		j, _ := json.Marshal(out)
		fmt.Println(string(j))
	case "start", "restart":
		u := find(last)
		u.Active, u.Sub = "active", "running"
		save()
	case "stop":
		u := find(last)
		u.Active, u.Sub = "inactive", "dead"
		save()
	case "enable", "disable":
		find(last).Enabled = args[0] + "d"
		save()
	case "status":
		u := find(last)
		fmt.Printf("● %s - %s\n     Active: %s (%s)\n", u.Unit, u.Description, u.Active, u.Sub)
		if u.Active != "active" {
			os.Exit(3)
		}
	default:
		fmt.Fprintln(os.Stderr, "fake systemctl: unknown command", args[0])
		os.Exit(1)
	}
	os.Exit(0)
	return true
}
