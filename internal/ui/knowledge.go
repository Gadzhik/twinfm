package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"twinfm/internal/config"
	"twinfm/internal/knowledge"
	"twinfm/internal/semindex"
)

// knowledgeDir is the folder of the user's knowledge base for the AI (a
// variable: tests never read the user's own).
var knowledgeDir = func() string { return filepath.Join(config.Dir(), "knowledge") }

const knowledgeReadme = `# Knowledge base for the AI / База знаний для ИИ

TwinFM reads the .md files of this folder anew for each question to the AI
(Claude, LM Studio or Ollama alike): edit them at any time. This file is not
read.

A file may start with a header:

    ---
    use: rules
    for: osint phone
    ---

- use: rules: the whole file goes with every question of the work it is for:
  how to answer, what to check, what never to do.
- use: reference (or no header): the file is cut at its headings; only the
  pieces nearest to the question go along (at most 5, about 6000 characters).
- for: the works it is for: ask (questions about files), summary (the quick
  view's summary), rename, organize, script, command (AI command), commit
  (git commit messages), conflict (merge conflicts), sql (SQLite queries),
  guide (guides from links), osint, and the kinds of OSINT targets: photo
  file domain ip url email username phone hash crypto mac place asn org
  headers. No "for", or "for: all": every work.

Each answer shows which files and sections went along. Rules can add to the
built-in instructions but not undo their limits.

TwinFM читает файлы .md этой папки заново для каждого вопроса к ИИ: правьте
их когда угодно. use: rules — файл целиком идёт с каждым вопросом своей
работы; use: reference (или без заголовка) — файл режется по заголовкам, и
к вопросу идут только самые близкие куски. for — для какой работы.
`

// ensureKnowledge makes the folder with its README if there is none.
func ensureKnowledge() (string, error) {
	dir := knowledgeDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	rd := filepath.Join(dir, knowledge.Readme)
	if _, err := os.Stat(rd); os.IsNotExist(err) {
		if err := os.WriteFile(rd, []byte(knowledgeReadme), 0o600); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// openKnowledge opens the knowledge folder in the active panel.
func (a *App) openKnowledge() {
	dir, err := ensureKnowledge()
	if err != nil {
		a.showError(err)
		return
	}
	p := a.activePanel()
	p.navigate(a.local, dir, nil, knowledge.Readme)
	p.focus()
}

// pickKnowledge takes from the knowledge base what goes with a question
// for the works in topics. With a local model it finds the reference by
// meaning too, when an embedding model is there; by words otherwise.
func (a *App) pickKnowledge(ctx context.Context, topics []string, question string) knowledge.Picked {
	chunks, _ := knowledge.Load(knowledgeDir())
	if len(chunks) == 0 {
		return knowledge.Picked{}
	}
	var emb *knowledge.Embedder
	if a.aiLocal() {
		if c := a.aiClientFor("embeddings"); c != nil && c.Model != "" {
			doc, q := semindex.Prefixes(c.Model)
			emb = &knowledge.Embedder{Model: c.Model, DocPre: doc, QueryPre: q, Embed: func(ctx context.Context, ts []string) ([][]float32, error) {
				ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
				defer cancel()
				return c.Embed(ctx, ts)
			}}
		}
	}
	return knowledge.Pick(ctx, chunks, topics, question, emb)
}

// headRunes is the first n characters of s.
func headRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// knowledgeSystem is system with what the knowledge base has for the work
// topic and the question; the panel's status line tells what went along.
// Not on the UI thread: it may ask the embedding model.
func (a *App) knowledgeSystem(ctx context.Context, topic, system, question string) string {
	kn := a.pickKnowledge(ctx, []string{topic}, headRunes(question, 3000))
	if note := knowledgeNote(kn); note != "" {
		uiDo(func() { a.setStatusNote(note) })
	}
	return withKnowledge(system, kn)
}

// withKnowledge is system with the knowledge added.
func withKnowledge(system string, p knowledge.Picked) string {
	if k := p.Prompt(); k != "" {
		return system + "\n\n" + k
	}
	return system
}

// knowledgeNote tells the user what went along with a question.
func knowledgeNote(p knowledge.Picked) string {
	src := p.Sources()
	if len(src) == 0 {
		return ""
	}
	s := tr("Knowledge base: ") + strings.Join(src, "; ")
	if len(p.Refs) > 0 {
		if p.ByMeans == "words" {
			s += " " + tr("(found by words)")
		} else {
			s += " " + tr("(found by words and meaning)")
		}
	}
	if p.Left > 0 {
		s += " · " + tr("some rules did not fit")
	}
	return s
}
