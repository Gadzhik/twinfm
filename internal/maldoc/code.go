package maldoc

import (
	"regexp"
	"strings"
)

// What macro and script code does, by the words it uses. Each language
// has its own rules: what is a sign in a Word macro is everyday code in
// a web page.

// Lang is the language of code.
type Lang int

const (
	VBA        Lang = iota // VBA, VBScript, LibreOffice Basic
	JScript                // Windows Script Host JavaScript (.js, .jse, .wsf, .hta)
	BrowserJS              // scripts in web pages, pictures and PDFs
	PowerShell             // .ps1, powershell command lines
	Batch                  // .bat, .cmd, cmd command lines
)

type codeRule struct {
	langs []Lang
	re    *regexp.Regexp
	what  int
	text  string
	level Level
	show  int // the group shown, 0: the whole match
}

const (
	ruleAuto = iota // runs by itself
	ruleRun         // starts programs
	ruleGet         // downloads
	ruleFile        // writes files
	ruleHide        // hides itself
	ruleMem         // works on memory, calls Windows directly
	ruleChr         // builds text from codes (counted)
	ruleObj         // makes objects (not a sign by itself)
)

func w(s string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + s) }

var (
	vba   = []Lang{VBA}
	wsh   = []Lang{VBA, JScript}
	shell = []Lang{PowerShell, Batch}
	all   = []Lang{VBA, JScript, BrowserJS, PowerShell, Batch}
)

var codeRules = []codeRule{
	{vba, w(`\b(Auto_?Open|AutoExec|AutoNew|AutoClose|Auto_Close|Document_Open|DocumentOpen|Document_New|Document_Close|Workbook_Open|Workbook_Activate|Workbook_BeforeClose|Presentation_Open)\b`), ruleAuto, "runs by itself when the document is opened or closed (%s)", Warn, 0},
	{vba, w(`\bSub\s+\w+_(Layout|Painted|GotFocus|Resize|MouseMove)\b`), ruleAuto, "runs by itself through a control's event (%s)", Warn, 0},
	{vba, w(`\b(WScript\.Shell|Shell\.Application|ShellExecute|Win32_Process|MacScript|AppleScriptTask)\b`), ruleRun, "uses %s, which can start programs", Bad, 0},
	{[]Lang{JScript, BrowserJS}, w(`\b(WScript\.Shell|Shell\.Application)\b`), ruleRun, "uses %s, which can start programs", Warn, 0},
	{[]Lang{JScript}, w(`\b(ShellExecute|Win32_Process)\b`), ruleRun, "uses %s, which can start programs", Warn, 0},
	{vba, w(`(^|[^.\w])Shell\s*\(|(^|[^.\w])Shell\s+("|\w+\s*$|\w+\s*&|\w+\s*,)`), ruleRun, "starts programs (%s)", Bad, 0},
	{[]Lang{JScript, BrowserJS}, w(`\bnew\s+ActiveXObject\b`), ruleObj, "creates Windows objects, a way to reach other programs (%s)", Warn, 0},
	{[]Lang{VBA, JScript}, w(`["'][^"']*\b(powershell|pwsh|cmd(\.exe)?\s*/[ck]|mshta|rundll32|regsvr32|certutil|bitsadmin|msiexec|schtasks|wmic)\b`), ruleRun, "names a system tool that attackers use (%s)", Bad, 1},
	{shell, w(`\b(powershell|pwsh|mshta|rundll32|regsvr32|certutil|bitsadmin|msiexec|schtasks|wmic|cscript|wscript)\b`), ruleRun, "names a system tool that attackers use (%s)", Warn, 0},
	{vba, w(`\b(URLDownloadToFile\w*|MSXML2\.(Server)?XMLHTTP|Microsoft\.XMLHTTP|WinHttp\.WinHttpRequest|InternetOpen\w*)\b`), ruleGet, "downloads from the internet (%s)", Bad, 0},
	{[]Lang{JScript}, w(`\b(MSXML2\.(Server)?XMLHTTP|Microsoft\.XMLHTTP|WinHttp\.WinHttpRequest)\b`), ruleGet, "downloads from the internet (%s)", Warn, 0},
	{shell, w(`\b(Net\.WebClient|DownloadString|DownloadFile|DownloadData|Invoke-WebRequest|Invoke-RestMethod|Start-BitsTransfer|iwr|irm|curl(\.exe)?\s+\S*https?:|wget\s+\S*https?:|certutil\S*\s+.*-urlcache|bitsadmin\S*\s+.*/transfer)\b`), ruleGet, "downloads from the internet (%s)", Bad, 0},
	{wsh, w(`\b(ADODB\.Stream|SaveToFile|CreateTextFile|Scripting\.FileSystemObject|Open\s+\S+\s+For\s+(Binary|Output)|Put\s+#)`), ruleFile, "writes files (%s)", Warn, 0},
	{[]Lang{VBA, JScript, PowerShell, Batch}, w(`Environ\s*\(\s*"(TEMP|TMP|APPDATA|USERPROFILE)"|%(TEMP|TMP|APPDATA)%|\$env:(TEMP|TMP|APPDATA)\b|GetSpecialFolder`), ruleFile, "uses the temp or app data folder (%s)", Warn, 0},
	{vba, w(`\b(CreateObject|GetObject|CallByName)\b`), ruleObj, "creates objects by name, a way to reach other programs (%s)", Warn, 0},
	{vba, w(`\b(ExecuteExcel4Macro|Application\.Run|ExecuteGlobal)\b|\.(Run|Exec)\b`), ruleRun, "runs code or commands it builds (%s)", Warn, 0},
	{[]Lang{JScript}, w(`\.(Run|Exec)\s*\(|\beval\s*\(`), ruleRun, "runs code or commands it builds (%s)", Warn, 0},
	{[]Lang{PowerShell}, w(`\b(Invoke-Expression|iex|Start-Process|Invoke-Command|Invoke-Item)\b`), ruleRun, "runs code or commands it builds (%s)", Warn, 0},
	{[]Lang{Batch}, w(`\bstart\s+(/min|/b|""\s)`), ruleRun, "starts programs (%s)", Warn, 0},
	{vba, w(`\bDeclare\s+(PtrSafe\s+)?(Function|Sub)\b.*\bLib\s+"`), ruleMem, "calls Windows directly (%s)", Warn, 0},
	{[]Lang{VBA, PowerShell}, w(`\b(VirtualAlloc\w*|RtlMoveMemory|CreateThread|WriteProcessMemory|EnumSystemLanguageGroups\w*|CallWindowProc\w*|Reflection\.Assembly\]::Load)\b`), ruleMem, "writes code into memory and runs it (%s)", Bad, 0},
	{[]Lang{PowerShell}, w(`\bAdd-Type\b.*DllImport|\[DllImport`), ruleMem, "calls Windows directly (%s)", Warn, 0},
	{[]Lang{VBA}, w(`\bChr[BW]?\$?\s*\(|\bStrReverse\b`), ruleChr, "", Info, 0},
	{[]Lang{JScript, BrowserJS}, w(`\bString\.fromCharCode\b|\bunescape\s*\(|\batob\s*\(`), ruleChr, "", Info, 0},
	{[]Lang{PowerShell}, w(`FromBase64String|\[char\]\s*\d+`), ruleChr, "", Info, 0},
	{[]Lang{VBA}, w(`\bApplication\.DisplayAlerts\s*=\s*False\b|\bvbHide\b`), ruleHide, "hides what it does (%s)", Warn, 0},
	{[]Lang{VBA, JScript, PowerShell, Batch}, w(`(^|[\s"'])-(w|win|windowstyle)\s+hid(den)?\b|(^|[\s"'])-(e|ec|enc|encodedcommand)\s+[A-Za-z0-9+/=]{16,}|-ExecutionPolicy\s+Bypass|(^|[\s"'])-ep\s+bypass\b`), ruleHide, "hides what it does (%s)", Warn, 0},
	{vba, w(`\bAccessVBOM\b|\bVBAWarnings\b`), ruleHide, "changes the macro security settings (%s)", Bad, 0},
	{[]Lang{BrowserJS}, w(`\bexportDataObject\b`), ruleRun, "saves a file carried in the PDF and can open it (%s)", Warn, 0},
}

// codeTexts are the rule texts (for the translations).
func codeTexts() []string {
	var out []string
	for _, r := range codeRules {
		if r.text != "" {
			out = append(out, r.text)
		}
	}
	return out
}

func (cr codeRule) in(l Lang) bool {
	for _, x := range cr.langs {
		if x == l {
			return true
		}
	}
	return false
}

// analyzeCode reports what code (a macro module, a script) does.
func analyzeCode(r *Report, code, where string, lang Lang) {
	r.urls(code)
	seen := map[int]bool{}
	chrs := 0
	for _, line := range strings.Split(code, "\n") {
		t := strings.TrimSpace(line)
		low := strings.ToLower(t)
		if t == "" || lang == VBA && (strings.HasPrefix(t, "'") || strings.HasPrefix(low, "rem ") || low == "rem" || strings.HasPrefix(t, "Attribute VB_")) ||
			(lang == JScript || lang == BrowserJS) && strings.HasPrefix(t, "//") || lang == PowerShell && strings.HasPrefix(t, "#") ||
			lang == Batch && (strings.HasPrefix(low, "rem ") || strings.HasPrefix(t, "::")) {
			continue
		}
		for _, cr := range codeRules {
			if !cr.in(lang) {
				continue
			}
			m := cr.re.FindString(t)
			if m == "" {
				continue
			}
			if cr.what == ruleChr {
				chrs++
				continue
			}
			if cr.show > 0 {
				if sm := cr.re.FindStringSubmatch(t); len(sm) > cr.show && sm[cr.show] != "" {
					m = sm[cr.show]
				}
			}
			seen[cr.what] = true
			r.add(cr.level, where, clip(t, 200), cr.text, strings.Trim(strings.TrimSpace(m), `"'`))
		}
	}
	if chrs >= 10 {
		r.add(Warn, where, "", "builds text from character codes many times (%d lines), a common way to hide commands", chrs)
	}
	switch {
	case lang == VBA && seen[ruleAuto] && (seen[ruleRun] || seen[ruleGet] || seen[ruleMem]):
		r.add(Bad, where, "", "runs by itself AND starts programs or downloads: the pattern of a malicious macro")
	case lang != VBA && seen[ruleGet] && (seen[ruleRun] || seen[ruleMem] || seen[ruleFile]):
		r.add(Bad, where, "", "downloads and then runs or saves it, as droppers (and some installers) do")
	}
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
