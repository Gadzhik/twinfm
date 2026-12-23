package smart

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// The fixture has the shape of a real smartctl 7.5 NVMe report; its
// serial number and figures are made up.
func TestParseFailing(t *testing.T) {
	data, _ := os.ReadFile("testdata/nvme-failing.json")
	r, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if r.Model != "Example NVMe 1TB" || r.Serial != "TEST0000000001" || r.Protocol != "NVMe" || !r.NVMe || r.Passed == nil || *r.Passed ||
		r.PercentUsed != 93 || r.Spare != 9 || r.MediaErrors != 2 || r.PowerHours != 12345 || r.Written != 512000000000 || r.Temp != 81 || r.TempLimit != 80 {
		t.Fatalf("%+v", r)
	}
	var serious, all []string
	for _, p := range r.Problems() {
		all = append(all, p.Text)
		if p.Serious {
			serious = append(serious, p.Text)
		}
	}
	want := []string{"the drive reports itself FAILING: copy what matters off it now", "critical warning: spare space is below its threshold",
		"spare space 9%, at its threshold of 10%", "2 media errors: data could not be read or written correctly"}
	if strings.Join(serious, "|") != strings.Join(want, "|") {
		t.Errorf("serious:\n%q", serious)
	}
	if !strings.Contains(strings.Join(all, "|"), "93% of its rated life is used") || !strings.Contains(strings.Join(all, "|"), "81 °C, at or above its limit of 80 °C") {
		t.Errorf("%q", all)
	}
}

func TestParseHealthy(t *testing.T) {
	data, _ := os.ReadFile("testdata/nvme-failing.json")
	s := string(data)
	for a, b := range map[string]string{`"passed": false`: `"passed": true`, `"critical_warning": 1`: `"critical_warning": 0`, `"available_spare": 9`: `"available_spare": 100`,
		`"percentage_used": 93`: `"percentage_used": 4`, `"media_errors": 2`: `"media_errors": 0`, `"current": 81`: `"current": 40`, `"exit_status": 8`: `"exit_status": 0`} {
		if !strings.Contains(s, a) {
			t.Fatalf("fixture has no %s", a)
		}
		s = strings.Replace(s, a, b, 1)
	}
	r, err := Parse([]byte(s))
	if err != nil || len(r.Problems()) != 0 {
		t.Errorf("%+v %v", r.Problems(), err)
	}
	if _, err := Parse([]byte(`{"a": 1}`)); !errors.Is(err, ErrNotSmartctl) {
		t.Errorf("%v", err)
	}
}

// A SATA disk that calls itself healthy but has sectors it cannot read.
func TestParseATA(t *testing.T) {
	data, err := os.ReadFile("testdata/ata-pending.json")
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range r.Problems() {
		got = append(got, fmt.Sprintf("%v %s", p.Serious, p.Text))
	}
	want := []string{
		"true 8 sectors could not be read and wait to be replaced: copy what matters off it",
		"true 8 sectors could not be read in the drive's own scan",
		"false 24 bad sectors were replaced by spares: keep a backup and watch whether the number grows",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%q", got)
	}
	// the same disk with no bad sectors
	s := string(data)
	for _, a := range []string{`"value": 24, "string": "24"`, `"value": 8, "string": "8"`, `"value": 8, "string": "8"`} {
		s = strings.Replace(s, a, `"value": 0, "string": "0"`, 1)
	}
	if r, _ := Parse([]byte(s)); len(r.Problems()) != 0 || r.ATA[ATAReallocated] != 0 || len(r.ATA) != 4 {
		t.Errorf("%+v %v", r.Problems(), r.ATA)
	}
}

// What smartctl answers a user without the right to open the disk.
func TestPermissionDenied(t *testing.T) {
	r, err := Parse([]byte(`{"json_format_version":[1,0],"smartctl":{"exit_status":2,"messages":[{"string":"Smartctl open device: /dev/nvme0n1 failed: Permission denied","severity":"error"}]}}`))
	if err != nil || r.ExitStatus != 2 || r.Messages[0] == "" {
		t.Fatalf("%+v %v", r, err)
	}
}
