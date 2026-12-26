package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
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
	gone   map[engine.Key]bool // Keys that need not be there while, or once, they have no text.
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

// requireNamed is require for a draft that did not fit: every form of a text and every decision
// is there, or among what was left out. Texts that someone else moved to other keys count.
func (m *projectModel) requireNamed(want map[string]string, outside bool) {
	m.t.Helper()
	got, left := m.shown(), fmt.Sprint(m.w.LeftOut())
	all := ""
	if outside {
		all = fmt.Sprint(slices.Collect(maps.Values(got)))
	}
	for name, text := range want {
		kind, rest, _ := strings.Cut(name, " ")
		switch {
		case kind == "key" || got[name] == text:
		case kind == "expression":
			if !strings.Contains(left, "link of "+string(expression(m.t, m.w, rest).Var)) {
				m.failf("%s: %s, want %s; left out %s", name, got[name], text, left)
			}
		default:
			for i, form := range strings.Split(text, `"`) {
				if i%2 == 1 && !strings.Contains(all, `"`+form+`"`) && !strings.Contains(got[name], `"`+form+`"`) && !strings.Contains(left, `"`+form+`"`) && form != "" {
					m.failf("%s: %s, want %s; left out %s", name, got[name], text, left)
				}
			}
		}
	}
}

// outside decides about x and renames a key in the files, as someone else would.
func (m *projectModel) outside(dir string) {
	keys := engine.Keys{"a", corrected, typo, "old", "a2"}
	if old := keys[m.rand.IntN(4)]; m.rand.IntN(2) == 0 {
		all, err := filepath.Glob(filepath.Join(m.root, dir, "*.json"))
		must(m.t, err)
		for _, path := range all {
			content, err := os.ReadFile(path)
			must(m.t, err)
			if bytes.Contains(content, []byte(`"`+string(old)+`2":`)) {
				continue // The other text would be gone.
			}
			must(m.t, os.WriteFile(path, bytes.Replace(content, []byte(`"`+string(old)+`":`), []byte(`"`+string(old)+`2":`), 1), 0o600))
		}
		keys = engine.Keys{old + "2"}
	}
	decide(m.t, m.root, func(p *engine.Project, vars map[string]engine.DiscoveredVar, all engine.DiscoveredVars) {
		switch m.rand.IntN(6) {
		case 0:
			p.ResetVariable(vars["x"].Var)
		case 1:
			p.IgnoreVariable(vars["x"], all)
		case 2:
		default:
			must(m.t, p.LinkVariable(vars["x"], all, keys[m.rand.IntN(len(keys)):][:1]))
		}
	})
}

// requireDecided goes through every step after a restore. x may count as settled only with the
// decision of the user, if nobody else has changed it, and only when the texts are where they
// were then. In the files, or if the user did not touch it, the project's decision counts.
func (m *projectModel) requireDecided(mine, was, theirs *decision, touched bool) {
	m.t.Helper()
	v := expression(m.t, m.w, "x").Var
	final, end := m.w.current, m.shown()
	conflict := touched && !sameLink(was, theirs) && !sameLink(mine, theirs)
	if conflict {
		m.counts["decided by both"]++
	}
	walk(m.t, m.w, func(start bool) {
		d := expression(m.t, m.w, "x")
		now := m.w.current.links.decision(v)
		m.counts["states checked"]++
		switch {
		case start || !touched && sameLink(now, theirs):
		case !isSettled(d):
		case conflict || !sameLink(now, mine) || mine.Fingerprint == "":
			m.failf("x is settled with %+v; the user had %+v, the project %+v and before %+v", now, mine, theirs, was)
		case !d.Ignored:
			for _, key := range d.Keys {
				if e, last := m.w.current.keys[key], final.keys[key]; last != nil && last.hasText() && (e == nil || !e.hasText()) {
					m.failf("x is settled with %q, which has no text yet", key)
				}
			}
		}
		if seen := report(m.t, m.w); conflict && !start && (m.w.removalLock() == Unlocked || !seen.NeedsConfirmation()) {
			m.failf("nothing asks about x, which both have decided: %+v", now)
		}
	})
	if now := m.shown(); !maps.Equal(now, end) {
		m.failf("after every step is repeated: %v, want %v", now, end)
	}
}

// untouched returns the texts of the project that the pending draft holds too, but not as edits.
func (m *projectModel) untouched() map[string]string {
	draft, all := m.w.draft.pending, map[string]string{}
	for name, text := range m.shown() {
		lang, key, _ := strings.Cut(name, " ")
		_, carried := draft.Carried[engine.Key(key)][engine.Lang(lang)]
		if carried && !slices.ContainsFunc(draft.Keys, func(e keyEdit) bool {
			return e.Key == engine.Key(key) || e.RenamedFrom != nil && *e.RenamedFrom == engine.Key(key)
		}) {
			all[name] = text
		}
	}
	return all
}

// countLeftOut tells why something new was left out.
func (m *projectModel) countLeftOut(before []LeftOut) {
	for _, l := range m.w.LeftOut() {
		if slices.ContainsFunc(before, func(other LeftOut) bool { return reflect.DeepEqual(l, other) }) {
			continue
		}
		why := "texts displaced"
		switch {
		case l.RenamedFrom != nil:
			row, _, there := m.w.row(*l.RenamedFrom)
			why = fmt.Sprintf("rename refused: old key there %v, unused %v", there, row.Unused)
		case l.Var != "":
			why = "decision not repeated"
		case len(l.Texts) == 0:
			why = fmt.Sprintf("removal refused: locked %v", m.w.removalLock() != Unlocked)
		}
		m.counts[why]++
	}
}

func (m *projectModel) forget() {
	for _, row := range m.w.Keys(FilterAll, "") {
		d, _ := m.w.Key(row.Key)
		if e := m.w.current.keys[row.Key]; !slices.ContainsFunc(d.Translations, hasText) || e != nil && e.manual {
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
// then, and the user puts them back before restoring. If outside is true, someone else has
// worked on the files.
func (m *projectModel) restart(branch, outside bool) {
	want, p, before := m.shown(), m.w.Project(), m.w.LeftOut()
	x := expression(m.t, m.w, "x").Var
	mine, was := m.w.current.links.decision(x), m.w.saved.links.decision(x)
	along := false // Whether texts of another folder came along.
	flush(m.t, m.w)
	path := m.w.draft.path
	m.w.Abandon()
	draft, _ := os.ReadFile(path)
	var missing []engine.Lang
	if outside {
		m.outside(p.ExportDir)
	}
	if branch {
		dir, langs := p.ExportDir, slices.Clone(p.ManagedLanguages)
		if n := m.rand.IntN(5); n > 0 {
			dir = []string{"away", "away", "tr", "other"}[n-1]
			along = dir != "away" && dir != p.ExportDir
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
		theirs := m.w.current.links.decision(x)
		touched := slices.ContainsFunc(m.w.draft.pending.Links, func(l linkEdit) bool { return l.Var == x })
		newer := m.untouched()
		err := m.w.RestoreSeen(info)
		if now := m.shown(); err == nil || errors.Is(err, ErrDraftIncomplete) {
			for name, text := range newer {
				if now[name] != text {
					m.failf("%s: %s, but the project had %s, which the user did not edit", name, now[name], text)
				}
			}
		}
		if err == nil || errors.Is(err, ErrDraftIncomplete) {
			m.requireDecided(mine, was, theirs, touched)
		}
		if !touched && outside { // Nothing of the user's is lost.
			want["expression x"] = m.shown()["expression x"]
		}
		if errors.Is(err, ErrDraftIncomplete) {
			// The rules can refuse to repeat a rename or removal, or there are other texts.
			m.counts["restored in part"]++
			m.countLeftOut(before)
			m.requireNamed(want, outside)
			return
		}
		must(m.t, err)
	} else if outside {
		return
	}
	if along || outside { // With keys that were not there before.
		m.requireNamed(want, outside)
		return
	}
	m.require(want)
}

func (m *projectModel) step() {
	rows := m.w.Keys(FilterAll, "")
	key := rows[m.rand.IntN(len(rows))].Key
	langs := m.w.Project().ManagedLanguages
	x := expression(m.t, m.w, "x").Var
	action := []string{"text", "text", "text", "empty", "plural", "singular", "create", "remove", "rename", "link", "ignore", "reset", "undo", "redo",
		"export", "settings", "settings", "restart", "restart", "branch", "outside"}[m.rand.IntN(21)]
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
	case "reset":
		err = resetShown(m.w, x)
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
	case "restart", "branch", "outside":
		m.restart(action == "branch", action == "outside")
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
			if seed%2 == 1 {
				link(t, root, "x", typo) // Which has to change before the rename.
			}
			m := &projectModel{t: t, w: openDraft(t, root, t.TempDir()), rand: rand.New(rand.NewPCG(seed, 1)), root: root,
				gone: map[engine.Key]bool{}, counts: counts}
			for range 40 {
				m.step()
			}
		})
	}
	t.Log(counts)
}
