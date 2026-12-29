// Package smart reads a disk's health as smartctl (smartmontools) gives
// it in JSON: from a saved `smartctl --json -a` file, or by running it
// (reading a disk needs an administrator).
package smart

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"twinfm/internal/platform"
)

// Report is one disk.
type Report struct {
	Device     string
	Protocol   string // NVMe, ATA, SCSI
	Model      string
	Serial     string
	Firmware   string
	Capacity   int64
	Passed     *bool // smartctl's overall health; nil: not read
	Temp       int
	TempLimit  int // the drive's operating limit
	PowerHours int64
	Cycles     int64
	ExitStatus int
	Messages   []string

	// NVMe health log
	NVMe            bool
	CriticalWarning int
	PercentUsed     int
	Spare           int
	SpareThreshold  int
	MediaErrors     int64
	ErrorLog        int64
	UnsafeShutdowns int64
	Written         int64 // bytes
	Read            int64

	// ATA (SATA disks and SSDs): the raw counts of the attributes that
	// tell a disk going bad, by id (5, 187, 197, 198); missing when the
	// drive does not keep one
	ATA map[int]int64
}

// The ATA attributes read: bad sectors moved to spares, errors the drive
// could not correct, sectors waiting to be moved after a failed read,
// sectors the offline scan could not read.
const (
	ATAReallocated   = 5
	ATAUncorrectable = 187
	ATAPending       = 197
	ATAOffline       = 198
)

// Problem is something to act on or to know.
type Problem struct {
	Serious bool
	Text    string // Format with Args filled in
	Format  string
	Args    []any
}

type raw struct {
	Smartctl struct {
		ExitStatus int `json:"exit_status"`
		Messages   []struct {
			String   string `json:"string"`
			Severity string `json:"severity"`
		} `json:"messages"`
	} `json:"smartctl"`
	Device struct {
		Name     string `json:"name"`
		Protocol string `json:"protocol"`
	} `json:"device"`
	Model    string `json:"model_name"`
	Serial   string `json:"serial_number"`
	Firmware string `json:"firmware_version"`
	Capacity struct {
		Bytes int64 `json:"bytes"`
	} `json:"user_capacity"`
	Status *struct {
		Passed *bool `json:"passed"`
	} `json:"smart_status"`
	Temperature struct {
		Current  int `json:"current"`
		OpLimit  int `json:"op_limit_max"`
		Critical int `json:"critical_limit_max"`
	} `json:"temperature"`
	PowerOn struct {
		Hours int64 `json:"hours"`
	} `json:"power_on_time"`
	Cycles int64 `json:"power_cycle_count"`
	NVMe   *struct {
		CriticalWarning int   `json:"critical_warning"`
		PercentUsed     int   `json:"percentage_used"`
		Spare           int   `json:"available_spare"`
		SpareThreshold  int   `json:"available_spare_threshold"`
		MediaErrors     int64 `json:"media_errors"`
		ErrorLog        int64 `json:"num_err_log_entries"`
		Unsafe          int64 `json:"unsafe_shutdowns"`
		UnitsWritten    int64 `json:"data_units_written"`
		UnitsRead       int64 `json:"data_units_read"`
	} `json:"nvme_smart_health_information_log"`
	Version []int `json:"json_format_version"`
	ATA     *struct {
		Table []struct {
			ID  int `json:"id"`
			Raw struct {
				Value int64 `json:"value"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
}

// ErrNotSmartctl is JSON that smartctl did not write.
var ErrNotSmartctl = errors.New("not the JSON output of smartctl")

// Parse reads smartctl's JSON.
func Parse(data []byte) (*Report, error) {
	var x raw
	if err := json.Unmarshal(data, &x); err != nil {
		return nil, err
	}
	if len(x.Version) == 0 {
		return nil, ErrNotSmartctl
	}
	r := &Report{Device: x.Device.Name, Protocol: x.Device.Protocol, Model: x.Model, Serial: x.Serial, Firmware: x.Firmware,
		Capacity: x.Capacity.Bytes, Temp: x.Temperature.Current, TempLimit: x.Temperature.OpLimit,
		PowerHours: x.PowerOn.Hours, Cycles: x.Cycles, ExitStatus: x.Smartctl.ExitStatus}
	if x.Status != nil {
		r.Passed = x.Status.Passed
	}
	for _, m := range x.Smartctl.Messages {
		r.Messages = append(r.Messages, m.String)
	}
	if n := x.NVMe; n != nil {
		r.NVMe = true
		r.CriticalWarning, r.PercentUsed, r.Spare, r.SpareThreshold = n.CriticalWarning, n.PercentUsed, n.Spare, n.SpareThreshold
		r.MediaErrors, r.ErrorLog, r.UnsafeShutdowns = n.MediaErrors, n.ErrorLog, n.Unsafe
		// a data unit is 1000 blocks of 512 bytes (NVMe)
		r.Written, r.Read = n.UnitsWritten*512000, n.UnitsRead*512000
	}
	if x.ATA != nil {
		r.ATA = map[int]int64{}
		for _, a := range x.ATA.Table {
			switch a.ID {
			case ATAReallocated, ATAUncorrectable, ATAPending, ATAOffline:
				r.ATA[a.ID] = a.Raw.Value
			}
		}
	}
	return r, nil
}

// Problems says what the numbers mean.
func (r *Report) Problems() []Problem {
	var out []Problem
	add := func(serious bool, format string, a ...any) {
		out = append(out, Problem{serious, fmt.Sprintf(format, a...), format, a})
	}
	if r.Passed != nil && !*r.Passed {
		add(true, "the drive reports itself FAILING: copy what matters off it now")
	}
	// smartctl's exit status bits (smartctl(8))
	if r.ExitStatus&(1<<4) != 0 {
		add(true, "an attribute is at or below its failure threshold")
	}
	if r.ExitStatus&(1<<5) != 0 {
		add(false, "an attribute was at or below its threshold in the past")
	}
	if r.ExitStatus&(1<<7) != 0 {
		add(true, "the self-test log has errors")
	}
	if r.NVMe {
		for bit, s := range []string{"critical warning: spare space is below its threshold", "critical warning: the temperature is or was out of range",
			"critical warning: reliability is degraded by media or internal errors", "critical warning: the drive is read-only", "critical warning: the volatile memory backup failed"} {
			if r.CriticalWarning&(1<<bit) != 0 {
				add(true, "%s", s)
				out[len(out)-1].Format = s
			}
		}
		switch {
		case r.PercentUsed >= 100:
			add(true, "its rated life is used up (%d%%)", r.PercentUsed)
		case r.PercentUsed >= 90:
			add(false, "%d%% of its rated life is used", r.PercentUsed)
		}
		if r.SpareThreshold > 0 && r.Spare <= r.SpareThreshold {
			add(true, "spare space %d%%, at its threshold of %d%%", r.Spare, r.SpareThreshold)
		}
		if r.MediaErrors > 0 {
			add(true, "%d media errors: data could not be read or written correctly", r.MediaErrors)
		}
	}
	// an ATA disk counts its bad sectors long before it calls itself
	// failing, which it may never do
	if n := r.ATA[ATAPending]; n > 0 {
		add(true, "%d sectors could not be read and wait to be replaced: copy what matters off it", n)
	}
	if n := r.ATA[ATAOffline]; n > 0 {
		add(true, "%d sectors could not be read in the drive's own scan", n)
	}
	if n := r.ATA[ATAReallocated]; n > 0 {
		add(false, "%d bad sectors were replaced by spares: keep a backup and watch whether the number grows", n)
	}
	if n := r.ATA[ATAUncorrectable]; n > 0 {
		add(false, "%d read errors the drive could not correct", n)
	}
	if r.TempLimit > 0 && r.Temp >= r.TempLimit {
		add(false, "%d °C, at or above its limit of %d °C", r.Temp, r.TempLimit)
	}
	return out
}

// Device is a disk smartctl can see.
type Device struct{ Name, Type, Protocol string }

// Bin is smartctl on PATH, or "".
func Bin() string {
	p, _ := exec.LookPath("smartctl")
	return p
}

// Scan lists the disks (no administrator needed).
func Scan(ctx context.Context, bin string) ([]Device, error) {
	c := exec.CommandContext(ctx, bin, "--scan", "--json")
	platform.HideWindow(c)
	out, err := c.Output()
	if err != nil && len(out) == 0 {
		return nil, err
	}
	var x struct {
		Devices []struct {
			Name     string `json:"name"`
			Type     string `json:"type"`
			Protocol string `json:"protocol"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(out, &x); err != nil {
		return nil, err
	}
	var ds []Device
	for _, d := range x.Devices {
		ds = append(ds, Device{d.Name, d.Type, d.Protocol})
	}
	return ds, nil
}

// ErrNeedsAdmin is a disk that only an administrator may read.
var ErrNeedsAdmin = errors.New("reading a disk's health needs an administrator")

// Read runs smartctl on a device; with admin through pkexec (the system
// asks for the password in its own window).
func Read(ctx context.Context, bin, dev string, admin bool) (*Report, error) {
	args := []string{"--json", "-a", dev}
	name := bin
	if admin {
		pk, err := exec.LookPath("pkexec")
		if err != nil {
			return nil, errors.New("pkexec is not here: run smartctl --json -a with sudo and open the saved file")
		}
		name, args = pk, append([]string{bin}, args...)
	}
	c := exec.CommandContext(ctx, name, args...)
	platform.HideWindow(c)
	out, err := c.Output()
	if len(out) == 0 {
		if err == nil {
			err = errors.New("smartctl said nothing")
		}
		return nil, err
	}
	r, perr := Parse(out)
	if perr != nil {
		return nil, perr
	}
	// bit 1: the device could not be opened
	if r.ExitStatus&2 != 0 {
		for _, m := range r.Messages {
			if strings.Contains(m, "Permission denied") {
				return nil, ErrNeedsAdmin
			}
		}
		return nil, errors.New(strings.Join(r.Messages, "; "))
	}
	return r, nil
}
