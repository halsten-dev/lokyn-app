package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/deepl"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// notFolderError reports a path that is something else than a folder.
type notFolderError struct{ path string }

func (e *notFolderError) Error() string { return e.path + " is not a folder" }

// known tells for each error of the layers below what happened and what to do next. The
// texts are functions because the language is not known yet when this is initialized.
// The first error that matches counts.
var known = []struct {
	err  error
	text func() string
}{
	{engine.ErrNoProject, func() string { return lokyn.L("This folder has no Lokyn project yet. Open it to create one.") }},
	{engine.ErrChangedOnDisk, func() string {
		return lokyn.L("The project's files were changed outside the app. Reload them, or overwrite them with what the app has.")
	}},
	{engine.ErrExportDir, func() string {
		return lokyn.L("Enter a folder inside the project, written relative to it, such as translations.")
	}},
	{engine.ErrNoLanguage, func() string { return lokyn.L("Enter at least one language code, such as en.") }},

	{workspace.ErrNoDraft, func() string {
		return lokyn.L("There are no earlier edits to restore. Go on with the project as it is.")
	}},
	{workspace.ErrDraftPending, func() string {
		return lokyn.L("New edits are not protected yet. First restore or discard the earlier ones.")
	}},
	{workspace.ErrDraftIncomplete, func() string {
		return lokyn.L("Some earlier edits do not fit the project any more and were left out. Look at them and repeat them if you still need them.")
	}},
	{workspace.ErrLocked, func() string {
		return lokyn.L("Unused keys cannot be removed now, because the code may still need them. First confirm a list for the undecided expressions, or ignore them, and correct the files that cannot be read.")
	}},
	{workspace.ErrKeyExists, func() string { return lokyn.L("This key exists already. Choose another name.") }},
	{workspace.ErrKeyEmpty, func() string { return lokyn.L("The key is empty. Enter a text.") }},
	{workspace.ErrNotUnused, func() string {
		return lokyn.L("The program uses this key, so it was not removed. Remove it from the code first.")
	}},
	{workspace.ErrUnknownKey, func() string { return lokyn.L("This key does not exist any more. Choose another one from the list.") }},
	{workspace.ErrUnknownExpression, func() string {
		return lokyn.L("This expression is not in the code any more. Choose another one from the list.")
	}},
	{workspace.ErrExpressionChanged, func() string {
		return lokyn.L("This expression has changed since it was shown, so nothing was decided. Look at it again and then decide.")
	}},
	{workspace.ErrKeyType, func() string {
		return lokyn.L("One is singular and the other plural. Choose another key or change its type.")
	}},
	{workspace.ErrNotInactive, func() string {
		return lokyn.L("The code may still need this link, so it was not deleted. Reset the expression instead.")
	}},
	{workspace.ErrTextsLost, func() string {
		return lokyn.L("The texts of this key have just changed, so its type was not. Look at them and choose again.")
	}},
	{workspace.ErrRenameOutdated, func() string {
		return lokyn.L("The code or the texts have changed, so nothing was renamed. Look at the suggestions again.")
	}},
	{workspace.ErrUnexported, func() string { return lokyn.L("There are edits that are not exported. Export or undo them first.") }},
	{workspace.ErrNothingToRedo, func() string { return lokyn.L("There is nothing to redo. Go on editing.") }},
	{workspace.ErrNoTranslator, noKey},
	{workspace.ErrTranslating, func() string { return lokyn.L("A translation is running. Wait for it or cancel it, and try again.") }},

	{deepl.ErrNoKey, noKey},
	{deepl.ErrKeyRefused, func() string { return lokyn.L("DeepL refused the key. Check it in the settings.") }},
	{deepl.ErrQuota, func() string {
		return lokyn.L("The usage limit of your DeepL account is reached. Raise it there, or wait for the next period.")
	}},
	{deepl.ErrBusy, func() string { return lokyn.L("DeepL is not available at the moment. Try again later.") }},
	{deepl.ErrLanguages, func() string {
		return lokyn.L("DeepL does not translate between these languages. Translate the texts by hand.")
	}},
	{workspace.ErrNoTranslation, func() string {
		return lokyn.L("DeepL gave no translation. Translate the text by hand.")
	}},
	{deepl.ErrText, func() string { return lokyn.L("DeepL cannot translate this text. Translate it by hand.") }},
	{deepl.ErrPlaceholder, func() string {
		return lokyn.L("The translation lost a placeholder and was not used. Translate the text by hand.")
	}},
}

// reason is the first half of message, for where the key is named already.
func reason(err error) string {
	for _, k := range known {
		if errors.Is(err, k.err) {
			return k.text()
		}
	}
	return message(err)
}

func noKey() string { return lokyn.L("There is no DeepL key. Enter one in the settings.") }

// message tells the user what happened and what to do next. Every error that is shown
// goes through it.
func message(err error) string {
	var language *engine.LanguageError
	if errors.As(err, &language) {
		if language.Twice {
			return fmt.Sprintf(lokyn.L(`"%s" is in the list twice. Remove one.`), language.Language)
		}
		return fmt.Sprintf(lokyn.L(`"%s" is not a language code. Use one such as en or pt-BR.`), language.Language)
	}
	var folder *notFolderError
	if errors.As(err, &folder) {
		return fmt.Sprintf(lokyn.L("%s is not a folder. Choose the folder of your program."), folder.path)
	}
	for _, k := range known {
		if !errors.Is(err, k.err) {
			continue
		}
		if err.Error() == k.err.Error() {
			return k.text()
		}
		return k.text() + "\n" + detail(err) // It names the key or the file.
	}
	var path *fs.PathError
	if errors.As(err, &path) {
		switch {
		case errors.Is(path, fs.ErrNotExist):
			return fmt.Sprintf(lokyn.L("%s does not exist. It may have been moved or deleted, or its drive is not connected."), path.Path)
		case errors.Is(path, fs.ErrPermission):
			return fmt.Sprintf(lokyn.L("You are not allowed to use %s. Change its permissions and try again."), path.Path)
		}
	}
	return lokyn.L("That did not work. Correct the cause and try again.") + "\n" + detail(err)
}

// detail quotes an error in the words of the layers below, which are English.
func detail(err error) string { return fmt.Sprintf(lokyn.L("Details: %s"), err) }

// translatedText tells what a translation job did.
func translatedText(result workspace.TranslateResult, err error) string {
	n := result.Translated
	kept := lokyn.L("No text was changed.")
	if n > 0 {
		kept = fmt.Sprintf(lokyn.P("%d translated texts are kept.", n), n)
	}
	var text string
	switch {
	case errors.Is(err, context.Canceled):
		text = lokyn.L("The translation was cancelled.") + " " + kept
	case err != nil:
		text = message(err) + "\n" + kept
	case n == 0 && len(result.Rejected) == 0:
		text = lokyn.L("There was nothing to translate.")
	case n == 0:
		text = kept
	default:
		text = fmt.Sprintf(lokyn.P("%d texts were translated. Look through them, and undo if you do not want them.", n), n)
	}
	if rejected := len(result.Rejected); rejected > 0 {
		text += "\n" + fmt.Sprintf(lokyn.P("%d keys were not translated:", rejected), rejected)
	}
	return text
}

// brokenText names the source files that could not be read. A folder that cannot be
// scanned at all has a message of its own.
func brokenText(broken []engine.BrokenFile) string {
	const most = 5
	broken = slices.DeleteFunc(broken, func(b engine.BrokenFile) bool { return b.File == "." })
	if len(broken) == 0 {
		return ""
	}
	text := lokyn.L("Some source files cannot be read, so keys may be missing here and unused keys cannot be removed. Correct these files:")
	for i, b := range broken {
		if i == most {
			rest := len(broken) - most
			return text + "\n" + fmt.Sprintf(lokyn.P("and %d more", rest), rest)
		}
		text += "\n• " + b.File + "\n   " + detail(b.Err)
	}
	return text
}

// leaveMessage tells what would be lost by leaving a project.
func leaveMessage(q *leaveQuestion) string {
	text := fmt.Sprintf(lokyn.L("%s was not closed, because its edits that are not exported could not be saved for later. If you leave anyway, these edits are lost."), q.name) +
		"\n" + detail(q.err)
	var lists *unconfirmedError
	if errors.As(q.err, &lists) {
		n := len(lists.expressions)
		text = fmt.Sprintf(lokyn.P("%s was not closed, because you changed the key lists of %d expressions without confirming them. If you leave anyway, these changes are lost. All other edits are kept.", n), q.name, n) +
			"\n" + someLines(lists.expressions)
	}
	if q.created != "" {
		text = fmt.Sprintf(lokyn.L("The new project in %s was created."), q.created) + "\n" + text
	}
	return text
}

// someLines lists texts, but not very many.
func someLines(texts []string) string {
	const most = 5
	rest := len(texts) - most
	if rest > 0 {
		texts = texts[:most]
	}
	text := "• " + strings.Join(texts, "\n• ")
	if rest > 0 {
		text += "\n" + fmt.Sprintf(lokyn.P("and %d more", rest), rest)
	}
	return text
}

// noDraftsText warns that nothing is saved for later, or is empty.
func (a *App) noDraftsText() string {
	if a.config.StateDir != "" {
		return ""
	}
	return lokyn.L("Edits that are not exported are not protected, because your user folder was not found. Export often.")
}

// leftOutText describes an edit that could not be restored.
func leftOutText(l workspace.LeftOut) string {
	switch {
	case l.RenamedFrom != nil:
		text := fmt.Sprintf(lokyn.L(`The new name of a key, from "%s" to "%s"`), *l.RenamedFrom, l.Key)
		for _, t := range l.Texts {
			text += fmt.Sprintf("\n   %s: \"%s\"", t.Lang, t.OneValue)
			if t.IsPlural {
				text += fmt.Sprintf(" / \"%s\"", t.OtherValue)
			}
			for _, form := range slices.Sorted(maps.Keys(t.Extra)) {
				text += fmt.Sprintf(" / %s: \"%s\"", form, t.Extra[form])
			}
		}
		return text
	case l.Var != "":
		return fmt.Sprintf(lokyn.L("The removal of the link of %s"), l.Var)
	}
	return fmt.Sprintf(lokyn.L(`The removal of the key "%s"`), l.Key)
}
