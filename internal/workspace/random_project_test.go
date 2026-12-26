package workspace

import (
	"bytes"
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

// projectModel does everything that changes texts, types, keys, links, languages and the
// folder, with restarts in between, also into another branch.
type projectModel struct {
	t      *testing.T
	w      *Workspace
	rand   *rand.Rand
	root   string
	n      int
	gone   map[engine.Key]bool // Keys that need not be there while they have no text.
	log    []string
	counts map[string]int
}

func (m *projectModel) failf(format string, args ...any) {
	m.t.Helper()
	m.t.Fatalf("%s\nafter %s", fmt.Sprintf(format, args...), strings.Join(m.log, ", "))
}

// shown describes the keys, texts and decisions. It leaves out what no file can keep: the type
// of a key apart from that of its texts, that a key was made by hand, and one without any text
// once it was exported or its languages were removed.
func (m *projectModel) shown() map[string]string {
	all := map[string]string{}
	for _, row := range m.w.Keys(FilterAll, "") {
		d, _ := m.w.Key(row.Key)
		if !m.gone[row.Key] || slices.ContainsFunc(d.Translations, hasText) {
			all["key "+string(row.Key)] = "there"
		}
		for _, t := range d.Translations {
			if !hasText(t) {
				continue
			}
			all[fmt.Sprintf("%s %s", t.Lang, row.Key)] = fmt.Sprintf("%v %q %q %q", t.IsPlural, t.OneValue, t.OtherValue, t.Extra)
		}
	}
	for _, row := range m.w.Expressions("") {
		d, _ := m.w.Expression(row.Var)
		all["expression "+row.Expression] = fmt.Sprintf("%s %q", row.Status, d.Keys)
	}
	return all
}

func (m *projectModel) require(want map[string]string) {
	m.t.Helper()
	got := m.shown()
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if got[name] != want[name] {
			m.failf("%s: %s, want %s", name, got[name], want[name])
		}
	}
	if len(got) != len(want) {
		m.failf("got %v\nwant %v", got, want)
	}
}

// requireTexts is require for texts only, which can also be among those that were left out.
func (m *projectModel) requireTexts(want map[string]string) {
	m.t.Helper()
	got, left := m.shown(), fmt.Sprint(m.w.LeftOut())
	for name, text := range want {
		kind, _, _ := strings.Cut(name, " ")
		if kind != "key" && kind != "expression" && got[name] != text && !strings.Contains(left, strings.Split(text, `"`)[1]) {
			m.failf("%s: %s, want %s; left out %s", name, got[name], text, left)
		}
	}
}

func (m *projectModel) forget() {
	for _, row := range m.w.Keys(FilterAll, "") {
		if d, _ := m.w.Key(row.Key); !slices.ContainsFunc(d.Translations, hasText) {
			m.gone[row.Key] = true
		}
	}
}

func langNames(langs []engine.Lang) []string {
	names := make([]string, len(langs))
	for i, lang := range langs {
		names[i] = string(lang)
	}
	return names
}

func (m *projectModel) update() {
	was, p := m.shown(), m.w.Project()
	dir := []string{"tr", "new", "other"}[m.rand.IntN(3)]
	langs := [][]string{{"en", "fr"}, {"fr", "de", "en"}, {"en"}, {"en", "de"}}[m.rand.IntN(4)]
	err := m.w.ChangeProject(p, dir, langs)
	if errors.Is(err, ErrUnexported) {
		m.counts["settings refused"]++
		m.require(was)
		return
	}
	must(m.t, err)
	m.forget()
	now := m.shown()
	for name, text := range was {
		lang, _, _ := strings.Cut(name, " ")
		if !slices.Contains(p.ManagedLanguages, engine.Lang(lang)) || !slices.Contains(langs, lang) {
			continue
		}
		_, err := os.Stat(filepath.Join(m.root, dir, lang+".json"))
		if (dir == p.ExportDir || err != nil) && now[name] != text {
			m.failf("%s: %s, want %s", name, now[name], text)
		}
	}
}

// restart opens the project again. If branch is true, the project file has other settings
// then, and the user puts them back before restoring.
func (m *projectModel) restart(branch bool) {
	want, p := m.shown(), m.w.Project()
	flush(m.t, m.w)
	path := m.w.draft.path
	m.w.Abandon()
	draft, _ := os.ReadFile(path)
	var missing []engine.Lang
	if branch {
		dir, langs := p.ExportDir, slices.Clone(p.ManagedLanguages)
		if m.rand.IntN(3) > 0 {
			dir = "away"
		}
		if i := m.rand.IntN(len(langs)); dir != "away" || m.rand.IntN(2) == 0 {
			missing, langs = langs[i:i+1], slices.Delete(slices.Clone(langs), i, i+1)
		}
		files, err := engine.LoadProject(m.root)
		must(m.t, err)
		files.Project.ExportDir, files.Project.ManagedLanguages = dir, langs
		must(m.t, engine.ProjectSave(&files.Project))
	}
	m.w = openDraft(m.t, m.root, filepath.Dir(path))
	_, pending := m.w.Draft()
	if pending != (len(draft) > 0) {
		m.failf("a draft is offered: %v, and there is %q", pending, draft)
	}
	if branch {
		if info, _ := m.w.Draft(); len(info.Languages) > 0 {
			m.counts["restoring refused"]++
			var refused *DraftLanguagesError
			if err := m.w.RestoreSeen(info); !errors.As(err, &refused) || !slices.Equal(info.Languages, missing) {
				m.failf("languages %q, want %q, error %v", info.Languages, missing, err)
			}
		} else {
			for _, lang := range missing { // Restoring now would lose what no file has.
				content, _ := os.ReadFile(filepath.Join(m.root, p.ExportDir, string(lang)+".json"))
				for name, text := range want {
					if one := strings.Split(text, `"`); strings.HasPrefix(name, string(lang)+" ") && !strings.Contains(string(content), one[1]) {
						m.failf("%s: %s is only in the draft, but %s is not named", name, text, lang)
					}
				}
			}
		}
		must(m.t, m.w.ChangeProject(m.w.Project(), p.ExportDir, langNames(p.ManagedLanguages)))
		if now, _ := os.ReadFile(path); pending && !bytes.Equal(now, draft) {
			m.failf("the draft is now %q, want %q", now, draft)
		}
	}
	if info, ok := m.w.Draft(); ok {
		m.counts["restored"]++
		err := m.w.RestoreSeen(info)
		if errors.Is(err, ErrDraftIncomplete) {
			// The rules can refuse to repeat a rename or removal. It is told, and every text has
			// to be there all the same.
			m.counts["restored in part"]++
			m.requireTexts(want)
			return
		}
		must(m.t, err)
	}
	m.require(want)
}

func (m *projectModel) step() {
	rows := m.w.Keys(FilterAll, "")
	key := rows[m.rand.IntN(len(rows))].Key
	langs := m.w.Project().ManagedLanguages
	x := expression(m.t, m.w, "x").Var
	action := []string{"text", "text", "text", "empty", "plural", "singular", "create", "remove", "rename", "link", "ignore", "undo", "redo",
		"export", "settings", "settings", "restart", "restart", "branch"}[m.rand.IntN(19)]
	m.n++
	m.log = append(m.log, fmt.Sprintf("%s %q", action, key))
	var err error // Edits that are refused change nothing, which is as good.
	switch action {
	case "text":
		err = m.w.SetText(key, langs[m.rand.IntN(len(langs))], Form(m.rand.IntN(2)), fmt.Sprint("t", m.n))
	case "empty":
		err = m.w.SetText(key, langs[0], FormOne, "")
	case "plural", "singular":
		err = m.w.SetPlural(key, action == "plural")
	case "create":
		err = m.w.CreateKey(engine.Key(fmt.Sprint("made", m.n)), m.n%2 == 0)
	case "remove":
		err = m.w.RemoveUnused([]engine.Key{key})
	case "rename":
		err = m.w.ConfirmRename(typo, corrected, true)
	case "link":
		err = linkShown(m.w, x, engine.Keys{key})
	case "ignore":
		err = ignoreShown(m.w, x)
	case "undo":
		m.w.Undo()
	case "redo":
		err = m.w.Redo()
	case "export":
		seen, e := m.w.CheckExport()
		must(m.t, e)
		must(m.t, m.w.ExportReported(seen))
		m.forget()
	case "settings":
		m.update()
	case "restart", "branch":
		m.restart(action == "branch")
	}
	if err == nil {
		m.counts[action]++
	}
}

// randomProjects keeps the test quick. Raise it after changing drafts, settings or edits.
const randomProjects = 25

// Nothing that the user has done is lost by a restart, by other settings of the project, or by
// a restart with other settings that are put back.
func TestRandomProjects(t *testing.T) {
	counts := map[string]int{}
	for seed := range uint64(randomProjects) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			root := newProject(t, files{"a.go": source(calls("a", corrected), `lokyn.P("p", 2)`, `lokyn.L(x)`),
				"tr/en.json":    `{"a": "A", "` + typo + `": "T", "old": {"One": "1", "Few": "2", "Other": "3"}}`,
				"tr/fr.json":    `{"p": "P"}`,
				"other/en.json": `{"a": "other", "p": {"One": "one", "Other": "many"}}`})
			m := &projectModel{t: t, w: openDraft(t, root, t.TempDir()), rand: rand.New(rand.NewPCG(seed, 1)), root: root,
				gone: map[engine.Key]bool{}, counts: counts}
			for range 40 {
				m.step()
			}
		})
	}
	t.Log(counts)
}
