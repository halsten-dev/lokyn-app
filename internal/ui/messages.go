package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strconv"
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
	{workspace.ErrDraftOutdated, func() string {
		return lokyn.L("The project's files have changed, so nothing was restored. Look at the question again.")
	}},
	{workspace.ErrNoLanguage, func() string { return lokyn.L("The project has no language. Add one in the project settings.") }},
	{workspace.ErrDraftPending, func() string {
		return lokyn.L("New edits are not protected yet. First restore or discard the earlier ones.")
	}},
	{workspace.ErrDraftIncomplete, func() string {
		return lokyn.L("Some earlier edits do not fit the project any more and were left out. Look at them and repeat them if you still need them.")
	}},
	{workspace.ErrLocked, func() string {
		return lokyn.L("Unused keys cannot be removed now, because the code may still need them. First confirm a list for each undecided expression, and correct the files that cannot be read.")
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
	{workspace.ErrClosed, func() string {
		return lokyn.L("The project was closed before this change, so nothing was changed. Open it again and repeat the change.")
	}},
	{workspace.ErrUnexported, func() string { return lokyn.L("There are edits that are not exported. Export or undo them first.") }},
	{workspace.ErrEditsChanged, func() string {
		return lokyn.L("There are other edits by now, so nothing was dropped. Look at them and choose again.")
	}},
	{workspace.ErrReportOutdated, func() string {
		return lokyn.L("The project has changed since you looked, so nothing was exported. Export again.")
	}},
	{workspace.ErrProjectChanged, func() string {
		return lokyn.L("The project settings were changed outside the app, so nothing was saved. Look at them and change them again.")
	}},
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

// expressionPlace gives the parts of an ID that help to find it in the project file.
func expressionPlace(v engine.Var) string {
	file, scope, expression := engine.ParseVar(v)
	parts := slices.DeleteFunc([]string{oneLine(expression), scope, file}, func(part string) bool { return part == "" })
	return strings.Join(parts, ", ")
}

func noKey() string { return lokyn.L("There is no DeepL key. Enter one in the settings.") }

// message tells the user what happened and what to do next. Every error that is shown
// goes through it.
func message(err error) string {
	// about adds what the layers in between have said about inner, such as the key or the file.
	about := func(text string, inner error) string {
		if err.Error() == inner.Error() {
			return text
		}
		return text + "\n" + detail(err)
	}
	// First, since what it wraps only tells why.
	var rollback *engine.RollbackError
	if errors.As(err, &rollback) {
		return about(rollbackText(rollback), rollback)
	}
	var language *engine.LanguageError
	if errors.As(err, &language) {
		text := lokyn.L(`"%s" is not a language code. Use one such as en or pt-BR.`)
		if language.Twice {
			text = lokyn.L(`"%s" is in the list twice. Remove one.`)
		}
		return about(fmt.Sprintf(text, language.Language), language)
	}
	var twice *engine.DuplicateKeyError
	if errors.As(err, &twice) && twice.Form != "" {
		return about(fmt.Sprintf(lokyn.L(`%s has the key "%s" with the form "%s" twice, with different texts, in lines %s and %s. Remove one of the two from the file and try again.`),
			twice.File, oneLine(string(twice.Key)), twice.Form, strconv.Itoa(twice.Lines[0]), strconv.Itoa(twice.Lines[1])), twice)
	}
	if errors.As(err, &twice) {
		return about(fmt.Sprintf(lokyn.L(`%s has the key "%s" twice with different texts, in lines %s and %s. Remove one of the two from the file and try again.`),
			twice.File, oneLine(string(twice.Key)), strconv.Itoa(twice.Lines[0]), strconv.Itoa(twice.Lines[1])), twice)
	}
	var decisions *engine.DuplicateDecisionError
	if errors.As(err, &decisions) {
		first, second := strconv.Itoa(decisions.Lines[0]), strconv.Itoa(decisions.Lines[1])
		if decisions.Var == "" {
			return about(fmt.Sprintf(lokyn.L(`%s has the field "%s" twice with different values, in lines %s and %s. Remove the wrong one from the file and try again.`),
				decisions.File, decisions.Field, first, second), decisions)
		}
		return about(fmt.Sprintf(lokyn.L(`%s has the expression %s twice in "%s", with different values, in lines %s and %s. Remove the wrong one from the file and try again.`),
			decisions.File, expressionPlace(decisions.Var), decisions.Field, first, second), decisions)
	}
	var folder *notFolderError
	if errors.As(err, &folder) {
		return about(fmt.Sprintf(lokyn.L("%s is not a folder. Choose the folder of your program."), folder.path), folder)
	}
	var draft *workspace.DraftLanguagesError
	if errors.As(err, &draft) {
		return about(fmt.Sprintf(lokyn.L("The earlier edits need languages that the project does not have now: %s. Add them in the project settings, and then restore. Nothing was changed."),
			languageList(draft.Languages)), draft)
	}
	for _, k := range known {
		if errors.Is(err, k.err) {
			return about(k.text(), k.err)
		}
	}
	var path *fs.PathError
	if errors.As(err, &path) {
		switch {
		case errors.Is(path, fs.ErrNotExist):
			return about(fmt.Sprintf(lokyn.L("%s does not exist. It may have been moved or deleted, or its drive is not connected."), path.Path), path)
		case errors.Is(path, fs.ErrPermission):
			return about(fmt.Sprintf(lokyn.L("You are not allowed to use %s. Change its permissions and try again."), path.Path), path)
		}
	}
	return lokyn.L("That did not work. Correct the cause and try again.") + "\n" + detail(err)
}

func editsKept() string { return lokyn.L("Your edits are kept in the app.") }

// rollbackText names every file that is not as it was, and what to do about it.
func rollbackText(err *engine.RollbackError) string {
	lines := []string{lokyn.L("The files could not be written, and some could not be put back. The files in the folder may be a mix of old and new ones. Do this first, and then try again:")}
	for _, f := range err.Files {
		if f.Backup == "" {
			lines = append(lines, "• "+fmt.Sprintf(lokyn.L("Delete %s. It was not there before."), f.Path))
		} else {
			lines = append(lines, "• "+fmt.Sprintf(lokyn.L("Copy %s over %s. It holds what was there before."), f.Backup, f.Path))
		}
		lines = append(lines, "   "+detail(f.Err))
	}
	return strings.Join(append(lines, editsKept(), detail(err.Cause)), "\n")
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
	var parts []string
	add := func(lines ...string) { parts = append(parts, strings.Join(lines, "\n")) }
	if q.created != "" {
		add(fmt.Sprintf(lokyn.L("The new project in %s was created."), q.created))
	}
	at := &q.stake
	switch {
	case at.edits.Dirty:
		add(append([]string{fmt.Sprintf(lokyn.L("%s has edits that are not exported. Export writes them into the project. Discard deletes them for good, with their recovery copy."), q.name)},
			editLines(at.edits)...)...)
		if at.stuck {
			add(lokyn.L("Their recovery copy could not be deleted. If you discard them again, the app closes the project and offers that copy the next time."), detail(at.err))
		} else if at.err != nil {
			add(lokyn.L("These edits could not be saved for later."), detail(at.err))
		}
	case at.err != nil:
		add(fmt.Sprintf(lokyn.L("%s was not closed, because its recovery copy is not up to date. All edits are exported. If you leave anyway, the app may offer older edits when you open the project again."), q.name),
			detail(at.err))
		if lost := editLines(at.edits); len(lost) > 0 {
			add(append([]string{lokyn.L("These could not be saved either, and are lost if you leave:")}, lost...)...)
		}
	}
	if n := len(at.lists); n > 0 {
		add(fmt.Sprintf(lokyn.P("You changed the key lists of %d expressions without confirming them. Leaving loses these changes, also after an export. Cancel if you want to confirm them.", n), n),
			bullets(at.lists))
	}
	return strings.Join(parts, "\n\n")
}

func bullets(texts []string) string { return "• " + strings.Join(texts, "\n• ") }

// editLines names what is not exported.
func editLines(u workspace.Unexported) []string {
	var lines []string
	if n := len(u.Keys); n > 0 {
		names := make([]string, n)
		for i, key := range u.Keys {
			names[i] = oneLine(string(key))
		}
		lines = append(lines, fmt.Sprintf(lokyn.P("Edits of %d keys:", n), n), bullets(names))
	}
	if n := len(u.Expressions); n > 0 {
		lines = append(lines, fmt.Sprintf(lokyn.P("Decisions about %d expressions:", n), n), bullets(u.Expressions))
	}
	if len(u.LeftOut) > 0 {
		lines = append(lines, lokyn.L("Earlier edits that could not be restored:"), bullets(leftOutTexts(u.LeftOut)))
	}
	return lines
}

func leftOutTexts(left []workspace.LeftOut) []string {
	texts := make([]string, len(left))
	for i, l := range left {
		texts[i] = leftOutText(l)
	}
	return texts
}

// exportText names everything that the user has to know before an export, in full.
func exportText(r workspace.ExportReport, edits workspace.Unexported) string {
	var parts []string
	group := func(about string, names []string) {
		if len(names) > 0 {
			parts = append(parts, about+"\n"+bullets(names))
		}
	}
	keys := func(all []engine.Key) []string {
		names := make([]string, len(all))
		for i, key := range all {
			names[i] = oneLine(string(key))
		}
		return names
	}
	expressions := func(rows []workspace.ExpressionRow) []string {
		names := make([]string, len(rows))
		for i, r := range rows {
			names[i] = oneLine(r.Expression) + " (" + place(r.File, r.Line) + ")"
		}
		return names
	}
	group(lokyn.L("Overwrite replaces what these files hold now with what the app has:"), r.ChangedOnDisk)
	if len(r.ChangedOnDisk) > 0 && !edits.None() {
		parts = append(parts, strings.Join(append([]string{lokyn.L("Reload loads the files instead, and deletes your edits that are not exported.")}, editLines(edits)...), "\n"))
	}
	group(lokyn.L("No keys are chosen for these expressions, so their texts may be missing in your program:"), expressions(r.Unresolved))
	group(lokyn.L("The code of these expressions has changed since you decided about them. Check their keys:"), expressions(r.Review))
	group(lokyn.L("These keys are used or stored both as singular and as plural:"), keys(r.Problems))
	group(lokyn.L("These plural keys have a text for many, but none for one:"), keys(r.NoOne))
	broken := make([]string, len(r.Broken))
	for i, b := range r.Broken {
		file := b.File
		if file == "." {
			file = lokyn.L("the project folder")
		}
		broken[i] = file + "\n   " + detail(b.Err)
	}
	group(lokyn.L("These source files cannot be read, so keys may be missing:"), broken)
	group(lokyn.L("These keys were added by hand and have no text. The files cannot keep them, so they are gone when you open the project again:"), keys(r.EmptyManual))
	group(lokyn.L("These earlier edits could not be restored. The app forgets them with the export, so copy what you still need:"), leftOutTexts(r.LeftOut))
	if len(parts) == 0 {
		parts = append(parts, lokyn.L("There is nothing to confirm any more."))
	}
	if r.Missing > 0 {
		parts = append(parts, missingText(r.Missing))
	}
	return strings.Join(parts, "\n\n")
}

func missingText(n int) string {
	return fmt.Sprintf(lokyn.P("%d keys lack a text in at least one language.", n), n)
}

func exportedText(missing int, noLanguage bool) string {
	switch {
	case noLanguage:
		return lokyn.L("Exported.")
	case missing == 0:
		return lokyn.L("Exported. No text is missing.")
	}
	return lokyn.L("Exported.") + " " + missingText(missing)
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
	case l.RenamedFrom != nil || len(l.Texts) > 0:
		text := fmt.Sprintf(lokyn.L(`Texts of the key "%s" that are in no file`), l.Key)
		if l.RenamedFrom != nil {
			text = fmt.Sprintf(lokyn.L(`The new name of a key, from "%s" to "%s"`), *l.RenamedFrom, l.Key)
		}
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
	case l.OfProject:
		text := fmt.Sprintf(lokyn.L("The project has reset %s."), l.Var)
		if l.Ignored {
			text = fmt.Sprintf(lokyn.L("The project now ignores %s."), l.Var)
		} else if len(l.Keys) > 0 {
			text = fmt.Sprintf(lokyn.L("The project now links %s to these keys: %s."), l.Var, fmt.Sprintf("%q", l.Keys))
		}
		return text + " " + lokyn.L("Your own decision took its place. Look at the expression and decide again.")
	case l.Ignored:
		return fmt.Sprintf(lokyn.L("The decision to ignore %s"), l.Var)
	case len(l.Keys) > 0:
		return fmt.Sprintf(lokyn.L("The link of %s to these keys: %s"), l.Var, fmt.Sprintf("%q", l.Keys))
	case l.Var != "":
		return fmt.Sprintf(lokyn.L("The removal of the link of %s"), l.Var)
	}
	return fmt.Sprintf(lokyn.L(`The removal of the key "%s"`), l.Key)
}
