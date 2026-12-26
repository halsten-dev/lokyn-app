package ui

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const backButton = "back"

// projectView is what the workspace page shows of the open project.
type projectView struct {
	Name   string
	Counts workspace.Counts
	// Pending means that the user has to decide about the draft of an earlier session,
	// before anything can be edited.
	Pending      bool
	SavedAt      time.Time
	FilesChanged bool
	DraftProblem string
	LeftOut      string
}

// refresh shows the current state of a project, if it is still the open one.
func (a *App) refresh(s *session) {
	a.refreshing.Lock()
	defer a.refreshing.Unlock()
	if a.current() != s {
		return
	}
	v := projectView{Name: filepath.Base(s.root), Counts: s.ws.Counts()}
	draft, pending := s.ws.Draft()
	v.Pending, v.SavedAt, v.FilesChanged = pending, draft.SavedAt, draft.FilesChanged
	if err := s.ws.DraftError(); err != nil {
		v.DraftProblem = lokyn.L("There is a problem with the recovery draft, which protects edits that are not exported.") + "\n" + detail(err)
	}
	if left := s.ws.LeftOut(); len(left) > 0 {
		lines := []string{lokyn.L("These earlier edits do not fit the project any more and were left out. Look at them and repeat them if you still need them:")}
		for _, l := range left {
			lines = append(lines, "• "+leftOutText(l))
		}
		v.LeftOut = strings.Join(lines, "\n")
	}
	a.view.Set(v)
}

func (a *App) workspacePage() fluidui.Element {
	text := func(f func(projectView) string) fluidui.Ref[string] { return fluidui.Computed(a.view, f) }
	count := func(id, label string, f func(workspace.Counts) int) fluidui.Element {
		return fluidui.FlexRow(
			fluidui.Text(label).Grow(1),
			fluidui.Text("").ID(id).BindText(text(func(v projectView) string { return strconv.Itoa(f(v.Counts)) })).Weight(600),
		).Fluid()
	}
	outside := fluidui.Computed(a.outside, func(on bool) string {
		if !on {
			return ""
		}
		return lokyn.L("The project's files were changed outside the app. Your edits that are not exported are kept.")
	})
	rescan := func(id string) fluidui.Element {
		return fluidui.Button(lokyn.L("Rescan")).ID(id).Variant(fluidui.Outline).Small().OnClick(a.rescanNow)
	}
	return column(
		fluidui.FlexRow(
			fluidui.NewTypography("", fluidui.TypographyProps{Style: fluidui.Heading3}).ID("project-name").
				BindText(text(func(v projectView) string { return v.Name })).Grow(1).Basis(fluidui.Px(0)),
			fluidui.Button(lokyn.L("Back")).ID(backButton).Variant(fluidui.Outline).OnClick(a.back),
		).Gap(16).Align(fluidui.AlignCenter).Fluid(),
		notice("no-drafts", fluidui.ToneWarning, fluidui.NewProperty(a.noDraftsText())),
		notice("watching", fluidui.ToneNone, a.watching, rescan("rescan")),
		notice("scanning", fluidui.ToneWarning, a.scanning, rescan("rescan-failed")),
		notice("outside", fluidui.ToneWarning, outside),
		notice("draft-problem", fluidui.ToneWarning, text(func(v projectView) string { return v.DraftProblem })),
		a.recoveryQuestion(),
		fluidui.FlexColumn(
			notice("left-out", fluidui.ToneWarning, text(func(v projectView) string { return v.LeftOut })),
			count("count-all", lokyn.L("All keys"), func(c workspace.Counts) int { return c.All }),
			count("count-missing", lokyn.L("Missing"), func(c workspace.Counts) int { return c.Missing }),
			count("count-new", lokyn.L("New"), func(c workspace.Counts) int { return c.New }),
			count("count-unused", lokyn.L("Unused"), func(c workspace.Counts) int { return c.Unused }),
			count("count-expressions", lokyn.L("Expressions"), func(c workspace.Counts) int { return c.Expressions }),
			count("count-problems", lokyn.L("Problems"), func(c workspace.Counts) int { return c.Problems }),
		).Gap(12).Fluid().BindVisible(fluidui.Computed(a.view, func(v projectView) bool { return !v.Pending })),
	)
}
