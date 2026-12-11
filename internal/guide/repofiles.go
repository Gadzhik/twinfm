package guide

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// repoFilesScheme marks the chapter made of a folder's files that are not
// documentation: code, data, settings.
const repoFilesScheme = "repofiles:"

// RepoFilesItem is a chapter with every file of the folder that is not
// documentation (code, data, settings, pictures), as it is: the guide then
// covers the whole repository.
func RepoFilesItem(root string) Item {
	return Item{Title: "Repository files", Source: repoFilesScheme + root, On: true}
}

// textExt are files shown with their text, and the language for the code
// block.
var textExt = map[string]string{
	".py": "python", ".go": "go", ".js": "javascript", ".ts": "typescript", ".sh": "bash", ".ps1": "powershell",
	".json": "json", ".yml": "yaml", ".yaml": "yaml", ".toml": "toml", ".ini": "ini", ".cfg": "ini", ".sql": "sql",
	".rego": "rego", ".csv": "csv", ".jsonl": "json", ".html": "html", ".css": "css", ".xml": "xml", ".dockerfile": "dockerfile",
	".java": "java", ".rs": "rust", ".c": "c", ".h": "c", ".cpp": "cpp", ".rb": "ruby", ".php": "php", ".r": "r", ".ipynb": "json",
	".env": "", ".gitignore": "", ".txt": "", "": "",
}

var pictureExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".webp": true}

// repoFiles writes the chapter: a list of the files by folder, then each
// file under its path, text in a code block, pictures shown, others named.
func repoFiles(root string) string {
	docs := map[string]bool{}
	for _, f := range docFiles(root) {
		docs[f] = true
	}
	var files []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && (name == ".git" || skipDirs[strings.ToLower(name)] && name != "build") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if !docs[rel] {
			files = append(files, rel)
		}
		return nil
	})
	sort.Slice(files, func(i, j int) bool {
		di, dj := path.Dir(files[i]), path.Dir(files[j])
		if di != dj {
			return natLess(di, dj)
		}
		return natLess(files[i], files[j])
	})
	var sb strings.Builder
	sb.WriteString("# Repository files\n\nEvery file of the repository that is not documentation, as it is in the repository: code, data, settings and pictures, folder by folder.\n\n")
	dir := "\x00"
	for _, f := range files {
		d := path.Dir(f)
		if d != dir {
			dir = d
			name := "`" + d + "`"
			if d == "." {
				name = "The top folder"
			}
			fmt.Fprintf(&sb, "## %s\n\n", name)
		}
		full := filepath.Join(root, filepath.FromSlash(f))
		ext := strings.ToLower(path.Ext(f))
		st, err := os.Stat(full)
		if err != nil {
			continue
		}
		fmt.Fprintf(&sb, "### `%s`\n\n", f)
		switch {
		case pictureExt[ext]:
			fmt.Fprintf(&sb, "![%s](%s)\n\n", path.Base(f), f)
			continue
		case st.Size() > 200<<10:
			fmt.Fprintf(&sb, "%d KB, not shown.\n\n", st.Size()>>10)
			continue
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		lang, known := textExt[ext]
		if !known && !strings.HasPrefix(path.Base(f), ".") || bytes.IndexByte(raw[:min(len(raw), 8000)], 0) >= 0 {
			fmt.Fprintf(&sb, "%d bytes, not text.\n\n", st.Size())
			continue
		}
		text := strings.TrimRight(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
		fence := "```"
		for strings.Contains(text, fence) {
			fence += "`"
		}
		fmt.Fprintf(&sb, "%s%s\n%s\n%s\n\n", fence, lang, text, fence)
	}
	return sb.String()
}
