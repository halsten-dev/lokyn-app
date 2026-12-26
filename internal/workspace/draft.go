package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/userfile"
)

var (
	ErrNoDraft = errors.New("there is no recovery copy")
	// ErrDraftPending is in the DraftError while edits are not protected.
	ErrDraftPending = errors.New("new edits are not saved for recovery until the earlier recovery copy is restored or discarded")
	// ErrDraftIncomplete names the parts of a draft that could not be restored.
	ErrDraftIncomplete = errors.New("a part of the recovery copy does not fit the project any more")

	// ErrDraftOutdated refuses to restore a draft over other files than the user has seen.
	ErrDraftOutdated = errors.New("the project's files have changed since the recovery copy was shown")

	errNoDraftDir = errors.New("there is no folder for recovery copies; export the edits first")
)

const (
	draftVersion = 1
	// draftDelay is how long after an edit its draft is written. It is not extended
	// by more edits, so that typing on does not put it off.
	draftDelay = time.Second
)

// draftFile is a recovery draft: the edits that are not exported.
type draftFile struct {
	Version int
	Project string // The folder, to notice a draft that is not for this project.
	SavedAt time.Time
	// Files holds the hashes of the project's files that the edits were made on, by
	// path relative to the project.
	Files map[string]string
	edits
	// Carried holds the texts that the edits were made on but no file holds.
	Carried engine.KeyLangMap `json:",omitempty"`
	// LeftOut is what could not be restored from the drafts before.
	LeftOut []LeftOut `json:",omitempty"`
}

// DraftInfo describes the draft of an earlier session.
type DraftInfo struct {
	SavedAt      time.Time
	FilesChanged bool // The project's files are not those that the edits were made on.
	// Languages holds those that the draft has texts in, but that the project does not manage
	// any more. The draft cannot be restored before they are added.
	Languages []engine.Lang

	Files string // Identifies what the project's files hold.
}

// DraftLanguagesError refuses to restore a draft for DraftInfo.Languages.
type DraftLanguagesError struct{ Languages []engine.Lang }

func (e *DraftLanguagesError) Error() string {
	return fmt.Sprintf("the recovery copy has texts in %q, which the project does not manage any more; "+
		"add these languages in the project settings first, or discard the recovery copy", e.Languages)
}

// draftKeeper keeps the draft up to date with the edits.
type draftKeeper struct {
	// working is held while the draft file is used, and taken before mu.
	working sync.Mutex

	// The rest is guarded by mu.
	path    string // Empty if there are no drafts.
	project string
	timer   *time.Timer
	closed  bool
	// pending is what an earlier session left, until the user decides about it. The
	// file stays as it is until then.
	pending *draftFile
	// blocked means that the file belongs to someone else and must stay as it is.
	blocked  bool
	foundErr error // About what was there when the project was opened.
	writeErr error
	synced   version // What the file is up to date with.
	// discarded is the state whose draft the user discarded, until the next edit.
	discarded *state
	// leftOut is what RestoreDraft could not apply, now or before. It stays in the
	// draft until the user exports or drops the edits. Nil if there is nothing.
	leftOut *[]LeftOut
}

// version identifies the content of a draft.
type version struct {
	current, saved, base *state
	links                *links // Scans replace them inside the state.
	leftOut              *[]LeftOut
}

func (w *Workspace) version() version {
	return version{w.current, w.saved, w.base, w.current.links, w.draft.leftOut}
}

func (d *draftKeeper) stopTimer() {
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
}

// findDraft looks for the draft of an earlier session. Whatever is wrong with it does
// not stop the project from opening.
func (w *Workspace) findDraft() {
	if w.options.DraftDir == "" {
		return
	}
	d := &w.draft
	// The same project can be opened by several paths.
	d.project = w.root
	if real, err := filepath.EvalSymlinks(w.root); err == nil {
		d.project = real
	}
	hash := sha256.Sum256([]byte(d.project))
	d.path = filepath.Join(w.options.DraftDir, hex.EncodeToString(hash[:])+".json")
	d.synced = w.version()
	d.pending, d.blocked, d.foundErr = d.look()
}

// look reads the draft file. If the file must stay as it is, blocked is true.
func (d *draftKeeper) look() (pending *draftFile, blocked bool, problem error) {
	content, err := os.ReadFile(d.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, fmt.Errorf("recovery copy: %w; unexported edits are not saved for recovery until the file can be read", err)
	}
	// The version decides how to read the rest.
	var head struct{ Version int }
	var draft draftFile
	err = json.Unmarshal(content, &head)
	if err == nil && head.Version > draftVersion {
		return nil, true, fmt.Errorf("recovery copy %s was written by a newer version of the app; open the project with that one. "+
			"Until then, unexported edits are not saved for recovery", d.path)
	}
	if err == nil {
		err = json.Unmarshal(content, &draft)
	}
	if err == nil && head.Version != draftVersion {
		err = errors.New("it has no known version")
	}
	if err != nil {
		blocked, err = d.setAside(err)
		return nil, blocked, err
	}
	if draft.Project != d.project {
		return nil, true, fmt.Errorf("recovery copy %s is for another project, %s; move it away to have unexported edits saved for recovery", d.path, draft.Project)
	}
	return &draft, false, nil
}

// setAside keeps a corrupt draft, from which some text can perhaps still be read, but
// makes way for the next one. If it cannot, blocked is true.
func (d *draftKeeper) setAside(reason error) (blocked bool, problem error) {
	kept, err := d.unusedName()
	if err == nil {
		err = os.Rename(d.path, kept)
	}
	if err != nil {
		return true, fmt.Errorf("recovery copy %s is corrupt (%w) and cannot be moved: %w; move it away to have unexported edits saved for recovery",
			d.path, reason, err)
	}
	return false, fmt.Errorf("recovery copy is corrupt and cannot be restored: %w; it is kept in %s", reason, kept)
}

// unusedName returns the name to keep a draft under that is set aside. It never is one of a
// file that is there, which can be the only copy of something.
func (d *draftKeeper) unusedName() (string, error) {
	base := strings.TrimSuffix(d.path, ".json") + ".corrupt"
	name := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			return name, nil
		} else if err != nil {
			return "", err
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}

// DraftBlocked reports whether no edit is protected because of a file that is there in place
// of the draft. RetryDraft and SetDraftAside can change that.
func (w *Workspace) DraftBlocked() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.draft.blocked
}

// RetryDraft looks for the draft of an earlier session again, if that was not possible when
// the project was opened. The error is that of DraftError if it still is not. With edits it
// is ErrUnexported, since the earlier ones come first.
func (w *Workspace) RetryDraft() error {
	d := &w.draft
	err := func() error {
		d.working.Lock()
		defer d.working.Unlock()
		allowed := func() error {
			if w.current != w.saved {
				return fmt.Errorf("%w; export or undo them before looking for the recovery copy", ErrUnexported)
			}
			return nil
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		if !d.blocked || d.closed {
			return nil
		}
		if err := allowed(); err != nil {
			return err
		}
		w.mu.Unlock()
		pending, blocked, problem := d.look()
		w.mu.Lock()
		if err := allowed(); err != nil && pending != nil {
			return err // It stays where it is.
		}
		d.pending, d.blocked, d.foundErr, d.synced = pending, blocked, problem, version{}
		w.scheduleDraft()
		return problem
	}()
	w.notify()
	return err
}

// SetDraftAside renames the file that blocks the draft, whatever it is, so that edits are
// protected from now on. It deletes nothing, since nobody knows what is in it, and returns
// the new name, or "" if there was nothing to rename.
func (w *Workspace) SetDraftAside() (kept string, err error) {
	d := &w.draft
	kept, err = func() (string, error) {
		d.working.Lock()
		defer d.working.Unlock()
		if !w.DraftBlocked() {
			return "", nil
		}
		kept, err := d.unusedName()
		if err != nil {
			return "", fmt.Errorf("recovery copy: %w; check the folder and try again", err)
		}
		if err := os.Rename(d.path, kept); errors.Is(err, fs.ErrNotExist) {
			kept = ""
		} else if err != nil {
			return "", fmt.Errorf("recovery copy: %w; move the file away yourself, then try again", err)
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		d.blocked, d.foundErr, d.synced = false, nil, version{}
		w.scheduleDraft()
		return kept, nil
	}()
	w.notify()
	return kept, err
}

// DraftError tells what is wrong with the recovery draft, or nil: one that could not be
// used when the project was opened, or why the latest edits are not saved for recovery.
// Neither stops any work. OnChange tells when this changes.
func (w *Workspace) DraftError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return errors.Join(w.draft.foundErr, w.draft.writeErr)
}

// Draft describes the draft that an earlier session left, if there is one. It waits
// for RestoreDraft or DiscardDraft, whatever else happens. New edits have no draft
// until then, so ask the user first.
func (w *Workspace) Draft() (DraftInfo, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.draftInfo()
}

func (w *Workspace) draftInfo() (DraftInfo, bool) {
	pending := w.draft.pending
	if pending == nil {
		return DraftInfo{}, false
	}
	files := w.fileHashes(w.stamps)
	return DraftInfo{
		SavedAt:      pending.SavedAt,
		FilesChanged: !maps.Equal(pending.Files, files),
		Languages:    pending.languagesBeyond(w.project.ManagedLanguages),
		Files:        fmt.Sprint(files), // In the order of the names.
	}, true
}

// languagesBeyond returns the languages of the texts in the draft that are not in langs.
func (d *draftFile) languagesBeyond(langs []engine.Lang) []engine.Lang {
	missing := make(map[engine.Lang]bool)
	add := func(lang engine.Lang) {
		if !slices.Contains(langs, lang) {
			missing[lang] = true
		}
	}
	for _, key := range d.Keys {
		for _, t := range key.Texts {
			if t.Text != nil {
				add(t.Lang)
			}
		}
	}
	for _, byLang := range d.Carried {
		for lang := range byLang {
			add(lang)
		}
	}
	return slices.Sorted(maps.Keys(missing))
}

func (w *Workspace) fileHashes(stamps engine.Stamps) map[string]string {
	hashes := make(map[string]string, len(stamps))
	for path, stamp := range stamps {
		hashes[w.relative(path)] = hex.EncodeToString(stamp[:])
	}
	return hashes
}

// RestoreDraft applies the draft of an earlier session on top of the current files, as
// unexported edits that can be undone. Only what the draft touched is replaced. A
// removal stays out if the key is needed or its texts have changed since, or while
// removal is locked. Then the error is ErrDraftIncomplete and names what was left out,
// while the rest is restored. LeftOut has those parts until the edits are exported,
// reloaded or discarded, also after another crash: then this error comes again.
//
// With any other error nothing changes: ErrNoDraft if there is none, ErrUnexported if
// there are other edits, ErrTranslating while a translation runs, and a
// DraftLanguagesError if the project lacks a language.
func (w *Workspace) RestoreDraft() error { return w.restore(func() error { return nil }) }

// RestoreSeen is RestoreDraft for a user who has seen the draft as Draft returned it. If the
// project's files or languages are others by now, nothing changes and the error is
// ErrDraftOutdated. What the disk holds is not looked at: call CheckDisk before.
func (w *Workspace) RestoreSeen(seen DraftInfo) error {
	return w.restore(func() error {
		if now, _ := w.draftInfo(); !reflect.DeepEqual(now, seen) {
			return fmt.Errorf("%w; nothing was restored", ErrDraftOutdated)
		}
		return nil
	})
}

// restore is RestoreDraft if allowed agrees, which is called with mu.
func (w *Workspace) restore(allowed func() error) error {
	return w.change(func() (bool, error) {
		pending := w.draft.pending
		switch {
		case w.translating:
			return false, ErrTranslating
		case pending == nil:
			return false, ErrNoDraft
		// Texts that came along with a change of the folder are no edit.
		case w.current != w.saved && !diff(w.base, w.current, w.project.ManagedLanguages, nil).empty():
			return false, fmt.Errorf("%w; export or undo them before restoring the recovery copy", ErrUnexported)
		}
		if err := allowed(); err != nil {
			return false, err
		}
		if missing := pending.languagesBeyond(w.project.ManagedLanguages); len(missing) > 0 {
			return false, &DraftLanguagesError{missing}
		}
		left := slices.Clone(pending.LeftOut)
		for _, l := range append(w.carry(pending), w.apply(pending.edits)...) {
			if !slices.ContainsFunc(left, func(other LeftOut) bool { return reflect.DeepEqual(l, other) }) {
				left = append(left, l)
			}
		}
		// The file stays until the next one replaces it, or removes it if every edit
		// is in the files already.
		w.draft.pending, w.draft.synced = nil, version{}
		if len(left) == 0 {
			return true, nil
		}
		w.draft.leftOut = &left
		names := make([]string, len(left))
		for i, l := range left {
			names[i] = l.String()
		}
		return true, fmt.Errorf("%w: %s; the rest is restored. Look at these yourself", ErrDraftIncomplete, strings.Join(names, "; "))
	})
}

// LeftOut returns the parts of restored drafts that could not be applied.
func (w *Workspace) LeftOut() []LeftOut {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.leftOut()
}

func (w *Workspace) leftOut() []LeftOut {
	if w.draft.leftOut == nil {
		return nil
	}
	left := make([]LeftOut, len(*w.draft.leftOut))
	for i, l := range *w.draft.leftOut {
		left[i] = l.clone()
	}
	return left
}

// carry brings back the texts that came along to a folder without files, for the
// languages that still have none. They are no edit, so there is no way back to before. A
// file counts more, and so do other texts that came along since: they can be newer. The
// result has what the draft held instead, as far as the edits that follow do not cover it.
func (w *Workspace) carry(draft *draftFile) (left []LeftOut) {
	next := &state{keys: maps.Clone(w.base.keys), links: w.base.links}
	carried, displaced := false, make(map[engine.Key][]engine.Translation)
	for _, key := range slices.Sorted(maps.Keys(draft.Carried)) {
		for _, lang := range w.project.ManagedLanguages {
			t, ok := draft.Carried[key][lang]
			now := w.base.keys[key].textIn(lang)
			switch {
			case !ok || sameText(&t, now):
			case !slices.Contains(w.present, lang) && (now == nil || !hasText(*now)):
				next.keys[key] = next.keys[key].withText(t)
				carried = true
			default:
				if name, lost := draft.lostText(key, t, now); hasText(lost) {
					displaced[name] = append(displaced[name], lost)
				}
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(displaced)) {
		left = append(left, LeftOut{Key: key, Texts: displaced[key]})
	}
	if carried {
		w.current, w.base, w.undo, w.redo, w.typing = next, next, nil, nil, nil
	}
	return left
}

// lostText returns what the user had of the carried text t of key, and the key that had it, if
// the edits do not bring all of it back over now. Else the text is empty.
func (d *draftFile) lostText(key engine.Key, t engine.Translation, now *engine.Translation) (engine.Key, engine.Translation) {
	for _, e := range d.Keys {
		if e.Key != key && (e.RenamedFrom == nil || *e.RenamedFrom != key) {
			continue
		}
		for _, edit := range e.Texts {
			switch {
			case edit.Lang != t.Lang:
			case edit.Text == nil || sameText(mergeText(edit.Loaded, edit.Text, now), edit.Text):
				return e.Key, engine.Translation{}
			default:
				return e.Key, *edit.Text
			}
		}
	}
	return key, t
}

// carriedTexts returns the texts of base that saved does not have.
func carriedTexts(saved, base *state, langs []engine.Lang) engine.KeyLangMap {
	texts := make(engine.KeyLangMap)
	for key, e := range base.keys {
		for _, lang := range langs {
			if t := e.textIn(lang); t != nil && !sameText(t, saved.keys[key].textIn(lang)) {
				if texts[key] == nil {
					texts[key] = make(map[engine.Lang]engine.Translation)
				}
				texts[key][lang] = *t
			}
		}
	}
	return texts
}

// DiscardDraft removes the draft, be it of an earlier session or of the current edits.
// Those stay, but have no draft until the next one. A draft of a newer version of the
// app stays, but Close then succeeds.
func (w *Workspace) DiscardDraft() error {
	d := &w.draft
	err := func() error {
		d.working.Lock()
		defer d.working.Unlock()
		w.mu.Lock()
		if d.path == "" || d.blocked {
			d.discarded = w.current
			w.mu.Unlock()
			return nil
		}
		d.stopTimer()
		d.leftOut = nil
		discarded := w.version()
		w.mu.Unlock()

		if err := removeDraft(d.path); err != nil {
			return err
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		d.pending, d.synced, d.writeErr = nil, discarded, nil
		d.discarded = discarded.current
		return nil
	}()
	w.notify()
	return err
}

var removeFile = os.Remove // Replaced by tests, to do something meanwhile.

func removeDraft(path string) error {
	err := removeFile(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) { // Its folder is none any more.
		return nil
	}
	if err != nil {
		return fmt.Errorf("removing the recovery copy: %w; delete the file", err)
	}
	return nil
}

// scheduleDraft has the draft brought up to date soon if it is not. Called with mu.
func (w *Workspace) scheduleDraft() {
	d := &w.draft
	if d.discarded != w.current {
		d.discarded = nil
	}
	if d.path == "" || d.closed || d.timer != nil || d.discarded != nil || d.synced == w.version() {
		return
	}
	d.timer = time.AfterFunc(draftDelay, func() {
		if changed, _ := w.syncDraft(true); changed {
			w.notify()
		}
	})
}

// draftIsCurrent reports whether no edit would be lost by closing now. Called with mu.
func (w *Workspace) draftIsCurrent() bool {
	d := &w.draft
	switch {
	case d.discarded == w.current:
		return true
	case d.path == "" || d.blocked:
		return w.current == w.saved
	}
	return d.synced == w.version()
}

// syncDraft writes the draft of the current edits, or removes it if there are none. It
// reports whether that made a difference to DraftError. It does nothing any more once the
// project is closed.
func (w *Workspace) syncDraft(background bool) (changed bool, err error) {
	d := &w.draft
	d.working.Lock()
	defer d.working.Unlock()

	w.mu.Lock()
	if background {
		d.timer = nil // Edits from here on need another one.
	}
	now := w.version()
	if d.closed || d.discarded == w.current || d.synced == now {
		w.mu.Unlock()
		return false, nil
	}
	d.discarded = nil
	if d.path == "" {
		defer w.mu.Unlock()
		if w.current != w.saved && !background {
			return false, errNoDraftDir
		}
		return false, nil
	}
	if d.blocked {
		defer w.mu.Unlock()
		if w.current != w.saved {
			return false, d.foundErr // DraftError has it already.
		}
		return false, nil
	}
	current, saved, base := *w.current, *w.saved, *w.base // Scans change the links in the originals.
	used := w.usages().keys                               // Never changed once it is complete.
	pending, langs := d.pending != nil, w.project.ManagedLanguages
	draft := draftFile{Version: draftVersion, Project: d.project, SavedAt: time.Now().UTC(), Files: w.fileHashes(w.stamps)}
	w.mu.Unlock()

	if now.current != now.base {
		draft.edits = diff(&base, &current, langs, used)
	}
	if now.base != now.saved {
		draft.Carried = carriedTexts(&saved, &base, langs)
	}
	if now.leftOut != nil {
		draft.LeftOut = *now.leftOut
	}
	nothing := draft.edits.empty() && len(draft.Carried) == 0 && len(draft.LeftOut) == 0
	switch {
	case pending && nothing:
	case pending:
		err = ErrDraftPending
	case nothing:
		err = removeDraft(d.path)
	default:
		err = d.write(draft)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if err == nil {
		d.synced = now
	}
	changed = (err == nil) != (d.writeErr == nil)
	d.writeErr = err
	return changed, err
}

// SaveDraft brings the recovery draft up to date now, not a moment after the last edit.
// The error tells why edits are not protected, as Close does.
func (w *Workspace) SaveDraft() error {
	changed, err := w.syncDraft(false)
	if changed {
		w.notify()
	}
	return err
}

func (d *draftKeeper) write(draft draftFile) error {
	content, err := json.Marshal(draft)
	if err == nil {
		err = userfile.Write(d.path, content)
	}
	if err != nil {
		return fmt.Errorf("saving unexported edits for recovery: %w; check the folder, or export soon", err)
	}
	return nil
}
