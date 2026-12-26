package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const (
	addKey      = "add-key"
	addKeyInput = addKey + "::input"
)

// addKeyRow is the field that looks for keys and adds them to the list. Its first choice is
// always what the user typed, so Enter never adds another key than that.
func (a *App) addKeyRow() fluidui.Element {
	d := &a.links
	return fluidui.FlexRow(
		fluidui.NewCombobox(fluidui.ComboboxProps{
			Placeholder: lokyn.L("Search or enter a key…"),
			Options: fluidui.ComboboxOptions{
				AutoHighlight: true, MaxHeight: 260, EmptyText: lokyn.L("Enter a part of a key or of its text."),
				// keyOptions has chosen them already.
				Filter: func(fluidui.ComboboxOption, string) bool { return true },
			},
			OnQueryChange: a.typeKey,
			OnOpenChange: func(open bool) {
				if ui := a.ui.Load(); !open && ui != nil {
					// The field drops its text when its choices close.
					_ = ui.SetComboboxQuery(addKey, d.typedText())
				}
			},
			OnCommit: func(chosen fluidui.ComboboxSelection) {
				if len(chosen.Value) > 1 {
					a.post(func(ui *fluidui.UI) { a.addFromField(ui, engine.Key(chosen.Value[1:])) })
				}
			},
		}).ID(addKey).AccessibleName(lokyn.L("Add a key")).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)).
			WithBeforeLayout(a.followField),
		fluidui.Button(lokyn.L("Add")).ID("add-key-typed").Variant(fluidui.Outline).
			BindEnabled(fluidui.Computed(d.typed, func(text string) bool { return strings.TrimSpace(text) != "" })).
			OnClick(a.addTyped),
	).Gap(6).Align(fluidui.AlignCenter).Fluid().NoShrink()
}

// followField notices that Escape has emptied the field, which it does not tell.
func (a *App) followField(ui *fluidui.UI, _ *fluidui.Widget) {
	if w, ok := ui.Lookup(addKeyInput); ok && w.Text == "" && a.links.typedText() != "" {
		a.post(func(*fluidui.UI) {
			if w.Text == "" {
				a.typeKey("")
			}
		})
	}
}

// typeKey takes over what is in the field, and offers keys for it.
func (a *App) typeKey(text string) {
	d, ui := &a.links, a.ui.Load()
	if ui == nil || d.mode != inCode {
		return
	}
	if text != d.typedText() {
		a.change(d.keys(), text)
		d.hint.Set("")
		d.notice.Set(d.noticeText())
		a.showLinks(ui)
	}
	options, first := a.keyOptions(text)
	if w, ok := ui.Lookup(addKey); ok {
		w.Combobox.AutoHighlight = first
	}
	_ = ui.SetComboboxOptions(addKey, options)
}

// keyFrom returns the key that a text in the field means. White space around it only counts
// if there is such a key.
func (a *App) keyFrom(text string) engine.Key {
	if _, ok := a.links.session.ws.Key(engine.Key(text)); ok && strings.TrimSpace(text) != "" {
		return engine.Key(text)
	}
	return engine.Key(strings.TrimSpace(text))
}

// keyOptions returns the choices for a text: the text itself, and then the existing keys
// that contain it in their name or translations. enter tells whether Enter may take the
// first one.
func (a *App) keyOptions(text string) (options []fluidui.ComboboxOption, enter bool) {
	const most = 40
	d := &a.links
	typed := a.keyFrom(text)
	if typed == "" {
		return nil, false
	}
	label := func(r workspace.KeyRow) string {
		name := oneLine(string(r.Key))
		switch {
		case r.Plural && !d.detail.Plural:
			return name + "  · " + lokyn.L("plural")
		case !r.Plural && d.detail.Plural:
			return name + "  · " + lokyn.L("singular")
		}
		return name
	}
	keys := d.keys()
	enter = true
	if slices.Contains(keys, typed) {
		// Without Enter: it would add the next one, which nobody asked for.
		options = append(options, fluidui.ComboboxOption{Value: "+", Text: fmt.Sprintf(lokyn.L(`"%s" is in the list already.`), oneLine(string(typed))), Disabled: true})
		enter = false
	} else if k, ok := d.session.ws.Key(typed); ok {
		options = append(options, fluidui.ComboboxOption{Value: "=" + string(typed), Text: label(k.KeyRow)})
	} else {
		options = append(options, fluidui.ComboboxOption{Value: "+" + string(typed), Text: fmt.Sprintf(lokyn.L(`"%s" (new key)`), oneLine(string(typed)))})
	}
	wanted := strings.ToLower(string(typed))
	found := slices.DeleteFunc(d.session.ws.Keys(workspace.FilterAll, wanted), func(r workspace.KeyRow) bool {
		return r.Key == typed || r.Key == "" || slices.Contains(keys, r.Key)
	})
	rank := func(r workspace.KeyRow) int {
		name := strings.ToLower(string(r.Key))
		switch {
		case strings.HasPrefix(name, wanted):
			return 0
		case strings.Contains(name, wanted):
			return 1
		}
		return 2 // Only in a translation.
	}
	slices.SortStableFunc(found, func(a, b workspace.KeyRow) int { return cmp.Compare(rank(a), rank(b)) })
	for i, r := range found {
		if i == most {
			rest := len(found) - most
			options = append(options, fluidui.ComboboxOption{Value: "…", Disabled: true,
				Text: fmt.Sprintf(lokyn.P("and %d more. Enter more of the key.", rest), rest)})
			break
		}
		options = append(options, fluidui.ComboboxOption{Value: "=" + string(r.Key), Text: label(r)})
	}
	return options, enter
}

// addTyped adds what is in the field.
func (a *App) addTyped() {
	a.post(func(ui *fluidui.UI) {
		if d := &a.links; d.mode == inCode && d.session != nil {
			if key := a.keyFrom(d.typedText()); key != "" {
				a.addFromField(ui, key)
			}
		}
	})
}

// addFromField adds a key and empties the field for the next one.
func (a *App) addFromField(ui *fluidui.UI, key engine.Key) {
	if a.links.mode != inCode {
		return
	}
	a.addKeys(ui, []engine.Key{key}, "")
	_ = ui.CloseCombobox(addKey)
	_ = ui.SetComboboxSelection(addKey, "")
	a.typeKey("")
	a.post(func(ui *fluidui.UI) { ui.RestoreFocus(addKeyInput) })
}

// pasteKeys adds a key for each line of the clipboard. The field itself would make one key
// of all of them. A single line goes into the field.
func (a *App) pasteKeys(ui *fluidui.UI) {
	shown := a.links.shown
	ui.ReadClipboardText(func(text string, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		if a.links.shown != shown || a.links.mode != inCode || ui.Focused() != addKeyInput {
			return
		}
		keys := keysFromLines(text)
		switch len(keys) {
		case 0:
		case 1:
			anchor, caret, _ := ui.Selection(addKeyInput)
			_ = ui.ReplaceText(addKeyInput, min(anchor, caret), max(anchor, caret), string(keys[0]))
		default:
			_ = ui.CloseCombobox(addKey)
			a.addKeys(ui, keys, a.links.typedText())
		}
	})
}

// keysFromLines returns a key for each line, without empty lines and repetitions. Nothing
// but a line break separates keys, since a key can contain anything else.
func keysFromLines(text string) []engine.Key {
	var keys []engine.Key
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if key := engine.Key(strings.TrimSpace(line)); key != "" && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}
