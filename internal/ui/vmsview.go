package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/containers"
	"twinfm/internal/vfs"
	"twinfm/internal/vms"
)

// vmView lists virtual machines and WSL distributions in a panel. Letters
// typed filter the list; the actions are on Ctrl keys.
type vmView struct {
	a       *App
	frame   *docFrame
	list    *docList
	filterL *widget.Label
	body    *fyne.Container
	status  *widget.Label
	all     []vms.VM
	items   []vms.VM
	hyperV  []vms.VM // listed as administrator (Ctrl+H)
	errs    map[string]error
	filter  string
	cur     int
	busy    string
	ctx     context.Context
	cancel  context.CancelFunc
	// stopAsked: when a clean shutdown was asked of each machine (Key);
	// Ctrl+S on one still running then offers to turn it off at once
	stopAsked map[string]time.Time
	note      viewNote
}

func (v *vmView) showNote(s string) { v.note.set(s); v.updateStatus() }

// vmList is what the view lists; tests replace it.
var vmList = vms.List

// vmConfirm asks before stopping a machine (tests answer at once).
var vmConfirm = func(win fyne.Window, title, msg, okText string, cb func(bool)) { confirm(win, title, msg, okText, cb) }

func (a *App) openVMs() { a.showVMs() }

func (a *App) showVMs() *vmView {
	v := &vmView{a: a}
	v.ctx, v.cancel = context.WithCancel(context.Background())
	fr := newDocFrame(a)
	fr.owner = v
	fr.title = tr("Virtual machines")
	v.frame = fr
	fr.onClosed = v.cancel
	btn := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, func() { fn(); fr.focus() })
		b.Importance = widget.LowImportance
		return b
	}
	header, title := docHeader("",
		btn("", theme.MediaPlayIcon(), v.startStop),
		btn("", theme.ComputerIcon(), v.connect),
		btn("", theme.FolderOpenIcon(), v.files),
		btn(aiName, theme.QuestionIcon(), v.askAI),
		btn("", theme.ViewFullScreenIcon(), fr.toggleMaximize),
		btn("", theme.CancelIcon(), fr.Close))
	if runtime.GOOS == "windows" {
		title.SetText(tr("Virtual machines and WSL"))
	} else {
		title.SetText(tr("Virtual machines"))
	}
	v.list = newDocList(fr, func() int { return len(v.items) },
		func() fyne.CanvasObject {
			dot := widget.NewLabel("●")
			name := widget.NewLabel("")
			name.TextStyle.Bold = true
			name.Truncation = fyne.TextTruncateEllipsis
			kind := widget.NewLabel("")
			state := widget.NewLabel("")
			info := widget.NewLabel("")
			info.Truncation = fyne.TextTruncateEllipsis
			info.Importance = widget.LowImportance
			return container.NewBorder(nil, nil, dot, nil,
				container.NewGridWithColumns(2, name, container.NewGridWithColumns(3, kind, state, info)))
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i >= len(v.items) {
				return
			}
			m := v.items[i]
			b := o.(*fyne.Container)
			grid := b.Objects[0].(*fyne.Container)
			right := grid.Objects[1].(*fyne.Container)
			dot := b.Objects[1].(*widget.Label)
			if m.Running() {
				dot.Importance = widget.SuccessImportance
			} else {
				dot.Importance = widget.LowImportance
			}
			dot.Refresh()
			name := m.Name
			if m.Default {
				name += "  " + tr("(default)")
			}
			grid.Objects[0].(*widget.Label).SetText(name)
			right.Objects[0].(*widget.Label).SetText(m.Kind)
			right.Objects[1].(*widget.Label).SetText(vmStateText(m.State))
			right.Objects[2].(*widget.Label).SetText(vmInfoText(m.Info))
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.cur = i; v.updateStatus(); fr.focusAfterTap(v.list) }
	v.filterL = widget.NewLabel("")
	v.filterL.Hide()
	v.status = widget.NewLabel("")
	v.status.Wrapping = fyne.TextWrapWord
	v.body = container.NewBorder(container.NewVBox(header, v.filterL), v.status, nil, nil, v.list)
	fr.SetContent(v.body)
	fr.onKey = v.key
	fr.onRune = func(r rune) {
		if r == ' ' && v.filter == "" {
			return
		}
		v.setFilter(v.filter + string(r))
	}
	fr.shortcuts["Ctrl+S"] = v.startStop
	fr.shortcuts["Ctrl+P"] = v.save
	fr.shortcuts["Ctrl+O"] = v.files
	fr.shortcuts["Ctrl+H"] = v.hyperVAdmin
	fr.shortcuts["Ctrl+I"] = v.askAI
	a.activePanel().other().openDoc(fr)
	fr.focus()
	v.updateStatus()
	go v.poll()
	return v
}

func (v *vmView) key(ev *fyne.KeyEvent) {
	move := func(to int) {
		if len(v.items) > 0 {
			v.list.Select(max(0, min(to, len(v.items)-1)))
		}
	}
	switch ev.Name {
	case fyne.KeyUp:
		move(v.cur - 1)
	case fyne.KeyDown:
		move(v.cur + 1)
	case fyne.KeyHome:
		move(0)
	case fyne.KeyEnd:
		move(len(v.items) - 1)
	case fyne.KeyReturn, fyne.KeyEnter:
		v.connect()
	case fyne.KeyBackspace:
		if r := []rune(v.filter); len(r) > 0 {
			v.setFilter(string(r[:len(r)-1]))
		}
	case fyne.KeyEscape:
		if v.filter != "" {
			v.setFilter("")
			return
		}
		v.frame.Close()
	case fyne.KeyF10:
		v.frame.Close()
	}
}

func (v *vmView) setFilter(f string) {
	v.filter = f
	if f == "" {
		v.filterL.Hide()
	} else {
		v.filterL.SetText(tr("Filter: ") + f + "   " + tr("(Esc clears)"))
		v.filterL.Show()
	}
	v.body.Refresh()
	v.apply()
}

func (v *vmView) apply() {
	key := ""
	if m, ok := v.current(); ok {
		key = m.Key()
	}
	f := strings.ToLower(v.filter)
	v.items = v.items[:0:0]
	for _, m := range v.all {
		if f == "" || strings.Contains(strings.ToLower(m.Name+" "+m.Kind+" "+m.State+" "+vmStateText(m.State)), f) {
			v.items = append(v.items, m)
		}
	}
	v.cur = min(v.cur, max(0, len(v.items)-1))
	for i, m := range v.items {
		if m.Key() == key {
			v.cur = i
		}
	}
	v.list.Refresh()
	if len(v.items) > 0 {
		v.list.Select(v.cur)
	} else {
		v.list.UnselectAll()
	}
	v.updateStatus()
}

func (v *vmView) poll() {
	for {
		v.load()
		select {
		case <-v.ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (v *vmView) load() {
	ctx, cancel := context.WithTimeout(v.ctx, 30*time.Second)
	list, errs := vmList(ctx)
	cancel()
	uiDo(func() {
		if v.ctx.Err() != nil {
			return
		}
		if errs[vms.HyperV] != nil && v.hyperV != nil {
			list = append(list, v.hyperV...) // as listed by the administrator
		}
		v.all, v.errs = list, errs
		v.apply()
	})
}

func (v *vmView) current() (vms.VM, bool) {
	if v.cur < 0 || v.cur >= len(v.items) {
		return vms.VM{}, false
	}
	return v.items[v.cur], true
}

func (v *vmView) updateStatus() {
	running := 0
	for _, m := range v.all {
		if m.Running() {
			running++
		}
	}
	s := fmt.Sprintf(tr("%d machines, %d running"), len(v.all), running)
	if v.filter != "" {
		s = fmt.Sprintf(tr("%d of %d"), len(v.items), len(v.all)) + " · " + s
	}
	if v.busy != "" {
		s += "   " + v.busy
	}
	for kind, err := range v.errs {
		if kind == vms.HyperV && v.hyperV != nil {
			continue
		}
		s += "\n" + kind + ": " + vmErrText(err)
		if kind == vms.HyperV {
			s += " " + tr("(Ctrl+H lists them as administrator)")
		}
	}
	if len(v.all) == 0 && len(v.errs) == 0 {
		if runtime.GOOS == "windows" {
			s += "\n" + tr("No virtual machines found: Hyper-V, WSL, VirtualBox, Multipass, Vagrant and Podman machines are looked for.")
		} else {
			s += "\n" + tr("No virtual machines found: VirtualBox, libvirt (GNOME Boxes too), Incus, LXD, Multipass, Vagrant and Podman machines are looked for.")
		}
	}
	keys := trAI("type to filter   Enter: connect (WSL: shell in the terminal)   Ctrl+S: start / stop   Ctrl+P: save state   Ctrl+O: files   Ctrl+H: Hyper-V as administrator   Ctrl+I: ask Claude")
	if runtime.GOOS != "windows" {
		keys = trAI("type to filter   Enter: connect (a shell in the terminal for Incus, LXD, Multipass, Vagrant, Podman)   Ctrl+S: start / stop   Ctrl+P: save state   Ctrl+O: files (Incus, LXD)   Ctrl+I: ask Claude")
	}
	v.status.SetText(v.note.prefix() + s + "\n" + keys)
}

func (v *vmView) do(verb string) {
	m, ok := v.current()
	if !ok {
		return
	}
	v.busy = fmt.Sprintf(tr("%s: %s…"), m.Name, verb)
	v.updateStatus()
	go func() {
		ctx, cancel := context.WithTimeout(v.ctx, 3*time.Minute)
		err := vms.Do(ctx, m, verb)
		cancel()
		uiDo(func() {
			v.busy = ""
			if err != nil && v.ctx.Err() == nil {
				v.a.showError(errors.New(vmErrText(err)))
			}
			v.updateStatus()
		})
		v.load()
	}()
}

func (v *vmView) startStop() {
	m, ok := v.current()
	if !ok {
		return
	}
	if !m.Running() {
		v.do("start")
		return
	}
	if t, ok := v.stopAsked[m.Key()]; ok && time.Since(t) < 30*time.Minute && m.Kind != vms.WSL {
		// the guest did not hear the power button (no system, hung, or
		// it asks its user): offer to pull the plug
		vmConfirm(v.a.win, tr("Turn the machine off"), fmt.Sprintf(tr("%s did not shut down. Turn it off at once, like pulling the plug? What is not saved in it is lost."), m.Name), tr("Turn off"), func(ok bool) {
			if ok {
				delete(v.stopAsked, m.Key())
				v.do("poweroff")
			}
			v.frame.focus()
		})
		return
	}
	msg := fmt.Sprintf(tr("Shut down %s? Programs running in it are closed."), m.Name)
	if m.Kind == vms.WSL {
		msg = fmt.Sprintf(tr("Stop %s? Everything running in it, terminals included, ends at once."), m.Name)
	}
	vmConfirm(v.a.win, tr("Stop the machine"), msg, tr("Stop"), func(ok bool) {
		if ok {
			if v.stopAsked == nil {
				v.stopAsked = map[string]time.Time{}
			}
			v.stopAsked[m.Key()] = time.Now()
			v.do("stop")
			if m.Kind != vms.WSL {
				v.a.setStatusNote(fmt.Sprintf(tr("%s was asked to shut down: its system does it by itself. If it keeps running, Ctrl+S again turns it off at once."), m.Name))
			}
		}
		v.frame.focus()
	})
}

func (v *vmView) save() {
	m, ok := v.current()
	if !ok || !m.Running() {
		return
	}
	if !vms.CanSave(m.Kind) {
		v.a.setStatusNote(fmt.Sprintf(tr("%s keeps no saved state: Ctrl+S stops it"), m.Kind))
		return
	}
	v.do("save")
}

// connect opens the machine: a WSL shell in the terminal, the Hyper-V
// console, the VirtualBox window or virt-viewer.
func (v *vmView) connect() {
	m, ok := v.current()
	if !ok {
		return
	}
	switch m.Kind {
	case vms.WSL:
		home, _ := os.UserHomeDir()
		v.a.runInTerminal(home, "wsl.exe -d "+shellArg(m.Name))
	case vms.HyperV:
		v.start("vmconnect.exe", "localhost", m.Name)
	case vms.VBox:
		if m.Running() { // startvm again fails: "already locked by a session"
			v.showNote(fmt.Sprintf(tr("%s is already running: its window is open (if it was started without one, open it from VirtualBox)"), m.Name))
			return
		}
		v.do("start")
	case vms.Incus, vms.LXD:
		if !m.Running() {
			v.a.setStatusNote(fmt.Sprintf(tr("%s is not running: start it first (Ctrl+S)"), m.Name))
			return
		}
		home, _ := os.UserHomeDir()
		v.a.runInTerminal(home, vms.Bin(m.Kind)+" shell "+shellArg(m.Name))
	case vms.Multipass, vms.Vagrant, vms.PodmanM:
		if !m.Running() {
			v.a.setStatusNote(fmt.Sprintf(tr("%s is not running: start it first (Ctrl+S)"), m.Name))
			return
		}
		home, _ := os.UserHomeDir()
		v.a.runInTerminal(home, vms.ShellCommand(m, shellArg))
	case vms.Libvirt:
		uri := m.URI
		if uri == "" {
			uri = vms.LibvirtSession
		}
		if _, err := exec.LookPath("virt-viewer"); err == nil {
			v.start("virt-viewer", "-c", uri, m.Name)
		} else {
			v.start("virt-manager", "--connect", uri, "--show-domain-console", m.Name)
		}
	}
}

func (v *vmView) start(name string, args ...string) {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		v.a.showError(err)
		return
	}
	go cmd.Wait()
}

// files shows a WSL distribution's files in the panel next to the list.
func (v *vmView) files() {
	m, ok := v.current()
	if ok && vms.IsInstance(m.Kind) {
		if !m.Running() {
			v.a.setStatusNote(fmt.Sprintf(tr("%s is not running: start it first (Ctrl+S)"), m.Name))
			return
		}
		p := v.frame.panel.other()
		p.showFiles()
		p.navigate(instanceFiles(m.Kind, m.Name), "/", nil, "")
		v.a.setActive(p)
		p.focus()
		return
	}
	if !ok || m.Kind != vms.WSL {
		v.a.setStatusNote(tr("Files are shown for WSL distributions, Incus and LXD instances"))
		return
	}
	p := v.frame.panel.other()
	p.showFiles()
	p.navigate(v.a.local, `\\wsl.localhost\`+m.Name+`\`, nil, "")
	p.focus()
}

func (v *vmView) hyperVAdmin() {
	v.busy = tr("Hyper-V: waiting for the administrator's permission…")
	v.updateStatus()
	go func() {
		ctx, cancel := context.WithTimeout(v.ctx, 3*time.Minute)
		list, err := vms.ListHyperVElevated(ctx)
		cancel()
		uiDo(func() {
			v.busy = ""
			if err != nil {
				if v.ctx.Err() == nil {
					v.a.showError(err)
				}
				v.updateStatus()
				return
			}
			if list == nil {
				list = []vms.VM{}
			}
			v.hyperV = list
		})
		v.load()
	}()
}

func (v *vmView) askAI() {
	ask := v.a.showAsk(tr("Virtual machines"), vmMaterial(v.all, v.errs, vms.Looked()), tr("the list of virtual machines and WSL distributions (names and states)"))
	if m, ok := v.current(); ok {
		ask.input.SetText(fmt.Sprintf(tr("Tell me about %s: what it is, how to use it, what to look out for."), m.Name))
	}
}

// vmMaterial is the machine list for the AI: what it is, where TwinFM
// looked (so that an empty list is not taken for one nobody checked), the
// machines, and what could not be listed.
func vmMaterial(all []vms.VM, errs map[string]error, looked []string) string {
	var sb strings.Builder
	sb.WriteString("The virtual machines (and WSL distributions) TwinFM listed on this computer just now. Where it looked:\n")
	for _, l := range looked {
		sb.WriteString("- " + l + "\n")
	}
	sb.WriteString("<virtual_machines>\n")
	if len(all) == 0 {
		sb.WriteString("(none found)\n")
	}
	for _, m := range all {
		fmt.Fprintf(&sb, "kind=%s\tname=%s\tstate=%s", m.Kind, m.Name, m.State)
		if m.Info != "" {
			sb.WriteString("\t" + m.Info)
		}
		if m.URI != "" {
			sb.WriteString("\tconnection=" + m.URI)
		}
		if m.Default {
			sb.WriteString("\tdefault WSL distribution")
		}
		sb.WriteByte('\n')
	}
	for kind, err := range errs {
		fmt.Fprintf(&sb, "could not list %s: %v\n", kind, err)
	}
	sb.WriteString("</virtual_machines>\n")
	sb.WriteString("These listings were just run: do not tell the user to run them again, and do not suggest the commands of a program that is not installed.\n")
	return sb.String()
}

// shellArg quotes a name for the terminal's shell when it needs it.
func shellArg(s string) string {
	if strings.ContainsAny(s, " '\"&;|") {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return s
}

// vmStateText is a machine's state in the interface's language
// ("vmstate:Running" in the catalog; the state itself when not there).
func vmStateText(st string) string {
	if t := tr("vmstate:" + st); t != "vmstate:"+st {
		return t
	}
	return st
}

// vmErrText is err in the interface's language where it is one of vms'.
func vmErrText(err error) string {
	var parts []string
	for _, e := range unjoin(err) {
		switch {
		case errors.Is(e, vms.ErrNotInLibvirtGroup):
			parts = append(parts, tr("you are not in the libvirt group: the system's machines are listed read-only and starting or stopping them asks for the administrator's password (sudo usermod -aG libvirt $USER, then log in again, to manage them freely)"))
		case errors.Is(e, vms.ErrVBoxDriver):
			parts = append(parts, tr("VirtualBox's kernel driver is not loaded: sudo modprobe vboxdrv (it comes with the virtualbox-host-modules or virtualbox-host-dkms package; after a kernel update reboot or rebuild it)"))
		case errors.Is(e, vms.ErrVBoxKVM):
			parts = append(parts, tr("KVM holds the processor's virtualization (QEMU, libvirt, GNOME Boxes): VirtualBox cannot start a machine at the same time; stop the KVM machines and unload kvm_intel or kvm_amd (sudo modprobe -r kvm_intel), or boot with kvm.enable_virt_at_load=0"))
		case errors.Is(e, vms.ErrVBoxSaved):
			parts = append(parts, tr("the machine is saved: start it (Ctrl+S) to restore it, then stop it"))
		case errors.Is(e, vms.ErrNeedsAdmin):
			parts = append(parts, tr("machines are listed only for administrators and the Hyper-V Administrators group"))
		default:
			parts = append(parts, e.Error())
		}
	}
	return strings.Join(parts, "; ")
}

// unjoin is the errors errors.Join put together, or err alone.
func unjoin(err error) []error {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		return j.Unwrap()
	}
	return []error{err}
}

// instanceFiles is the file system of an Incus or LXD instance (tests
// replace it).
var instanceFiles = func(kind, name string) vfs.FS {
	bin, err := exec.LookPath(vms.Bin(kind))
	if err != nil {
		bin = vms.Bin(kind)
	}
	scheme := strings.ToLower(kind)
	return containers.InstanceFiles(bin, scheme, name)
}

var vmMB = regexp.MustCompile(`(\d) MB\b`)

// vmInfoText is a machine's details in the interface's units ("2048 МБ").
func vmInfoText(info string) string {
	return vmMB.ReplaceAllString(info, "$1 "+tr("MB"))
}
