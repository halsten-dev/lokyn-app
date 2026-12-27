package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type watching struct {
	t     *testing.T
	root  string
	kinds chan Kind
	stop  func()
}

func start(t *testing.T, folders ...string) *watching {
	t.Helper()
	w := &watching{t: t, root: t.TempDir(), kinds: make(chan Kind, 100)}
	for _, folder := range append(folders, ".lokyn") {
		w.mkdir(folder)
	}
	stop, err := Start(w.root, []string{".lokyn", filepath.Join(w.root, "dist", "tr")}, func(k Kind) { w.kinds <- k })
	if err != nil {
		t.Fatal(err)
	}
	w.stop = stop
	t.Cleanup(stop)
	return w
}

func (w *watching) path(name string) string { return filepath.Join(w.root, filepath.FromSlash(name)) }

func (w *watching) check(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *watching) mkdir(name string) { w.t.Helper(); w.check(os.MkdirAll(w.path(name), 0o755)) }
func (w *watching) write(name string) {
	w.t.Helper()
	w.check(os.WriteFile(w.path(name), []byte(time.Now().String()), 0o644))
}
func (w *watching) rename(from, to string) {
	w.t.Helper()
	w.check(retry(func() error { return os.Rename(w.path(from), w.path(to)) }))
}

// retry tries again for a moment on Windows, as git does: a folder cannot be renamed or
// removed while any program reads it, and the watcher reads new ones. A folder that stays
// open still fails.
func retry(f func() error) error {
	err := f()
	for end := time.Now().Add(time.Second); err != nil && runtime.GOOS == "windows" && time.Now().Before(end); err = f() {
		time.Sleep(time.Millisecond)
	}
	return err
}

func (w *watching) expect(want Kind) {
	w.t.Helper()
	select {
	case got := <-w.kinds:
		if got != want {
			w.t.Fatalf("event %d, want %d", got, want)
		}
	case <-time.After(10 * time.Second):
		w.t.Fatalf("no event, want %d", want)
	}
}

// expectNothing fails if anything but ProjectFiles is due. One more change of that kind
// ends the wait, as Sources come first.
func (w *watching) expectNothing() {
	w.t.Helper()
	w.write(".lokyn/lokynproj.json")
	w.expect(ProjectFiles)
}

func TestSaves(t *testing.T) {
	w := start(t, "a/b")
	var last time.Time
	for range 5 {
		w.write("a/b/x.go")
		w.write("y.tsx")
		last = time.Now()
	}
	w.expect(Sources)
	if since := time.Since(last); since < quiet {
		t.Errorf("event %v after the last save", since)
	}
	w.expectNothing()

	// Many editors write another file and rename it.
	w.write("a/b/x.go~")
	w.expectNothing()
	w.rename("a/b/x.go~", "a/b/x.go")
	w.expect(Sources)
	w.check(os.Remove(w.path("a/b/x.go")))
	w.expect(Sources)
	w.expectNothing()
}

func TestIgnored(t *testing.T) {
	w := start(t, "node_modules/x", ".git", "dist/other")
	for _, name := range []string{"node_modules/x/a.ts", ".git/a.go", "dist/other/a.go", ".hidden.go", "README.md", "data.json", ".lokyn/a.go", ".lokyn/.lokyn-tmp-1"} {
		w.write(name)
	}
	w.mkdir("node_modules/y")
	w.write("node_modules/y/a.ts")
	w.expectNothing()
}

func TestNewFolders(t *testing.T) {
	w := start(t)
	w.mkdir("a/b/c") // The inner ones may exist before the outer one is watched.
	w.write("a/b/c/x.go")
	w.expect(Sources)
	w.write("a/b/c/x.go")
	w.expect(Sources)

	w.rename("a/b", "a/z")
	w.expect(Sources)
	w.write("a/z/c/x.go")
	w.expect(Sources)
	w.mkdir("a/b/c") // Again, under the old name.
	w.write("a/b/c/new.go")
	w.expect(Sources)
	w.write("a/z/c/x.go")
	w.expect(Sources)
	w.write("a/b/c/new.go")
	w.expect(Sources)

	w.check(os.RemoveAll(w.path("a")))
	w.expect(Sources)
	w.mkdir("a")
	w.write("a/x.go")
	w.expect(Sources)
	w.expectNothing()
}

func TestProjectFiles(t *testing.T) {
	w := start(t)
	// The export folder is created later, inside one that scans skip.
	w.mkdir("dist/tr")
	w.write("dist/tr/en.json")
	w.expect(ProjectFiles)
	w.write("dist/tr/tmp")
	w.rename("dist/tr/tmp", "dist/tr/en.json")
	w.expect(ProjectFiles)

	w.rename("dist", "old")
	w.expect(ProjectFiles)
	w.write("old/tr/en.json")
	w.mkdir("dist/tr")
	w.expect(ProjectFiles)
	w.write("dist/tr/fr.json")
	w.expect(ProjectFiles)
	w.check(os.RemoveAll(w.path("dist")))
	w.expect(ProjectFiles)
}

func TestStop(t *testing.T) {
	root := t.TempDir()
	called, proceed := make(chan bool), make(chan bool)
	stop, err := Start(root, nil, func(Kind) { called <- true; <-proceed })
	if err != nil {
		t.Fatal(err)
	}
	w := &watching{t: t, root: root}
	w.write("a.go")
	<-called
	w.write("b.go") // Must not lead to a call any more.
	var stopped sync.WaitGroup
	done := make(chan bool)
	for range 2 {
		stopped.Go(stop)
	}
	go func() { stopped.Wait(); close(done) }()
	select {
	case <-done:
		t.Fatal("stopped during a call")
	case <-time.After(20 * time.Millisecond):
	}
	close(proceed)
	<-done
	stop()
	select {
	case <-called:
		t.Error("called after stop")
	default:
	}
}

func TestStartFails(t *testing.T) {
	if stop, err := Start(filepath.Join(t.TempDir(), "missing"), nil, func(Kind) {}); err == nil {
		stop()
		t.Error("watching a missing folder")
	}
}

func TestLinkedRoot(t *testing.T) {
	real, link := t.TempDir(), filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	kinds := make(chan Kind, 10)
	stop, err := Start(link, []string{filepath.Join(link, "tr")}, func(k Kind) { kinds <- k })
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	w := &watching{t: t, root: real, kinds: kinds}
	w.mkdir("tr")
	w.write("tr/en.json")
	w.expect(ProjectFiles)
	w.write("a.go")
	w.expect(Sources)
}

// Programs such as git make folders come and go faster than they can be followed.
func TestFoldersThatComeAndGo(t *testing.T) {
	w := start(t)
	for i := range 300 {
		from, to := fmt.Sprintf("a%d", i), fmt.Sprintf("b%d", i)
		w.mkdir(from + "/c")
		w.write(from + "/c/x.go")
		w.rename(from, to)
		w.check(retry(func() error { return os.RemoveAll(w.path(to)) }))
	}
	w.write("y.go") // They may all have gone before any code in them was seen.
	w.expect(Sources)
	w.mkdir("last")
	w.expectNothing()
	w.write("last/x.go")
	w.expect(Sources)
}

// The limit of watched folders can be reached at any time.
func TestFolderThatCannotBeWatched(t *testing.T) {
	root := t.TempDir()
	kinds := make(chan Kind, 100)
	var full atomic.Bool
	stop, err := startWith(root, nil, func(k Kind) { kinds <- k }, func(files folders, folder string) error {
		if full.Load() {
			return syscall.ENOSPC
		}
		return files.Add(folder)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	full.Store(true)
	w := &watching{t: t, root: root, kinds: kinds}
	w.mkdir("a")
	w.expect(Incomplete)
	w.mkdir("b")
	w.write("x.go")
	w.expect(Sources) // It is told once.
	w.write("x.go")
	w.expect(Sources)

	if _, err := startWith(root, nil, func(Kind) {}, func(folders, string) error { return syscall.ENOSPC }); err == nil ||
		!strings.Contains(err.Error(), "limit") {
		t.Errorf("error = %v", err)
	}
}

// On Windows, adding a folder never returns if the watcher is closed meanwhile.
func TestStopWhileAddingAFolder(t *testing.T) {
	root := t.TempDir()
	var slow atomic.Bool
	adding, proceed, added := make(chan bool), make(chan bool), make(chan error, 1)
	stop, err := startWith(root, nil, func(Kind) {}, func(files folders, folder string) error {
		if !slow.CompareAndSwap(true, false) {
			return files.Add(folder)
		}
		adding <- true
		<-proceed
		err := files.Add(folder)
		added <- err
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slow.Store(true)
	w := &watching{t: t, root: root}
	w.mkdir("a")
	<-adding
	stopped := make(chan bool)
	go func() { stop(); close(stopped) }()
	time.Sleep(50 * time.Millisecond) // Enough for stop to close the watcher, if it does not wait.
	close(proceed)
	if err := <-added; err != nil {
		t.Errorf("closed while a folder was added: %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("does not stop")
	}
}

// Some systems have other errors for a folder that goes while it is added.
func TestFolderGoneWhileAdding(t *testing.T) {
	root := t.TempDir()
	kinds := make(chan Kind, 100)
	stop, err := startWith(root, nil, func(k Kind) { kinds <- k }, func(files folders, folder string) error {
		if filepath.Base(folder) != "a" {
			return files.Add(folder)
		}
		if err := os.Remove(folder); err != nil {
			t.Error(err)
		}
		return syscall.EBADF
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	w := &watching{t: t, root: root, kinds: kinds}
	w.mkdir("a")
	time.Sleep(2 * quiet)
	w.write("x.go")
	w.expect(Sources) // Not Incomplete.
}
