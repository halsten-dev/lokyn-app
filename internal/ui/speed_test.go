package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// frame is what the window does between two pictures, without drawing.
func (x *harness) frame() {
	x.t.Helper()
	x.ui.Flush()
	must(x.t, x.ui.Layout(x.ui.Viewport))
	x.ui.Update(16 * time.Millisecond)
	x.now = x.now.Add(16 * time.Millisecond)
}

// measureSpeed counts the best of some times, so that a busy machine does not matter. The
// worst is only told.
func measureSpeed(t *testing.T, x *harness, what string, times int, f func(i int)) {
	t.Helper()
	limit := 100 * time.Millisecond
	if raceEnabled {
		limit *= 20
	}
	best, worst := time.Hour, time.Duration(0)
	for i := range times {
		start := time.Now()
		f(i)
		took := time.Since(start)
		best, worst = min(best, took), max(worst, took)
		x.settle()
	}
	t.Logf("%-38s best %v, worst %v", what, best.Round(10*time.Microsecond), worst.Round(10*time.Microsecond))
	if best > limit {
		t.Errorf("%s took %v, want under %v", what, best, limit)
	}
}

// Typing, filtering and moving stay smooth with 10,000 keys.
func TestSpeed(t *testing.T) {
	const count = 10_000
	var code strings.Builder
	code.WriteString("package a\n\nimport \"github.com/halsten-dev/lokyn\"\n\nfunc f() {\n")
	texts := map[string][]string{}
	for i := range count {
		fmt.Fprintf(&code, "\tlokyn.L(\"Key number %d\")\n", i)
		for _, lang := range []string{"en", "fr"} {
			if lang == "en" || i%10 != 0 {
				texts[lang] = append(texts[lang], fmt.Sprintf(`"Key number %d": "Text %d in %s"`, i, i, lang))
			}
		}
	}
	code.WriteString("}\n")
	a, x := project(t, files{"a.go": code.String(),
		"tr/en.json": "{" + strings.Join(texts["en"], ",") + "}", "tr/fr.json": "{" + strings.Join(texts["fr"], ",") + "}"})
	x.wait(func() bool { return len(a.rows.Get()) == count })

	frame := x.frame
	measure := func(what string, times int, f func(i int)) { t.Helper(); measureSpeed(t, x, what, times, f) }

	measure("a frame without a change", 20, func(int) { frame() })
	x.pick("Key number 1")
	x.click("text:fr:one")
	measure("typing a letter, with its frame", 50, func(int) { x.ui.TextInput("a"); frame() })
	measure("the state after an edit, in background", 10, func(i int) {
		must(t, a.current().ws.SetText("Key number 5", "fr", 0, fmt.Sprint(i)))
		a.refresh(a.current())
	})
	x.pick("Key number 1")
	measure("Down in the list, with its frame", 30, func(int) {
		must(t, x.ui.KeyDownWithModifiers(fluidui.KeyDown, plain))
		frame()
	})
	measure("another filter, until it is shown", 10, func(i int) {
		filter, rows := filterMissing, count/10
		if i%2 == 1 {
			filter, rows = filterAll, count
		}
		a.filter.Set(filter)
		for len(a.rows.Get()) < rows || len(a.rows.Get()) > rows+1 {
			time.Sleep(50 * time.Microsecond)
		}
		frame()
	})
	x.click(searchField)
	search := "number 77"
	measure("a letter in the search, until shown", len(search), func(i int) {
		x.ui.TextInput(search[i : i+1])
		want := len(a.current().ws.Keys(0, search[:i+1]))
		for n := len(a.rows.Get()); n < want || n > want+1; n = len(a.rows.Get()) {
			time.Sleep(50 * time.Microsecond)
		}
		frame()
	})
}

// Looking for renames among many keys takes long, and typing does not wait for it.
func TestTypingDuringRenames(t *testing.T) {
	const count = 1900
	var code strings.Builder
	code.WriteString("package a\n\nimport \"github.com/halsten-dev/lokyn\"\n\nfunc f() {\n")
	var old []string
	for i := range count {
		fmt.Fprintf(&code, "\tlokyn.L(\"A new text of the program, number %d\")\n", i*7919)
		old = append(old, fmt.Sprintf(`"Some other sentence that went away, %d": "x"`, i*7907))
	}
	code.WriteString("}\n")
	a, x := project(t, files{"a.go": code.String(), "tr/en.json": "{" + strings.Join(old, ",") + "}"})
	x.wait(func() bool { return len(a.rows.Get()) == 2*count })
	s := a.current()

	limit := 30 * time.Millisecond
	if raceEnabled {
		limit *= 20
	}
	best, alone := time.Hour, time.Duration(0)
	for i := range 8 {
		// The first text of a new key: it is no candidate any more.
		key := engine.Key(fmt.Sprintf("A new text of the program, number %d", i*7919))
		must(t, s.ws.SetText(key, "fr", workspace.FormOne, "a"))
		done := make(chan time.Duration)
		go func() {
			start := time.Now()
			a.refresh(s)
			done <- time.Since(start)
		}()
		worst := time.Duration(0)
		for typing := true; typing; {
			select {
			case took := <-done:
				alone = max(alone, took)
				typing = false
			default:
				start := time.Now()
				must(t, s.ws.SetText(key, "fr", workspace.FormOne, fmt.Sprint("a", start.UnixNano())))
				worst = max(worst, time.Since(start))
				time.Sleep(time.Millisecond)
			}
		}
		best = min(best, worst)
	}
	t.Logf("the longest wait of a letter: %v, during a refresh of up to %v", best.Round(10*time.Microsecond), alone.Round(time.Millisecond))
	if best > limit {
		t.Errorf("a letter waits %v, want under %v", best, limit)
	}
}
