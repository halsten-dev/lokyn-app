package ui

import (
	"context"
	"slices"
	"sync/atomic"
	"time"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// keyCheck is what linking a key would mean.
type keyCheck struct {
	workspace.LinkCheck
	row workspace.KeyRow
}

// linkChecks holds the checks of the keys in the list. They only count for the state of the
// project and the code that they were made for.
type linkChecks struct {
	session *session
	version int64 // As App.version.
	v       engine.Var
	token   string // Of the detail.
	known   map[engine.Key]keyCheck
	pending map[engine.Key]bool // Those that the running job will bring.
	round   *atomic.Int64       // Of the running job. Another number ends it.
	focused bool                // The confirm button had the focus when it was disabled.
}

func (c *linkChecks) current(a *App) bool { return c.version == a.version.Load() }

// checkLink checks one key. It can take about 10 ms for a key that does not exist, if the
// project has many keys. The workspace is locked only that long.
func checkLink(w *workspace.Workspace, v engine.Var, key engine.Key) (keyCheck, bool) {
	checks := w.CheckLinks(v, engine.Keys{key})
	if len(checks) != 1 {
		return keyCheck{}, false // The expression is gone.
	}
	k, _ := w.Key(key)
	return keyCheck{checks[0], k.KeyRow}, true
}

// checkLinks brings the checks of the keys in the list up to date, and reports whether they
// are. The first ones are made at once, so that a short list does not flicker, and the
// others in the background. That job calls showLinks.
func (a *App) checkLinks(*fluidui.UI) bool {
	d, c := &a.links, &a.links.checks
	version := a.version.Load() // Before reading anything.
	if c.known == nil || c.session != d.session || c.version != version || c.v != d.shown || c.token != d.detail.Token {
		c.round.Add(1)
		c.session, c.version, c.v, c.token = d.session, version, d.shown, d.detail.Token
		c.known, c.pending = map[engine.Key]keyCheck{}, nil
	}
	var missing []engine.Key
	running := true
	for _, key := range d.keys() {
		if _, ok := c.known[key]; !ok {
			missing = append(missing, key)
			running = running && c.pending[key]
		}
	}
	if len(missing) == 0 {
		return c.current(a)
	}
	if running {
		return false
	}
	c.round.Add(1)
	c.pending = nil
	for start := time.Now(); len(missing) > 0 && time.Since(start) < a.checkTime; missing = missing[1:] {
		check, ok := a.checkLink(d.session.ws, c.v, missing[0])
		if !ok {
			return false
		}
		c.known[missing[0]] = check
	}
	if len(missing) == 0 {
		return c.current(a)
	}
	a.checkInBackground(slices.Clone(missing))
	return false
}

func (a *App) checkInBackground(keys []engine.Key) {
	const showEvery = 100 * time.Millisecond
	c := &a.links.checks
	round, version, s, v := c.round.Load(), c.version, c.session, c.v
	c.pending = make(map[engine.Key]bool, len(keys))
	for _, key := range keys {
		c.pending[key] = true
	}
	outdated := func() bool { return a.links.checks.round.Load() != round || a.version.Load() != version }
	s.run(func(ctx context.Context) {
		found := map[engine.Key]keyCheck{}
		show := func() {
			part := found
			found = map[engine.Key]keyCheck{}
			a.post(func(ui *fluidui.UI) {
				if outdated() {
					return // A change of the project starts another job.
				}
				for key, check := range part {
					c.known[key] = check
					delete(c.pending, key)
				}
				a.showLinks(ui)
			})
		}
		last := time.Now()
		for _, key := range keys {
			if ctx.Err() != nil || outdated() {
				return
			}
			check, ok := a.checkLink(s.ws, v, key)
			if !ok {
				return
			}
			found[key] = check
			if time.Since(last) > showEvery {
				show()
				last = time.Now()
			}
		}
		show()
	})
}

// state tells in a few words what a key is.
func (c keyCheck) state() string {
	switch {
	case c.Conflict != "" && c.row.Problem:
		return lokyn.L("does not fit: singular and plural")
	case c.Conflict != "" && c.row.Plural:
		return lokyn.L("does not fit: plural")
	case c.Conflict != "":
		return lokyn.L("does not fit: singular")
	case c.WillBeCreated:
		return lokyn.L("will be created at the next export")
	case c.row.New:
		return lokyn.L("new, has no texts in the files yet")
	}
	return lokyn.L("exists")
}
