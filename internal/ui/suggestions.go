package ui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const (
	suggestionBox   = "suggestions"
	suggestionParts = "suggestions-all"
)

// showSuggestions shows the earlier decisions that may be for the expression. None of them
// does anything before its button is pressed.
func (a *App) showSuggestions(ui *fluidui.UI) {
	d := &a.links
	var all []workspace.LinkSuggestion
	if d.mode == inCode {
		all = d.detail.Suggestions
	}
	text := d.detail.Expression
	if reflect.DeepEqual(all, d.suggestions) && (len(all) == 0 || text == d.suggestedFor) {
		return
	}
	if len(d.suggestions) > 0 {
		_ = ui.Remove(suggestionParts)
	}
	d.suggestions = nil
	if len(all) == 0 {
		return
	}
	parts := []fluidui.Element{
		fluidui.Text(lokyn.L("Earlier lists that may be meant for this expression")).Weight(600),
	}
	for i, s := range all {
		parts = append(parts, a.suggestionElement(fmt.Sprintf("suggestion-%d", i), s))
	}
	if err := ui.AddChildTree(suggestionBox, fluidui.FlexColumn(parts...).ID(suggestionParts).Gap(8).Fluid()); err != nil {
		a.fail(err)
		return
	}
	d.suggestions, d.suggestedFor = all, text
}

func (a *App) suggestionElement(id string, s workspace.LinkSuggestion) fluidui.Element {
	d := &a.links
	parts := []fluidui.Element{fluidui.Text(suggestionSource(s)).ID(id + "-source").FontSize(13).Fluid()}
	if s.Expression != d.detail.Expression {
		parts = append(parts, fluidui.Text(lokyn.L("That expression had another text. Use the earlier decision only if it fits this one.")).ID(id+"-other").FontSize(13).Fluid())
	}
	keys := make([]string, len(s.Keys))
	for i, key := range s.Keys {
		keys[i] = "• " + oneLine(string(key))
	}
	if len(keys) > 0 {
		text := strings.Join(keys, "\n")
		if s.Ignored {
			text = lokyn.L("It was ignored. Before that it had these keys:") + "\n" + text
		}
		parts = append(parts, fluidui.Text(text).ID(id+"-keys").Fluid())
	} else if s.Ignored {
		parts = append(parts, fluidui.Text(lokyn.L("It was ignored, without a list.")).ID(id+"-keys").Fluid())
	}
	var buttons []fluidui.Element
	if len(keys) > 0 {
		buttons = append(buttons, fluidui.Button(lokyn.L("Put these keys in the list")).ID(id+"-use").Variant(fluidui.Outline).Small().
			BindEnabled(fluidui.Computed(d.rows, func(rows []linkRow) bool { return !hasAll(rows, s.Keys) })).
			OnClick(a.aboutShown(func(ui *fluidui.UI) { a.useSuggestion(ui, s) })))
	}
	if s.Ignored {
		buttons = append(buttons, fluidui.Button(lokyn.L("Ignore this one too")).ID(id+"-ignore").Variant(fluidui.Outline).Small().
			BindEnabled(d.canIgnore).OnClick(a.decision(a.ignoreExpression)))
	}
	parts = append(parts, fluidui.FlexRow(buttons...).Gap(8).Wrap())
	return fluidui.FlexColumn(parts...).ID(id).Gap(8).Padding(10, 12, 10, 12).Fluid().NoShrink().
		Border(1, fluidui.Solid(fluidui.ColorBorder)).Radius(8)
}

// hasAll tells whether all these keys are in the list. The suggestion stays on the page then,
// since something else would take its place.
func hasAll(rows []linkRow, keys engine.Keys) bool {
	return !slices.ContainsFunc(keys, func(key engine.Key) bool {
		return !slices.ContainsFunc(rows, func(r linkRow) bool { return r.Key == key && !r.IsSimilar })
	})
}

// suggestionSource names where an earlier decision comes from.
func suggestionSource(s workspace.LinkSuggestion) string {
	switch {
	case s.Reason == workspace.SuggestedOldFormat:
		return fmt.Sprintf(lokyn.L("From the older command-line tool, for every expression written %s"), s.Expression)
	case scopeText(s.Scope) != "":
		return fmt.Sprintf(lokyn.L("From %s in %s, %s, which is not in the code any more"), s.Expression, scopeText(s.Scope), s.File)
	}
	return fmt.Sprintf(lokyn.L("From %s in %s, which is not in the code any more"), s.Expression, s.File)
}

// useSuggestion adds the keys to the list. It replaces nothing that the user entered.
func (a *App) useSuggestion(ui *fluidui.UI, s workspace.LinkSuggestion) {
	d := &a.links
	if d.mode == inCode && slices.ContainsFunc(d.suggestions, func(shown workspace.LinkSuggestion) bool { return shown.From == s.From }) {
		a.addKeys(ui, s.Keys, d.typedText())
	}
}
