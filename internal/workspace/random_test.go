package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
)

type cell struct{ lang, key string }

// model is what the workspace should show. A text that differs from its base is an
// edit of the user, which must be kept. All others must follow the files.
type model struct {
	t          *testing.T
	w          *Workspace
	rand       *rand.Rand
	root, dir  string
	langs      []string
	view, base map[cell]string
	present    map[string]bool // Languages with a file, as far as the workspace knows.
	known      map[string]string
	log        []string
	texts      int
}

var modelKeys = []string{"a", "b", "c"}

func (m *model) failf(format string, args ...any) {
	m.t.Helper()
	m.t.Fatalf("%s\nafter:\n%s", fmt.Sprintf(format, args...), strings.Join(m.log, "\n"))
}

func (m *model) file(lang string) string { return filepath.Join(m.root, m.dir, lang+".json") }

// disk returns a file of the current folder, empty if there is none.
func (m *model) disk(lang string) string {
	content, _ := os.ReadFile(m.file(lang))
	return string(content)
}

func (m *model) newText() string { m.texts++; return fmt.Sprint("t", m.texts) }

// load reads the file of a language as its base and keeps the edits. If there is none,
// only texts that came along stay.
func (m *model) load(lang string, along bool) {
	content := m.disk(lang)
	found := map[string]string{}
	_ = json.Unmarshal([]byte(content), &found)
	for _, key := range modelKeys {
		c := cell{lang, key}
		edited := m.view[c] != m.base[c]
		if content != "" || !along {
			m.base[c] = found[key]
		}
		if !edited {
			m.view[c] = m.base[c]
		}
	}
	m.present[lang], m.known[lang] = content != "", content
}

func (m *model) edits(langs []string) bool {
	return slices.ContainsFunc(langs, func(lang string) bool {
		return slices.ContainsFunc(modelKeys, func(key string) bool { return m.view[cell{lang, key}] != m.base[cell{lang, key}] })
	})
}

// inNoFile reports whether texts came along to a folder without a file for them.
func (m *model) inNoFile(langs []string) bool {
	return slices.ContainsFunc(langs, func(lang string) bool {
		return !m.present[lang] && slices.ContainsFunc(modelKeys, func(key string) bool { return m.view[cell{lang, key}] != "" })
	})
}

func (m *model) changedOutside() bool {
	return slices.ContainsFunc(m.langs, func(lang string) bool { return m.disk(lang) != m.known[lang] })
}

func (m *model) shown() map[cell]string {
	shown := map[cell]string{}
	for _, key := range modelKeys {
		d, _ := m.w.Key(engine.Key(key))
		for _, t := range d.Translations {
			shown[cell{string(t.Lang), key}] = t.OneValue
		}
	}
	return shown
}

func (m *model) check() {
	m.t.Helper()
	want := map[cell]string{}
	for _, lang := range m.langs {
		for _, key := range modelKeys {
			want[cell{lang, key}] = m.view[cell{lang, key}]
		}
	}
	if got := m.shown(); !maps.Equal(got, want) {
		m.failf("shown %v, want %v", got, want)
	}
	if m.edits(m.langs) && !m.w.Dirty() {
		m.failf("edits, but not dirty")
	}
}

// restore restores a draft. Texts that came along are named if a file has others by now.
func (m *model) restore() {
	m.t.Helper()
	err := m.w.RestoreDraft()
	if err != nil {
		requireError(m.t, err, ErrDraftIncomplete)
	}
	named := map[cell]string{}
	for _, l := range m.w.LeftOut() {
		for _, t := range l.Texts {
			named[cell{string(t.Lang), string(l.Key)}] = t.OneValue
		}
	}
	for _, lang := range m.langs {
		if m.present[lang] || m.disk(lang) == "" {
			continue
		}
		found := map[string]string{}
		_ = json.Unmarshal([]byte(m.disk(lang)), &found)
		for _, key := range modelKeys {
			c := cell{lang, key}
			if was := m.base[c]; was != "" && m.view[c] == was && found[key] != was && named[c] != was {
				m.failf("%v had %q, which nothing tells", c, was)
			}
		}
	}
}

func (m *model) step() {
	pick := func(from ...string) string { return from[m.rand.IntN(len(from))] }
	log := func(format string, args ...any) { m.log = append(m.log, fmt.Sprintf(format, args...)) }
	switch m.rand.IntN(12) {
	case 0, 1, 2:
		c := cell{pick(m.langs...), pick(modelKeys...)}
		m.view[c] = pick("", m.newText(), m.newText())
		log("edit %v = %q", c, m.view[c])
		must(m.t, m.w.SetText(engine.Key(c.key), engine.Lang(c.lang), FormOne, m.view[c]))
	case 3, 4, 5:
		file := filepath.Join(m.root, pick("tr", "new", "other"), pick("en", "fr", "de")+".json")
		content := map[string]string{pick(modelKeys...): m.newText(), pick(modelKeys...): m.newText()}
		if m.rand.IntN(3) == 0 {
			log("outside: remove %s", file)
			_ = os.Remove(file)
			return
		}
		log("outside: %s = %v", file, content)
		text, _ := json.Marshal(content)
		must(m.t, os.MkdirAll(filepath.Dir(file), 0o755))
		must(m.t, os.WriteFile(file, text, 0o644))
	case 6, 7:
		dir := pick("tr", "new", "other", m.dir)
		langs := [][]string{{"en", "fr"}, {"fr", "de", "en"}, {"en"}, {"de"}}[m.rand.IntN(4)]
		log("update to %s %v", dir, langs)
		err := m.w.UpdateProject(dir, langs)
		removed := slices.DeleteFunc(slices.Clone(m.langs), func(lang string) bool { return slices.Contains(langs, lang) })
		if m.edits(removed) || m.inNoFile(removed) {
			requireError(m.t, err, ErrUnexported)
			return
		}
		must(m.t, err)
		for _, lang := range removed {
			for _, key := range modelKeys {
				delete(m.view, cell{lang, key})
				delete(m.base, cell{lang, key})
			}
		}
		moved := dir != m.dir
		m.dir = dir
		for _, lang := range langs {
			if moved || !slices.Contains(m.langs, lang) {
				m.load(lang, true)
			}
		}
		m.langs = langs
	case 8:
		log("export")
		err := m.w.Export(false)
		if m.changedOutside() && err != nil {
			requireError(m.t, err, ErrChangedOnDisk)
			return
		}
		must(m.t, err)
		for _, lang := range m.langs {
			m.load(lang, false)
			for _, key := range modelKeys {
				if c := (cell{lang, key}); m.base[c] != m.view[c] {
					m.failf("exported %v = %q, want %q", c, m.base[c], m.view[c])
				}
			}
		}
	case 9:
		dirty := m.w.Dirty()
		log("check the disk, dirty %v", dirty)
		changed, err := m.w.CheckDisk()
		must(m.t, err)
		if changed != m.changedOutside() {
			m.failf("changed = %v", changed)
		}
		if changed && !dirty {
			for _, lang := range m.langs {
				m.load(lang, false)
			}
		}
	case 10:
		undone := m.w.Undo()
		log("undo: %v", undone)
		if undone {
			maps.Copy(m.view, m.shown()) // What the user goes back to is their edit.
		}
	case 11:
		log("crash and restore")
		flush(m.t, m.w)
		m.w = openDraft(m.t, m.root, filepath.Dir(m.w.draft.path))
		if _, ok := m.w.Draft(); ok {
			m.restore()
		}
		for _, lang := range m.langs {
			m.load(lang, !m.present[lang])
		}
	}
}

// randomSeeds keeps the test quick. Raise it after changing how files and edits merge.
const randomSeeds = 15

// Whatever happens in whatever order, no edit is lost, and no text that the user did
// not edit replaces one in a file.
func TestRandomEditsAndFiles(t *testing.T) {
	for seed := range uint64(randomSeeds) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			root := newProject(t, files{"a.go": source(calls(modelKeys...)), "tr/en.json": `{"a": "A", "b": "B"}`})
			m := &model{t: t, w: openDraft(t, root, t.TempDir()), rand: rand.New(rand.NewPCG(seed, 0)), root: root, dir: "tr",
				langs: []string{"en", "fr"}, view: map[cell]string{}, base: map[cell]string{}, present: map[string]bool{}, known: map[string]string{}}
			for _, lang := range m.langs {
				m.load(lang, false)
			}
			for range 60 {
				m.step()
				m.check()
			}
			if err := m.w.Export(false); err != nil && !errors.Is(err, ErrChangedOnDisk) {
				t.Error(err)
			}
		})
	}
}

// Crashes in a row, with edits of every kind in between, bring back what was there. Reset
// is left out: it locks removals again, so a draft reports the earlier ones instead.
func TestRandomCrashes(t *testing.T) {
	for seed := range uint64(randomSeeds) {
		r := rand.New(rand.NewPCG(seed, 0))
		root := newProject(t, files{"a.go": source(calls("a", corrected), `lokyn.P("p", 2)`, `lokyn.L(x)`),
			"tr/en.json": `{"a": "A", "` + typo + `": "T", "old": {"One": "1", "Few": "2", "Other": "3"}}`, "tr/fr.json": `{"p": "P"}`})
		w := openDraft(t, root, t.TempDir())
		x := expression(t, w, "x").Var
		var log []string
		for i := range 40 {
			rows := w.Keys(FilterAll, "")
			key := rows[r.IntN(len(rows))].Key
			action := []string{"text", "text", "empty", "plural", "singular", "create", "remove", "rename", "link", "ignore", "undo", "redo", "crash", "crash"}[r.IntN(14)]
			log = append(log, fmt.Sprintf("%s %q", action, key))
			// Those that are refused change nothing, which is as good.
			switch action {
			case "text":
				_ = w.SetText(key, "fr", Form(r.IntN(2)), fmt.Sprint("t", i))
			case "empty":
				_ = w.SetText(key, "en", FormOne, "")
			case "plural", "singular":
				_ = w.SetPlural(key, action == "plural")
			case "create":
				_ = w.CreateKey(engine.Key(fmt.Sprint("made", i%3)), i%2 == 0)
			case "remove":
				_ = w.RemoveUnused([]engine.Key{key})
			case "rename":
				_ = w.ConfirmRename(typo, corrected, true)
			case "link":
				_ = linkShown(w, x, engine.Keys{key})
			case "ignore":
				_ = ignoreShown(w, x)
			case "undo":
				w.Undo()
			case "redo":
				_ = w.Redo()
			case "crash":
				want := everything(w)
				flush(t, w)
				w = openDraft(t, root, filepath.Dir(w.draft.path))
				if _, ok := w.Draft(); ok {
					must(t, w.RestoreDraft())
				}
				if got := everything(w); got != want {
					t.Fatalf("seed %d: restored\n%s\nwant\n%s\nafter %s", seed, got, want, strings.Join(log, ", "))
				}
			}
		}
	}
}

// everything describes the keys and expressions as the user sees them.
func everything(w *Workspace) string {
	var all strings.Builder
	for _, row := range w.Keys(FilterAll, "") {
		d, _ := w.Key(row.Key)
		fmt.Fprintf(&all, "%+v %+v\n", d.KeyRow, d.Translations)
	}
	for _, row := range w.Expressions("") {
		d, _ := w.Expression(row.Var)
		fmt.Fprintf(&all, "%s %s %q\n", row.Expression, row.Status, d.Keys)
	}
	return all.String()
}
