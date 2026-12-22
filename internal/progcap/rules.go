package progcap

import (
	"regexp"

	"twinfm/internal/maldoc"
)

// A rule is one thing a program can do, and how it shows: functions it
// imports (C, Windows and macOS names), Go functions it holds, words in
// its text. Groups: every group must match (a combination); within a
// group one name is enough.
type rule struct {
	level maldoc.Level
	text  string
	all   [][]string       // import names, by groups
	gofn  []string         // Go function name prefixes (one is enough)
	strs  []*regexp.Regexp // words in the text (one is enough)
	// names: the import names may also be matched as words in the text
	// (for .NET programs, whose Windows calls are named in metadata)
	names bool
}

func one(names ...string) [][]string { return [][]string{names} }

func re(s string) *regexp.Regexp { return regexp.MustCompile(s) }

var rules = []rule{
	// network
	{level: maldoc.Info, text: "connects to other computers over the network",
		all:  one("connect", "getaddrinfo", "gethostbyname", "WSAConnect", "WSAStartup", "InternetOpen", "InternetConnect", "WinHttpOpen", "WinHttpConnect", "HttpOpenRequest", "curl_easy_perform", "CFSocketConnectToAddress", "nw_connection_create"),
		gofn: []string{"net.(*Dialer).DialContext", "net.Dial", "net.DialTimeout", "net/http.(*Client).do", "net/http.(*Transport).roundTrip"}, names: true},
	{level: maldoc.Info, text: "waits for connections from the network (a server)",
		all:  [][]string{{"bind"}, {"listen"}, {"accept", "accept4"}},
		gofn: []string{"net.Listen", "net.(*ListenConfig).Listen", "net/http.(*Server).Serve"}},
	{level: maldoc.Info, text: "downloads files from the internet",
		all: one("URLDownloadToFile", "URLDownloadToCacheFile", "InternetReadFile", "WinHttpReadData", "HttpSendRequest"), names: true},
	{level: maldoc.Info, text: "captures network packets",
		all: one("pcap_open_live", "pcap_loop", "pcap_next_ex", "pcap_create")},
	// processes
	{level: maldoc.Info, text: "starts other programs",
		all:  one("CreateProcess", "CreateProcessAsUser", "CreateProcessWithLogon", "ShellExecute", "WinExec", "system", "popen", "execve", "execvp", "execv", "execl", "execlp", "posix_spawn", "posix_spawnp", "NSTask"),
		gofn: []string{"os/exec.(*Cmd).Start", "os.StartProcess", "syscall.Exec", "syscall.forkExec"}, names: true},
	{level: maldoc.Info, text: "lists the running programs",
		all: one("CreateToolhelp32Snapshot", "Process32First", "EnumProcesses", "proc_listpids"), names: true},
	{level: maldoc.Warn, text: "reads or changes the memory of other programs",
		all:  one("ReadProcessMemory", "WriteProcessMemory", "NtReadVirtualMemory", "NtWriteVirtualMemory", "process_vm_readv", "process_vm_writev", "ptrace", "task_for_pid", "mach_vm_write", "vm_write"),
		gofn: []string{"syscall.PtraceAttach", "syscall.PtracePokeData", "golang.org/x/sys/unix.PtraceAttach"}, names: true},
	{level: maldoc.Bad, text: "puts code into another program and starts it there (code injection)",
		all: [][]string{{"VirtualAllocEx", "NtAllocateVirtualMemory", "VirtualAlloc2"}, {"WriteProcessMemory", "NtWriteVirtualMemory"},
			{"CreateRemoteThread", "NtCreateThreadEx", "RtlCreateUserThread", "QueueUserAPC", "NtQueueApcThread"}}, names: true},
	{level: maldoc.Bad, text: "replaces the code of a program it starts (process hollowing)",
		all: [][]string{{"NtUnmapViewOfSection", "ZwUnmapViewOfSection"}, {"WriteProcessMemory", "NtWriteVirtualMemory"}, {"SetThreadContext", "NtSetContextThread", "Wow64SetThreadContext"}}, names: true},
	{level: maldoc.Info, text: "loads libraries and finds functions while running",
		all: [][]string{{"LoadLibrary", "LdrLoadDll", "dlopen"}, {"GetProcAddress", "LdrGetProcedureAddress", "dlsym"}}},
	// input, screen, devices
	{level: maldoc.Warn, text: "hooks the keyboard or mouse of all programs",
		all: one("SetWindowsHookEx", "XRecordEnableContext", "CGEventTapCreate", "IOHIDManagerOpen"), names: true},
	{level: maldoc.Warn, text: "reads which keys are pressed, without a window of its own",
		all: one("GetAsyncKeyState", "GetKeyboardState", "XQueryKeymap", "RegisterRawInputDevices"), names: true},
	{level: maldoc.Warn, text: "reads input devices directly",
		strs: []*regexp.Regexp{re(`^/dev/input/(event|by-id|by-path)`)}},
	{level: maldoc.Warn, text: "takes pictures of the screen",
		all:  one("CGDisplayCreateImage", "CGWindowListCreateImage", "XGetImage", "xcb_get_image", "ScreenCaptureKit"),
		gofn: []string{"github.com/kbinani/screenshot."}, names: true},
	{level: maldoc.Info, text: "reads the clipboard",
		all: one("GetClipboardData", "XConvertSelection", "gtk_clipboard_wait_for_text"), names: true},
	{level: maldoc.Warn, text: "records sound or video",
		all: one("waveInOpen", "capCreateCaptureWindow", "MFEnumDeviceSources", "snd_pcm_open", "pa_simple_new", "AVCaptureDevice"), names: true},
	// starting by itself
	{level: maldoc.Warn, text: "names a place that starts programs at sign-in or boot",
		strs: []*regexp.Regexp{re(`(?i)\\(Software\\)?Microsoft\\Windows\\CurrentVersion\\(Run|RunOnce|RunServices)\b`), re(`(?i)\\Start Menu\\Programs\\Startup`),
			re(`(?i)Winlogon\\(Userinit|Shell)`), re(`^/etc/(crontab|cron\.d/|rc\.local|init\.d/)`), re(`^/var/spool/cron`), re(`^/etc/systemd/system/`), re(`/\.config/autostart/`),
			re(`/Library/Launch(Agents|Daemons)/`)}},
	{level: maldoc.Info, text: "names shell start-up files (.bashrc, .profile), which run at every sign-in",
		strs: []*regexp.Regexp{re(`(^|[/~])\.(bashrc|bash_profile|profile|zshrc)$`)}},
	{level: maldoc.Info, text: "installs or controls Windows services",
		all: one("CreateService", "OpenSCManager", "ChangeServiceConfig"), names: true},
	{level: maldoc.Info, text: "schedules tasks",
		strs: []*regexp.Regexp{re(`(?i)\bschtasks(\.exe)?\s+/create`), re(`(?i)^crontab\s+-`)}},
	{level: maldoc.Info, text: "writes the Windows registry",
		all: one("RegSetValue", "RegSetValueEx", "RegCreateKey", "RegCreateKeyEx", "NtSetValueKey"), names: true},
	// hiding, checking where it runs
	{level: maldoc.Warn, text: "checks whether a debugger watches it",
		all: one("CheckRemoteDebuggerPresent", "NtSetInformationThread"), names: true},
	{level: maldoc.Warn, text: "names virtual machines or sandboxes, as programs that hide from analysis do (security tools name them too)",
		strs: []*regexp.Regexp{re(`(?i)^(VBoxService|VBoxTray|vmtoolsd|vmwaretray|vboxguest|SbieDll\.dll|wine_get_unix_file_name|qemu-ga|prl_tools)(\.exe)?$`)}},
	{level: maldoc.Warn, text: "names /etc/ld.so.preload, which loads a library into every program",
		strs: []*regexp.Regexp{re(`^/etc/ld\.so\.preload$`)}},
	// encryption, backups
	{level: maldoc.Info, text: "encrypts data",
		all:  one("CryptEncrypt", "BCryptEncrypt", "EVP_EncryptInit_ex", "EVP_CipherInit_ex", "AES_encrypt", "CCCrypt", "gcry_cipher_encrypt", "mbedtls_aes_crypt_cbc"),
		gofn: []string{"crypto/aes.NewCipher", "crypto/cipher.NewGCM", "golang.org/x/crypto/chacha20poly1305.New"}, names: true},
	{level: maldoc.Bad, text: "names a command that deletes backups or shadow copies, as ransomware does",
		strs: []*regexp.Regexp{re(`(?i)vssadmin(\.exe)?\s+delete\s+shadows`), re(`(?i)wmic(\.exe)?\s+shadowcopy\s+delete`), re(`(?i)bcdedit(\.exe)?\s+/set\s+\{default\}\s+recoveryenabled\s+no`), re(`(?i)wbadmin(\.exe)?\s+delete\s+catalog`)}},
	// passwords
	{level: maldoc.Warn, text: "reads saved Windows passwords or decrypts data protected for the user",
		all: one("CredEnumerate", "CredRead", "LsaRetrievePrivateData", "CryptUnprotectData", "SamQueryInformationUser"), names: true},
	{level: maldoc.Warn, text: "names files where browsers keep passwords, cookies or wallets",
		strs: []*regexp.Regexp{re(`(?i)^(Login Data|logins\.json|key4\.db|wallet\.dat|Web Data|cookies\.sqlite)$`), re(`(?i)\\(Google\\Chrome|Microsoft\\Edge|BraveSoftware\\Brave-Browser)\\User Data`)}},
	{level: maldoc.Warn, text: "names the system's password file",
		strs: []*regexp.Regexp{re(`^/etc/(shadow|gshadow|master\.passwd)$`), re(`(?i)\\config\\SAM$`)}},
	{level: maldoc.Warn, text: "asks for the right to open any process (SeDebugPrivilege)",
		all: one("AdjustTokenPrivileges"), strs: []*regexp.Regexp{re(`^SeDebugPrivilege$`)}},
	{level: maldoc.Info, text: "changes the user it runs as",
		all: one("setuid", "setreuid", "setresuid", "ImpersonateLoggedOnUser", "DuplicateTokenEx"), gofn: []string{"syscall.Setuid", "syscall.Setresuid"}},
	// commands and addresses
	{level: maldoc.Bad, text: "holds a command that gives a shell to another computer (a reverse shell)",
		strs: []*regexp.Regexp{re(`(?i)(bash|sh)\s+-i\s*[>&]+\s*/dev/tcp/`), re(`(?i)\bnc(at)?\s+(-\w+\s+)*-e\s+/bin/(ba)?sh`), re(`(?i)/dev/tcp/\d{1,3}(\.\d{1,3}){3}/\d+`)}},
	{level: maldoc.Warn, text: "holds a command line for a shell",
		strs: []*regexp.Regexp{re(`(?i)^cmd(\.exe)?\s+/[ck]\s`), re(`(?i)powershell(\.exe)?\s+(-\w+\s+)*-(enc|encodedcommand|e|w|windowstyle|nop|noprofile|ep|executionpolicy)\b`), re(`^/bin/(ba)?sh\s+-c\s`)}},
	{level: maldoc.Warn, text: "names a crypto mining pool",
		strs: []*regexp.Regexp{re(`(?i)stratum\+(tcp|ssl|tls)://`)}},
	{level: maldoc.Warn, text: "names a Tor hidden service",
		strs: []*regexp.Regexp{re(`\b[a-z2-7]{56}\.onion\b`)}},
}

// Texts are the rule texts and the other texts of a report.
func Texts() []string {
	out := []string{}
	for _, r := range rules {
		out = append(out, r.text)
	}
	return append(out, otherTexts...)
}
