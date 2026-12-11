package services

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

// On Windows the services are the Service Control Manager's: listed and
// driven through its API, as any user. Starting and stopping most of
// them needs an administrator: then Windows asks (UAC) and an elevated
// PowerShell does it. The event log stands in for the journal.

const native = true

func findNative(user bool) (Manager, bool) {
	if user { // per-user services are listed with the others
		return Manager{}, false
	}
	return Manager{scm: true}, true
}

func openSCM() (windows.Handle, error) {
	return windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_ENUMERATE_SERVICE)
}

// winConfig is what the list shows of a service's configuration; it
// changes rarely, so it is read again only now and then.
type winConfig struct {
	start   string // enabled, manual, disabled, boot, system
	display string
	read    time.Time
}

var (
	cfgMu    sync.Mutex
	cfgCache = map[string]winConfig{}
)

func startTypeName(t uint32) string {
	switch t {
	case windows.SERVICE_AUTO_START:
		return "enabled"
	case windows.SERVICE_DEMAND_START:
		return "manual"
	case windows.SERVICE_DISABLED:
		return "disabled"
	case windows.SERVICE_BOOT_START:
		return "boot"
	case windows.SERVICE_SYSTEM_START:
		return "system"
	}
	return ""
}

func stateNames(st uint32) (active, sub string) {
	switch st {
	case windows.SERVICE_RUNNING:
		return "active", "running"
	case windows.SERVICE_START_PENDING:
		return "activating", "start pending"
	case windows.SERVICE_CONTINUE_PENDING:
		return "activating", "continue pending"
	case windows.SERVICE_STOP_PENDING:
		return "deactivating", "stop pending"
	case windows.SERVICE_PAUSE_PENDING:
		return "deactivating", "pause pending"
	case windows.SERVICE_PAUSED:
		return "active", "paused"
	}
	return "inactive", "stopped"
}

// failed tells a service that stopped on an error from one never started
// or stopped as asked.
func failed(s windows.SERVICE_STATUS_PROCESS) bool {
	if s.CurrentState != windows.SERVICE_STOPPED {
		return false
	}
	switch s.Win32ExitCode {
	case 0, uint32(windows.ERROR_SERVICE_NEVER_STARTED):
		return false
	case uint32(windows.ERROR_SERVICE_SPECIFIC_ERROR):
		return s.ServiceSpecificExitCode != 0
	}
	return true
}

func config(scm windows.Handle, name string) winConfig {
	cfgMu.Lock()
	c, ok := cfgCache[name]
	cfgMu.Unlock()
	if ok && time.Since(c.read) < 30*time.Second {
		return c
	}
	c = winConfig{read: time.Now()}
	p, _ := windows.UTF16PtrFromString(name)
	h, err := windows.OpenService(scm, p, windows.SERVICE_QUERY_CONFIG)
	if err == nil {
		s := &mgr.Service{Name: name, Handle: h}
		if cf, err := queryConfig(h); err == nil {
			c.start = startTypeName(cf.StartType)
			c.display = windows.UTF16PtrToString(cf.DisplayName)
		}
		s.Close()
	}
	cfgMu.Lock()
	cfgCache[name] = c
	cfgMu.Unlock()
	return c
}

// queryConfig is QueryServiceConfig alone (mgr.Service.Config also reads
// the description and more, three calls more for each service).
func queryConfig(h windows.Handle) (*windows.QUERY_SERVICE_CONFIG, error) {
	n := uint32(1024)
	for {
		b := make([]byte, n)
		p := (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&b[0]))
		err := windows.QueryServiceConfig(h, p, n, &n)
		if err == nil {
			return p, nil
		}
		if err != windows.ERROR_INSUFFICIENT_BUFFER || n <= uint32(len(b)) {
			return nil, err
		}
	}
}

func forget(name string) {
	cfgMu.Lock()
	delete(cfgCache, name)
	cfgMu.Unlock()
}

func listNative(ctx context.Context) ([]Service, error) {
	scm, err := openSCM()
	if err != nil {
		return nil, fmt.Errorf("Service Control Manager: %v", err)
	}
	defer windows.CloseServiceHandle(scm)
	var buf []byte
	var need, count, resume uint32
	var out []Service
	for {
		var p *byte
		if len(buf) > 0 {
			p = &buf[0]
		}
		err := windows.EnumServicesStatusEx(scm, windows.SC_ENUM_PROCESS_INFO, windows.SERVICE_WIN32, windows.SERVICE_STATE_ALL,
			p, uint32(len(buf)), &need, &count, &resume, nil)
		if err != nil && err != windows.ERROR_MORE_DATA {
			return nil, err
		}
		if count > 0 {
			all := unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&buf[0])), count)
			for _, e := range all {
				name := windows.UTF16PtrToString(e.ServiceName)
				st := e.ServiceStatusProcess
				s := Service{Unit: name, Description: windows.UTF16PtrToString(e.DisplayName), Load: "loaded"}
				s.Active, s.Sub = stateNames(st.CurrentState)
				if failed(st) {
					s.Active, s.Sub = "failed", fmt.Sprintf("exit %d", st.Win32ExitCode)
					if st.Win32ExitCode == uint32(windows.ERROR_SERVICE_SPECIFIC_ERROR) {
						s.Sub = fmt.Sprintf("exit %d", st.ServiceSpecificExitCode)
					}
				}
				s.Enabled = config(scm, name).start
				out = append(out, s)
			}
		}
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		buf = make([]byte, max(int(need), 2*len(buf), 64<<10))
		count = 0
	}
	rank := func(s Service) int {
		switch {
		case s.Active == "failed":
			return 0
		case s.Running():
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		if ri, rj := rank(out[i]), rank(out[j]); ri != rj {
			return ri < rj
		}
		return strings.ToLower(out[i].Unit) < strings.ToLower(out[j].Unit)
	})
	return out, nil
}

func openService(name string, access uint32) (windows.Handle, windows.Handle, error) {
	scm, err := openSCM()
	if err != nil {
		return 0, 0, err
	}
	p, _ := windows.UTF16PtrFromString(name)
	h, err := windows.OpenService(scm, p, access)
	if err != nil {
		windows.CloseServiceHandle(scm)
		return 0, 0, err
	}
	return scm, h, nil
}

func status(h windows.Handle) (windows.SERVICE_STATUS_PROCESS, error) {
	var st windows.SERVICE_STATUS_PROCESS
	var n uint32
	err := windows.QueryServiceStatusEx(h, windows.SC_STATUS_PROCESS_INFO, (*byte)(unsafe.Pointer(&st)), uint32(unsafe.Sizeof(st)), &n)
	return st, err
}

// waitState waits until the service is in state want (or ctx ends).
func waitState(ctx context.Context, h windows.Handle, want uint32) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		st, err := status(h)
		if err != nil {
			return err
		}
		if st.CurrentState == want {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("the service did not answer in 30 s")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// doDirect runs verb through the API; ERROR_ACCESS_DENIED when it needs an
// administrator.
func doDirect(ctx context.Context, verb, name string) error {
	access := uint32(windows.SERVICE_QUERY_STATUS)
	switch verb {
	case "start":
		access |= windows.SERVICE_START
	case "stop":
		access |= windows.SERVICE_STOP
	case "restart":
		access |= windows.SERVICE_START | windows.SERVICE_STOP
	case "enable", "disable":
		access |= windows.SERVICE_CHANGE_CONFIG
	}
	scm, h, err := openService(name, access)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(scm)
	defer windows.CloseServiceHandle(h)
	stop := func() error {
		var st windows.SERVICE_STATUS
		if err := windows.ControlService(h, windows.SERVICE_CONTROL_STOP, &st); err != nil && err != windows.ERROR_SERVICE_NOT_ACTIVE {
			return err
		}
		return waitState(ctx, h, windows.SERVICE_STOPPED)
	}
	start := func() error {
		if err := windows.StartService(h, 0, nil); err != nil && err != windows.ERROR_SERVICE_ALREADY_RUNNING {
			return err
		}
		return nil
	}
	switch verb {
	case "start":
		return start()
	case "stop":
		return stop()
	case "restart":
		if err := stop(); err != nil {
			return err
		}
		return start()
	case "enable", "disable":
		t := uint32(windows.SERVICE_AUTO_START)
		if verb == "disable" {
			t = windows.SERVICE_DEMAND_START
		}
		return windows.ChangeServiceConfig(h, windows.SERVICE_NO_CHANGE, t, windows.SERVICE_NO_CHANGE, nil, nil, nil, nil, nil, nil, nil)
	}
	return errors.New("unknown service action " + verb)
}

// psQuote is s as a PowerShell single-quoted string.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func encode(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// elevated runs verb in a PowerShell started as administrator: Windows
// asks the user first (UAC).
func elevated(ctx context.Context, verb, name string) error {
	n := psQuote(name)
	var do string
	switch verb {
	case "start":
		do = "Start-Service -Name " + n
	case "stop":
		do = "Stop-Service -Name " + n
	case "restart":
		do = "Restart-Service -Name " + n
	case "enable":
		do = "Set-Service -Name " + n + " -StartupType Automatic"
	case "disable":
		do = "Set-Service -Name " + n + " -StartupType Manual"
	default:
		return errors.New("unknown service action " + verb)
	}
	return Elevated(ctx, do)
}

// Elevated runs a PowerShell script in a PowerShell started as
// administrator: Windows asks the user first (UAC). The script's error, if
// any, is returned.
func Elevated(ctx context.Context, do string) error {
	errFile := filepath.Join(os.TempDir(), fmt.Sprintf("twinfm-svc-%d-%d.txt", os.Getpid(), time.Now().UnixNano()))
	defer os.Remove(errFile)
	inner := fmt.Sprintf("$ErrorActionPreference = 'Stop'; try { %s } catch { Set-Content -LiteralPath %s -Value $_.Exception.Message -Encoding UTF8; exit 1 }",
		do, psQuote(errFile))
	outer := fmt.Sprintf("$p = Start-Process powershell.exe -Verb RunAs -WindowStyle Hidden -Wait -PassThru -ArgumentList '-NoProfile','-NonInteractive','-EncodedCommand','%s'; exit $p.ExitCode",
		encode(inner))
	cmd := Manager{}.command(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encode(outer))
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if b, e := os.ReadFile(errFile); e == nil && len(strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))) > 0 {
		return errors.New(strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff")))
	}
	msg := string(out)
	if strings.Contains(msg, "canceled by the user") || strings.Contains(msg, "cancelled by the user") {
		return errors.New("not done: the administrator's permission was refused")
	}
	if i := strings.IndexAny(strings.TrimSpace(msg), "\r\n"); i > 0 {
		msg = strings.TrimSpace(msg)[:i]
	}
	if strings.TrimSpace(msg) == "" {
		msg = err.Error()
	}
	return errors.New(strings.TrimSpace(msg))
}

func doNative(ctx context.Context, verb, name string) error {
	defer forget(name)
	switch verb {
	case "reset-failed":
		return nil // Windows keeps no such state
	case "reload":
		return errors.New("Windows services have no reload: restart it")
	}
	err := doDirect(ctx, verb, name)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return elevated(ctx, verb, name)
	}
	if err != nil {
		return fmt.Errorf("%s %s: %v", verb, name, err)
	}
	return nil
}

func statusNative(ctx context.Context, name string) string {
	scm, h, err := openService(name, windows.SERVICE_QUERY_CONFIG|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return fmt.Sprintf("%s: %v\n", name, err)
	}
	defer windows.CloseServiceHandle(scm)
	s := &mgr.Service{Name: name, Handle: h}
	defer s.Close()
	var b strings.Builder
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%-14s %s\n", k+":", v)
		}
	}
	cf, cerr := s.Config()
	st, serr := status(h)
	row("Name", name)
	if cerr == nil {
		row("Display name", cf.DisplayName)
	}
	if serr == nil {
		active, sub := stateNames(st.CurrentState)
		if failed(st) {
			active = "failed"
		}
		state := active + " (" + sub + ")"
		if st.ProcessId != 0 {
			state += fmt.Sprintf(", PID %d", st.ProcessId)
		}
		row("State", state)
		if st.CurrentState == windows.SERVICE_STOPPED && st.Win32ExitCode != 0 {
			code := st.Win32ExitCode
			msg := windows.Errno(code).Error()
			if code == uint32(windows.ERROR_SERVICE_SPECIFIC_ERROR) {
				msg = fmt.Sprintf("service-specific error %d", st.ServiceSpecificExitCode)
			}
			row("Last exit", fmt.Sprintf("%d: %s", code, msg))
		}
	}
	if cerr == nil {
		start := map[string]string{"enabled": "automatic", "manual": "manual", "disabled": "disabled", "boot": "boot", "system": "system"}[startTypeName(cf.StartType)]
		if cf.DelayedAutoStart {
			start += " (delayed start)"
		}
		row("Start type", start)
		row("Account", cf.ServiceStartName)
		row("Program", cf.BinaryPathName)
		row("Depends on", strings.Join(cf.Dependencies, ", "))
		row("Description", cf.Description)
	} else {
		row("Config", cerr.Error())
	}
	return b.String()
}

// xpathLit is s as an XPath string literal, for a filter in XML.
func xpathLit(s string) string {
	q := "'"
	if strings.Contains(s, "'") {
		q = `"`
		s = strings.ReplaceAll(s, `"`, "")
	}
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return q + r.Replace(s) + q
}

// eventScript prints the event log lines about the service: the Service
// Control Manager's (started, stopped, crashed) and those the service
// writes itself; then, following, the new ones every 2 s.
func eventScript(name string, lines int, follow bool) string {
	display := name
	if scm, err := openSCM(); err == nil {
		display = config(scm, name).display
		windows.CloseServiceHandle(scm)
		if display == "" {
			display = name
		}
	}
	n, d := xpathLit(name), xpathLit(display)
	query := fmt.Sprintf(`<QueryList><Query Id="0">`+
		`<Select Path="System">*[System[Provider[@Name='Service Control Manager']%%SINCE%%] and EventData[Data=%s or Data=%s]]</Select>`+
		`<Select Path="Application">*[System[(Provider[@Name=%s] or Provider[@Name=%s])%%SINCE%%]]</Select>`+
		`</Query></QueryList>`, d, n, n, d)
	f := "$false"
	if follow {
		f = "$true"
	}
	return `[Console]::OutputEncoding = [Text.Encoding]::UTF8
$ErrorActionPreference = 'SilentlyContinue'
$q = ` + psQuote(query) + `
function Line($e) {
  $m = ($e.Message -replace '\s*[\r\n]+\s*', ' ').Trim()
  if (-not $m) { $m = '(event ' + $e.Id + ', no text)' }
  $l = switch ($e.Level) { 1 {'CRITICAL'} 2 {'ERROR'} 3 {'WARNING'} 5 {'DEBUG'} default {'INFO'} }
  '{0} {1} {2}[{3}]: {4}' -f $e.TimeCreated.ToString('yyyy-MM-ddTHH:mm:ss'), $l, $e.ProviderName, $e.Id, $m
}
$seen = @{}
$ev = @(Get-WinEvent -FilterXml ($q -replace '%SINCE%', '') -MaxEvents ` + fmt.Sprint(max(1, lines)) + ` | Sort-Object TimeCreated, RecordId)
if ($ev.Count -eq 0) { '-- no events about this service in the System and Application logs --' }
foreach ($e in $ev) { $seen[$e.LogName + $e.RecordId] = 1; Line $e }
if (-not ` + f + `) { exit 0 }
$since = (Get-Date).ToUniversalTime().AddSeconds(-5)
while ($true) {
  Start-Sleep -Seconds 2
  $t = $since.ToString('yyyy-MM-ddTHH:mm:ss.fffZ')
  $now = (Get-Date).ToUniversalTime().AddSeconds(-5)
  $new = @(Get-WinEvent -FilterXml ($q -replace '%SINCE%', " and TimeCreated[@SystemTime&gt;='$t']") | Sort-Object TimeCreated, RecordId)
  foreach ($e in $new) { $k = $e.LogName + $e.RecordId; if (-not $seen[$k]) { $seen[$k] = 1; Line $e } }
  $since = $now
}
`
}

func eventArgs(name string, lines int, follow bool) []string {
	return []string{"-NoProfile", "-NonInteractive", "-EncodedCommand", encode(eventScript(name, lines, follow))}
}
