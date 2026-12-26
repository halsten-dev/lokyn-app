package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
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
		workspace.ErrNoDraft, workspace.ErrDraftPending, workspace.ErrDraftIncomplete, workspace.ErrLocked,
		workspace.ErrKeyExists, workspace.ErrKeyEmpty, workspace.ErrNotUnused, workspace.ErrUnknownKey,
		workspace.ErrUnknownExpression, workspace.ErrExpressionChanged, workspace.ErrKeyType, workspace.ErrNotInactive,
		workspace.ErrRenameOutdated, workspace.ErrTextsLost, workspace.ErrUnexported, workspace.ErrNothingToRedo, workspace.ErrNoTranslator,
		workspace.ErrTranslating,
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

func TestLeftOutText(t *testing.T) {
	from := engine.Key("a")
	for want, l := range map[string]workspace.LeftOut{
		`"b"`: {Key: "b"}, "x@1": {Var: "x@1"},
		`"a" to "b"`: {Key: "b", RenamedFrom: &from},
		`fr: "Un" / "Autres" / few: "Peu"`: {Key: "b", RenamedFrom: &from, Texts: []engine.Translation{
			{Lang: "fr", IsPlural: true, OneValue: "Un", OtherValue: "Autres", Extra: map[string]string{"few": "Peu"}}}},
	} {
		if text := leftOutText(l); !strings.Contains(text, want) {
			t.Errorf("%q lacks %q", text, want)
		}
	}
}
