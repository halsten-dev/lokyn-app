package ui

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/watch"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// randomWindows keeps the test quick. Raise it after changing how a project is exported, left
// or restored.
const (
	randomWindows = 3
	randomSteps   = 25
)

type textAt struct {
	key  engine.Key
	lang string
}

// windowModel knows what the user has typed and what is in the files.
type windowModel struct {
	*testing.T
	*harness
	a      *App
	c      Config
	r      *rand.Rand
	f      *fakeWatch
	n      int
	edits  map[textAt]string // Not exported, discarded or reloaded.
	files  map[string]string // By language.
	unseen map[string]bool   // Changed outside since the app has read or written the file.
	log    []string
	counts map[string]int
}

func (m *windowModel) did(what string) {
	m.log = append(m.log, what)
	m.counts[what]++
}

func (m *windowModel) failf(format string, args ...any) {
	m.Helper()
	m.Fatalf("%s\nafter %s", fmt.Sprintf(format, args...), strings.Join(m.log, ", "))
}

func (m *windowModel) path(lang string) string { return filepath.Join(m.c.Path, "tr", lang+".json") }

func (m *windowModel) content(lang string) string {
	content, err := os.ReadFile(m.path(lang))
	if err != nil && !os.IsNotExist(err) {
		m.failf("%v", err)
	}
	return string(content)
}

// open starts the app, or opens the project again, and answers the question about a draft.
func (m *windowModel) open(anew bool) {
	if anew {
		m.a, m.harness = start(m.T, m.c, m.f.use)
	} else {
		m.a.OpenProject(m.c.Path)
	}
	m.wait(func() bool { return m.a.current() != nil && (m.on("restore") || m.on(searchField)) })
	m.unseen = map[string]bool{}
	if m.on("restore") != (len(m.edits) > 0) {
		m.failf("a draft is offered: %v, but there are the edits %v", m.on("restore"), m.edits)
	}
	if !m.on("restore") {
		return
	}
	if m.r.IntN(4) > 0 {
		m.did("restore")
		m.click("restore")
	} else {
		m.did("discard the draft")
		m.click("discard")
		m.waitOn("discard-confirm")
		m.click("discard-confirm")
		m.edits = map[textAt]string{}
	}
	m.waitOn(searchField)
	m.wait(func() bool { return !m.a.deciding.Get() })
}

// answerExport answers a question about an export, if there is one, and reports whether the
// files were written.
func (m *windowModel) answerExport() (exported bool) {
	m.wait(func() bool { return m.a.current() == nil || !m.a.exporting.busy.Get() })
	if !m.on("export-confirm") {
		if len(m.unseen) > 0 {
			m.failf("not asked about %v", m.unseen)
		}
		return true
	}
	text := m.find("export-text").Text
	for lang := range m.unseen {
		if !strings.Contains(text, "• tr/"+lang+".json") {
			m.failf("%s is not named in %q", lang, text)
		}
	}
	switch m.r.IntN(3) {
	case 0:
		m.did("cancel the export")
		m.click("export-cancel")
		return false
	case 1:
		m.did("reload")
		m.click("export-reload")
		m.wait(func() bool { return !m.a.exporting.busy.Get() && !m.on("export-confirm") })
		m.edits, m.unseen = map[textAt]string{}, map[string]bool{}
		return false
	}
	if m.r.IntN(3) == 0 { // Something new after the question.
		m.did("change a file during the question")
		m.outside()
		m.press1("export-confirm")
		m.wait(func() bool { return !m.a.exporting.busy.Get() })
		m.check()
		return m.answerExport()
	}
	m.did("overwrite")
	m.click("export-confirm")
	m.wait(func() bool { return m.a.current() == nil || !m.a.exporting.busy.Get() && !m.on("export-confirm") })
	return true
}

// exported checks that the files hold the edits.
func (m *windowModel) exported() {
	for at, want := range m.edits {
		var texts map[string]string
		if err := json.Unmarshal([]byte(m.content(at.lang)), &texts); err != nil || texts[string(at.key)] != want {
			m.failf("%v is %q in the file, want %q (%v)", at, texts[string(at.key)], want, err)
		}
	}
	m.edits, m.unseen = map[textAt]string{}, map[string]bool{}
	for _, lang := range []string{"en", "fr"} {
		m.files[lang] = m.content(lang)
	}
}

func (m *windowModel) outside() {
	lang := []string{"en", "fr"}[m.r.IntN(2)]
	m.n++
	m.files[lang] = fmt.Sprintf(`{"a": "outside %d", "b": "other %d"}`, m.n, m.n)
	write(m.T, m.c.Path, files{"tr/" + lang + ".json": m.files[lang]})
	m.unseen[lang] = true
}

// broken puts a file in the place of a folder while do runs.
func (m *windowModel) broken(folder string, do func()) {
	must(m.T, os.MkdirAll(folder, 0o755))
	must(m.T, os.Rename(folder, folder+".away"))
	must(m.T, os.WriteFile(folder, nil, 0o600))
	do()
	must(m.T, os.RemoveAll(folder))
	must(m.T, os.Rename(folder+".away", folder))
}

func (m *windowModel) back() {
	dirty := m.a.current().ws.Dirty()
	m.click(backButton)
	m.wait(func() bool { return m.on("leave-stay") || m.a.current() == nil && m.on(openButton) })
	if m.on("leave-stay") != dirty {
		m.failf("asked %v, with edits %v", m.on("leave-stay"), dirty)
	}
}

func (m *windowModel) step() {
	switch m.r.IntN(10) {
	case 0, 1, 2:
		m.n++
		at := textAt{engine.Key([]string{"a", "b"}[m.r.IntN(2)]), []string{"en", "fr"}[m.r.IntN(2)]}
		m.did("edit")
		m.edits[at] = fmt.Sprint("mine ", m.n)
		must(m.T, m.a.current().ws.SetText(at.key, engine.Lang(at.lang), workspace.FormOne, m.edits[at]))
		m.settle()
	case 3, 4:
		m.did("change a file")
		m.outside()
		if m.r.IntN(3) > 0 { // Otherwise the app has to find out itself.
			dirty := m.a.current().ws.Dirty()
			_, _, _, on := m.f.state()
			on(watch.ProjectFiles)
			if dirty {
				m.waitOn("outside")
			} else {
				m.unseen = map[string]bool{}
			}
		}
	case 5:
		m.did("export")
		m.click(exportButton)
		if m.answerExport() {
			m.exported()
		}
	case 6:
		m.did("export fails")
		m.broken(filepath.Join(m.c.Path, "tr"), func() {
			m.click(exportButton)
			m.wait(func() bool { return !m.a.exporting.busy.Get() })
			if m.on("export-confirm") {
				m.click("export-confirm")
				m.wait(func() bool { return !m.a.exporting.busy.Get() })
			}
			if m.a.problem.Get() == "" {
				m.failf("nothing tells that the export failed")
			}
			if m.on("export-confirm") {
				m.click("export-cancel")
			}
		})
	case 7, 8:
		m.did("back")
		m.back()
		if !m.on("leave-stay") {
			m.open(false)
			return
		}
		switch m.r.IntN(4) {
		case 0:
			m.did("stay")
			m.click("leave-stay")
		case 1:
			m.did("discard")
			m.click("leave-anyway")
			m.waitOn(openButton)
			m.edits = map[textAt]string{}
			m.open(false)
		default:
			m.did("export and leave")
			m.click("leave-export")
			if m.answerExport() {
				m.waitOn(openButton)
				m.exported()
				m.open(false)
			}
		}
	case 9:
		if m.r.IntN(2) == 0 {
			m.did("back without drafts")
			m.broken(m.c.StateDir, func() {
				m.back()
				if m.on("leave-stay") {
					m.click("leave-stay")
				}
			})
			if m.a.current() == nil {
				m.open(false)
			}
			return
		}
		m.did("end and start")
		must(m.T, m.a.Leave())
		m.open(true)
	}
}

func (m *windowModel) check() {
	m.Helper()
	for at, want := range m.edits {
		if got := m.a.text(at.key, engine.Lang(at.lang)); got != want {
			m.failf("the edit of %v is %q, want %q", at, got, want)
		}
	}
	for lang, want := range m.files {
		if got := m.content(lang); got != want {
			m.failf("%s holds %q, want %q", lang, got, want)
		}
	}
}

// Whatever the user does in whatever order, no edit is lost and nothing in a file is replaced,
// unless the user has agreed to exactly that.
func TestRandomExportsAndLeaving(t *testing.T) {
	t.Parallel()
	counts := map[string]int{}
	for seed := range uint64(randomWindows) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			c := testConfig(t)
			c.Path = newProject(t, "shop")
			start := `{"a": "A", "b": "B"}`
			write(t, c.Path, files{"a.go": calls(`lokyn.L("a")`, `lokyn.L("b")`), "tr/en.json": start, "tr/fr.json": start})
			m := &windowModel{T: t, c: c, r: rand.New(rand.NewPCG(seed, 0)), f: &fakeWatch{}, edits: map[textAt]string{},
				files: map[string]string{"en": start, "fr": start}, counts: counts}
			m.open(true)
			for range randomSteps {
				m.step()
				m.check()
			}
		})
	}
	t.Log(counts)
}
