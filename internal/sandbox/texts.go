package sandbox

// Texts are the texts of the findings and errors, for the translations.
var Texts = []string{
	"it tried to open %s: %s (%s)",
	"it was there", "it was not there",
	"it tried to write where programs start from at login or by schedule: %s",
	"it tried to trace a process (%s): debuggers do, and programs that read or change other programs' memory",
	"it renamed %d files to the ending %s: ransomware does this to the files it encrypts",
	"it tried to connect over the network: %s",
	"tracing needs strace in /usr (the strace package)",
	"an SSH private key", "GnuPG keys", "Amazon cloud keys", "Google cloud keys", "Kubernetes keys",
	"Docker registry passwords", "saved passwords (.netrc)", "git passwords", "a password store", "the system keyring",
	"a Firefox profile (passwords, cookies)", "a Chrome profile (passwords, cookies)", "a Chromium profile (passwords, cookies)",
	"a Brave profile (passwords, cookies)", "Discord's session", "Telegram's session", "a Bitcoin wallet (Electrum)",
	"a Bitcoin wallet", "an Ethereum wallet", "a crypto wallet (Exodus)", "the system's password hashes",
}
