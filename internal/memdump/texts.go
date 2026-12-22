package memdump

// Texts are the finding texts, for the translations.
var Texts = []string{
	"the dump does not say which memory came from files (no NT_FILE note): every piece is judged as the program's own",
	"a whole program (%s) in executable memory not loaded from a file, at %s: a program loaded by hand, as malware that lives only in memory does",
	"a program file (%s) in the program's data at %s: read or downloaded by it, or about to be loaded by hand",
	"only the first %s of the program's own data were read for texts",
	"secrets in its memory: %s (%d)",
	"internet addresses in its data (%d)",
	"Linux memory dump (core)",
	"the stack can run code: programs do not need this, exploits do",
	"the heap can run code: programs do not need this, exploits do",
	"executable memory not loaded from a file: %d regions, %s. JIT compilers (browsers, Java, .NET, JavaScript) make it; so does code put in from outside",
	"memory that can be both written and run: %d regions (some JIT compilers do this; most programs do not)",
	"runs code from a file that exists only in memory (%s)",
	"runs code from a file deleted since (%s)",
}
