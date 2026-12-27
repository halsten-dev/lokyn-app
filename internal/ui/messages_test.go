package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/deepl"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

func TestMessages(t *testing.T) {
	general := message(errors.New("odd thing"))
	if !strings.Contains(general, "odd thing") || general == "odd thing" {
		t.Errorf("the general message is %q", general)
	}
	general = strings.ReplaceAll(general, "odd thing", "")
	for _, err := range []error{
		engine.ErrNoProject, engine.ErrChangedOnDisk, engine.ErrExportDir, engine.ErrNoLanguage,
		&engine.LanguageError{Language: "x"}, &engine.LanguageError{Language: "x", Twice: true},
		&engine.DuplicateKeyError{File: "/x/fr.json", Key: "k", Lines: [2]int{2, 4}},
		&engine.DuplicateDecisionError{File: "/x/p.json", Field: "VarsKeysLink", Var: "x", Lines: [2]int{2, 4}},
		workspace.ErrNoDraft, workspace.ErrDraftPending, workspace.ErrDraftIncomplete, workspace.ErrLocked,
		workspace.ErrKeyExists, workspace.ErrKeyEmpty, workspace.ErrNotUnused, workspace.ErrUnknownKey,
		workspace.ErrUnknownExpression, workspace.ErrExpressionChanged, workspace.ErrKeyType, workspace.ErrNotInactive,
		workspace.ErrRenameOutdated, workspace.ErrTextsLost, workspace.ErrUnexported, workspace.ErrNothingToRedo, workspace.ErrNoTranslator,
		workspace.ErrTranslating, workspace.ErrDraftOutdated, workspace.ErrNoLanguage, workspace.ErrClosed, &workspace.DraftLanguagesError{Languages: []engine.Lang{"fr"}},
		deepl.ErrNoKey, deepl.ErrKeyRefused, deepl.ErrQuota, deepl.ErrBusy, deepl.ErrLanguages, deepl.ErrText, deepl.ErrPlaceholder,
		&fs.PathError{Op: "open", Path: "/x", Err: os.ErrNotExist}, &fs.PathError{Op: "open", Path: "/x", Err: os.ErrPermission},
		&notFolderError{"/x"},
	} {
		text := message(err)
		if text == err.Error() || strings.HasPrefix(text, strings.TrimSpace(general)) {
			t.Errorf("%v has no message of its own: %q", err, text)
		}
	}
	// What the error is about must not get lost.
	if text := message(fmt.Errorf("key %q: %w", "welcome", workspace.ErrKeyExists)); !strings.Contains(text, "welcome") {
		t.Errorf("%q does not name the key", text)
	}
}

// Ignoring opens the lock too, but its keys may be needed. So nothing recommends it for that.
func TestLockedDoesNotRecommendIgnoring(t *testing.T) {
	t.Parallel()
	const key = "Unused keys cannot be removed now, because the code may still need them. First confirm a list for each undecided expression, and correct the files that cannot be read."
	if text := message(workspace.ErrLocked); text != key {
		t.Errorf("the message is %q", text)
	}
	for _, lang := range []string{"en", "fr", "de"} {
		content, err := os.ReadFile(filepath.Join(repository, "translations", lang+".json"))
		must(t, err)
		var texts map[string]any
		must(t, json.Unmarshal(content, &texts))
		if text, _ := texts[key].(string); text == "" || strings.Contains(strings.ToLower(text), "ignor") {
			t.Errorf("%s: %q", lang, text)
		}
	}
}

// The files are a mix by then, which matters more than why.
func TestMessageOfAFailedRollback(t *testing.T) {
	t.Parallel()
	denied := &fs.PathError{Op: "remove", Path: "/shop/tr/fr.json", Err: os.ErrPermission}
	text := message(fmt.Errorf("export: %w", &engine.RollbackError{Cause: errors.New("/shop/tr/de.json: disk full"), Files: []engine.NotRestored{
		{Path: "/shop/tr/fr.json", Err: denied}, {Path: "/shop/tr/en.json", Backup: "/shop/tr/.lokyn-backup-1", Err: denied}}}))
	for _, part := range []string{"mix of old and new", "Delete /shop/tr/fr.json", "Copy /shop/tr/.lokyn-backup-1 over /shop/tr/en.json", "disk full", "Your edits are kept", "Details: export: "} {
		if !strings.Contains(text, part) {
			t.Errorf("%q lacks %q", text, part)
		}
	}
}

// What the layers above have added to an error is not dropped.
func TestMessagesKeepTheOuterMeaning(t *testing.T) {
	t.Parallel()
	for _, inner := range []error{
		&fs.PathError{Op: "open", Path: "/x", Err: os.ErrPermission}, &fs.PathError{Op: "open", Path: "/x", Err: os.ErrNotExist},
		&engine.LanguageError{Language: "x"}, &engine.DuplicateKeyError{File: "/x/fr.json", Key: "k"}, &notFolderError{"/x"}, workspace.ErrUnexported, deepl.ErrBusy,
		&workspace.DraftLanguagesError{Languages: []engine.Lang{"fr"}},
		&engine.RollbackError{Cause: errors.New("disk full"), Files: []engine.NotRestored{{Path: "/x", Err: os.ErrPermission}}},
	} {
		if text := message(fmt.Errorf("the draft is not saved: %w", inner)); !strings.Contains(text, "the draft is not saved") {
			t.Errorf("%v: %q", inner, text)
		}
	}
}

// The user has to find both places in the file.
func TestMessagesOfDuplicatesNameThePlaces(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		err   error
		parts []string
	}{
		{&engine.DuplicateKeyError{File: "/x/fr.json", Key: "a\nb", Form: "One", Lines: [2]int{2, 4}}, []string{"/x/fr.json", `"One"`, `"` + oneLine("a\nb") + `"`, "lines 2 and 4", "try again"}},
		{&engine.DuplicateDecisionError{File: "/x/p.json", Field: "VarsKeysLink", Var: `["a.go","f","name(x)"]`, Lines: [2]int{2, 4}},
			[]string{"/x/p.json", "name(x), f, a.go", "VarsKeysLink", "lines 2 and 4", "try again"}},
		{&engine.DuplicateDecisionError{File: "/x/p.json", Field: "VarsIgnored", Var: "x", Lines: [2]int{2, 4}}, []string{"expression x twice", "VarsIgnored"}},
		{&engine.DuplicateDecisionError{File: "/x/p.json", Field: "ExportDir", Lines: [2]int{2, 4}}, []string{"/x/p.json", `"ExportDir"`, "lines 2 and 4", "try again"}},
	} {
		text := message(test.err)
		for _, part := range test.parts {
			if !strings.Contains(text, part) {
				t.Errorf("%q does not name %s", text, part)
			}
		}
		if strings.Contains(text, "\n") {
			t.Errorf("%q has details that say it again", text)
		}
	}
}

func TestLeftOutText(t *testing.T) {
	from := engine.Key("a")
	for want, l := range map[string]workspace.LeftOut{
		`en: "Text"`: {Key: "b", Texts: []engine.Translation{{Lang: "en", OneValue: "Text"}}},
		`"b"`:        {Key: "b"}, "x@1": {Var: "x@1"},
		"now ignores x@1": {Var: "x@1", OfProject: true, Ignored: true}, "has reset x@1": {Var: "x@1", OfProject: true},
		`now links x@1 to these keys: ["a"]. Your own decision took its place`: {Var: "x@1", OfProject: true, Keys: engine.Keys{"a"}},
		`x@1 to these keys: ["a" "b"]`:                                         {Var: "x@1", Keys: engine.Keys{"a", "b"}}, "ignore x@1": {Var: "x@1", Keys: engine.Keys{"a"}, Ignored: true},
		`"a" to "b"`: {Key: "b", RenamedFrom: &from},
		`fr: "Un" / "Autres" / few: "Peu"`: {Key: "b", RenamedFrom: &from, Texts: []engine.Translation{
			{Lang: "fr", IsPlural: true, OneValue: "Un", OtherValue: "Autres", Extra: map[string]string{"few": "Peu"}}}},
	} {
		if text := leftOutText(l); !strings.Contains(text, want) {
			t.Errorf("%q lacks %q", text, want)
		}
	}
}
