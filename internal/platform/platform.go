// Package platform contains OS-specific helpers.
package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Within tells whether path p is dir or under it. Names on Windows and
// macOS are the same in any case: c:\users\me\x is within C:\Users\me.
func Within(p, dir string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		p, dir = strings.ToLower(p), strings.ToLower(dir)
	}
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// OpenDefault opens a file with the system's default application.
func OpenDefault(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	case "darwin":
		cmd = exec.Command("open", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	return cmd.Start()
}

// OpenTerminal opens a terminal emulator in dir.
func OpenTerminal(dir string) error {
	if runtime.GOOS == "windows" {
		if p, err := exec.LookPath("wt.exe"); err == nil {
			return exec.Command(p, "-d", dir).Start()
		}
		cmd := exec.Command("cmd", "/c", "start", "cmd.exe")
		cmd.Dir = dir
		return cmd.Start()
	}
	candidates := []string{}
	if t := os.Getenv("TERMINAL"); t != "" {
		candidates = append(candidates, t)
	}
	candidates = append(candidates, "xdg-terminal-exec", "alacritty", "ghostty", "kitty", "foot",
		"wezterm", "gnome-terminal", "konsole", "xfce4-terminal", "xterm")
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			cmd := exec.Command(p)
			cmd.Dir = dir
			return cmd.Start()
		}
	}
	return fmt.Errorf("no terminal emulator found (set $TERMINAL)")
}

// OpenEditor opens a file in an external editor ($VISUAL/$EDITOR or default app).
func OpenEditor(path string) error {
	return OpenDefault(path)
}

// RunShell runs a command line in dir, detached, in the system shell.
// ShellCommand is cmdline for the system's shell in dir; when ctx ends,
// it and every process it started are stopped.
func ShellCommand(ctx context.Context, dir, cmdline string) *exec.Cmd {
	c := shellCommand(cmdline)
	cmd := exec.CommandContext(ctx, c.Path, c.Args[1:]...)
	if c.SysProcAttr != nil {
		cmd.SysProcAttr = c.SysProcAttr
	}
	shellGroup(cmd)
	cmd.Dir = dir
	cmd.WaitDelay = 3 * time.Second // then the pipes are closed anyway
	return cmd
}

func RunShell(dir, cmdline string) (string, error) {
	cmd := shellCommand(cmdline)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return decodeOutput(out), err
}

// Trash moves a local file or directory to the system trash
// (the Recycle Bin on Windows, the freedesktop.org trash elsewhere).
func Trash(path string) error {
	_, err := trash(path)
	return err
}

// Trashed tells where a file went in the trash, so that it can be brought
// back: File is the file (or folder) in the trash, Info the note beside it
// (a .trashinfo; on Windows the $I file of the Recycle Bin). File is ""
// when it could not be found there.
type Trashed struct {
	Original, File, Info string
}

// TrashItem is Trash telling where the file went.
func TrashItem(path string) (Trashed, error) { return trash(path) }

var (
	// ErrRestoreExists: something is at the file's old place again.
	ErrRestoreExists = errors.New("something is at its old place again")
	// ErrNotInTrash: it is no longer in the trash (emptied, restored).
	ErrNotInTrash = errors.New("it is no longer in the trash")
)

// RenameNoReplace renames a file or folder, never over one that exists
// (os.Rename replaces a file there): ErrRestoreExists then.
func RenameNoReplace(from, to string) error { return renameNoReplace(from, to) }

// renameChecked is the fallback: looked at, then renamed
func renameChecked(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return ErrRestoreExists
	}
	return os.Rename(from, to)
}

// Untrash puts a trashed file back at its old place, never over another
// file, and removes its note from the trash.
func Untrash(t Trashed) error {
	if t.File == "" {
		return ErrNotInTrash
	}
	if _, err := os.Lstat(t.Original); err == nil {
		return ErrRestoreExists
	}
	if _, err := os.Lstat(t.File); err != nil {
		return ErrNotInTrash
	}
	if err := os.MkdirAll(filepath.Dir(t.Original), 0o755); err != nil {
		return err
	}
	if err := RenameNoReplace(t.File, t.Original); err != nil {
		return err
	}
	if t.Info != "" {
		os.Remove(t.Info)
	}
	return nil
}

// RegisterAppID gives Windows the program's name and icon (a PNG file)
// for the AppUserModelID its notifications are sent with, in the user's
// part of the registry: without it a notification is headed by the bare
// id. Elsewhere it does nothing.
func RegisterAppID(id, name, icon string) error { return registerAppID(id, name, icon) }

// SetHidden sets or clears the Windows "hidden" attribute of a file
// (errors.ErrUnsupported elsewhere: there a dot in front of the name hides).
func SetHidden(path string, hidden bool) error { return setHidden(path, hidden) }

// otherDeviceOf and systemMountOf are otherDevice and systemMount; tests
// change them.
var (
	otherDeviceOf = otherDevice
	systemMountOf = systemMount
)

// ErrNoTrash: the file is on a drive the desktop keeps no trash on (a
// system folder such as /tmp); it was left where it is.
var ErrNoTrash = errors.New("there is no trash on this drive")

// NoTrash tells whether a local file cannot go to the trash because its
// drive keeps none, and names the drive's top folder. Linux: like the
// desktop, GLib refuses on system mounts such as /tmp. Windows has no
// Recycle Bin on USB sticks, memory cards and network folders, and there
// SHFileOperation would delete for good without a word.
func NoTrash(path string) (string, bool) {
	abs, _ := filepath.Abs(path)
	if runtime.GOOS == "windows" {
		return noRecycleBin(abs)
	}
	if top, ok := otherDeviceOf(abs, trashData()); ok && systemMountOf(top) {
		return top, true
	}
	return "", false
}

// trashData is the folder that holds the home trash.
func trashData() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "share")
}

func trashFreedesktop(path string) error {
	_, err := trashFreedesktopItem(path)
	return err
}

// trashFreedesktopItem is trashFreedesktop telling where the file went.
func trashFreedesktopItem(path string) (Trashed, error) {
	data := trashData()
	trash := filepath.Join(data, "Trash")
	abs, _ := filepath.Abs(path)
	// a file on another drive goes to that drive's trash: renaming it into
	// the home trash would copy it, and the desktop looks there for it
	// (the freedesktop.org trash specification)
	shown := abs // Path= in the .trashinfo: relative to the drive's top folder there
	if top, ok := otherDeviceOf(abs, data); ok {
		if systemMountOf(top) {
			// a trash the desktop does not show would only hide the file
			return Trashed{}, fmt.Errorf("%w (%s)", ErrNoTrash, top)
		}
		t, err := topTrash(top)
		if err != nil {
			return Trashed{}, fmt.Errorf("this drive (%s) has no trash we may use: %w", top, err)
		}
		trash = t
		if rel, err := filepath.Rel(top, abs); err == nil {
			shown = rel
		}
	}
	files, info := filepath.Join(trash, "files"), filepath.Join(trash, "info")
	if err := os.MkdirAll(files, 0o700); err != nil {
		return Trashed{}, err
	}
	if err := os.MkdirAll(info, 0o700); err != nil {
		return Trashed{}, err
	}
	base := filepath.Base(abs)
	name := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(filepath.Join(files, name)); os.IsNotExist(err) {
			if _, err := os.Lstat(filepath.Join(info, name+".trashinfo")); os.IsNotExist(err) {
				break
			}
		}
		ext := filepath.Ext(base)
		name = fmt.Sprintf("%s.%d%s", strings.TrimSuffix(base, ext), i, ext)
	}
	infoText := fmt.Sprintf("[Trash Info]\nPath=%s\nDeletionDate=%s\n",
		urlEscapePath(shown), time.Now().Format("2006-01-02T15:04:05"))
	infoPath := filepath.Join(info, name+".trashinfo")
	if err := os.WriteFile(infoPath, []byte(infoText), 0o600); err != nil {
		return Trashed{}, err
	}
	if err := os.Rename(abs, filepath.Join(files, name)); err != nil {
		os.Remove(infoPath)
		return Trashed{}, fmt.Errorf("cannot move to trash (different volume?): %w", err)
	}
	return Trashed{Original: abs, File: filepath.Join(files, name), Info: infoPath}, nil
}

func urlEscapePath(p string) string {
	var b strings.Builder
	for _, c := range []byte(p) {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			strings.IndexByte("/-_.~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// HideWindow keeps a console program from flashing a window on Windows.
func HideWindow(cmd *exec.Cmd) { hideWindow(cmd) }

// DecodeOutput converts the output of a console program to UTF-8 (on
// Windows it may be in the OEM code page).
func DecodeOutput(b []byte) string { return decodeOutput(b) }

// Windows drive types (GetDriveTypeW).
const (
	driveRemovable = 2
	driveRemote    = 4
	driveCDROM     = 5
	driveRAMDisk   = 6
)

// driveTypeOf is GetDriveTypeW of a volume's root (0 off Windows); tests
// replace it.
var (
	driveTypeOf     = driveType
	recycleBinOffOf = recycleBinOff
)

// RecycleBinOff tells whether the Recycle Bin is turned off for the
// Windows drive a NoTrash answer named (always false elsewhere): the
// question then says so, not "Windows keeps none on USB sticks".
func RecycleBinOff(root string) bool {
	return runtime.GOOS == "windows" && root != "" && recycleBinOffOf(root)
}

// noRecycleBin: whether a Windows path is on a drive without a Recycle
// Bin, and that drive's root.
func noRecycleBin(abs string) (string, bool) {
	root := winVolume(abs)
	if root == "" {
		return "", false
	}
	switch driveTypeOf(root) {
	case driveRemovable, driveRemote, driveCDROM, driveRAMDisk:
		return root, true
	}
	// a drive whose Recycle Bin is turned off: "moving to the Recycle
	// Bin" deletes there for good
	if recycleBinOffOf(root) {
		return root, true
	}
	return "", false
}

// winVolume is the root of a Windows path: `C:\`, `\\server\share\` for
// a network folder ("\\?\" long forms included), "" if it has none.
func winVolume(p string) string {
	p = strings.ReplaceAll(p, "/", `\`)
	switch {
	case strings.HasPrefix(p, `\\?\UNC\`):
		p = `\\` + p[len(`\\?\UNC\`):]
	case strings.HasPrefix(p, `\\?\`), strings.HasPrefix(p, `\\.\`):
		p = p[4:]
	}
	if len(p) >= 2 && p[1] == ':' && (p[0]|0x20 >= 'a' && p[0]|0x20 <= 'z') {
		return strings.ToUpper(p[:1]) + `:\`
	}
	if strings.HasPrefix(p, `\\`) {
		parts := strings.SplitN(p[2:], `\`, 3)
		if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
			return `\\` + parts[0] + `\` + parts[1] + `\`
		}
	}
	return ""
}
