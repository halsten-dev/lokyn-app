package watch

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/windows"
)

// tree watches a root with all below through one handle. Windows refuses to rename a
// folder while one below it is open, and fsnotify opens each that it watches. It is only
// used for folders outside the root.
type tree struct {
	root    string
	outside *fsnotify.Watcher
	events  chan fsnotify.Event
	errors  chan error
	done    chan struct{}
	stop    windows.Handle // An event that ends read.
	running sync.WaitGroup
}

func newFolders(root string) (folders, <-chan fsnotify.Event, <-chan error, error) {
	outside, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, nil, nil, err
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		outside.Close()
		return nil, nil, nil, os.NewSyscallError("CreateEvent", err)
	}
	t := &tree{root: root, outside: outside, stop: stop,
		events: make(chan fsnotify.Event), errors: make(chan error), done: make(chan struct{})}
	t.running.Go(t.forward)
	started := make(chan error)
	t.running.Go(func() { t.read(started) })
	if err := <-started; err != nil {
		t.Close()
		return nil, nil, nil, err
	}
	return t, t.events, t.errors, nil
}

func (t *tree) Add(folder string) error {
	if !within(t.root, folder) {
		return t.outside.Add(folder)
	}
	_, err := os.Stat(folder)
	return err
}

func (t *tree) Remove(folder string) error {
	if !within(t.root, folder) {
		return t.outside.Remove(folder)
	}
	return nil
}

func (t *tree) Close() error {
	close(t.done)
	err := errors.Join(windows.SetEvent(t.stop), t.outside.Close())
	t.running.Wait()
	close(t.events)
	return errors.Join(err, windows.CloseHandle(t.stop))
}

func (t *tree) tell(event fsnotify.Event) {
	select {
	case t.events <- event:
	case <-t.done:
	}
}

func (t *tree) fail(err error) {
	select {
	case t.errors <- err:
	case <-t.done:
	}
}

// forward passes on what happens outside the root, until that is closed.
func (t *tree) forward() {
	for {
		select {
		case event, ok := <-t.outside.Events:
			if !ok {
				return
			}
			t.tell(event)
		case err, ok := <-t.outside.Errors:
			if ok {
				t.fail(err)
			}
		}
	}
}

// read tells what changes below the root. It sends to started once, when nothing is
// missed any more or it failed.
func (t *tree) read(started chan<- error) {
	// Windows cancels a request when the thread that made it ends.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	name, err := windows.UTF16PtrFromString(t.root)
	if err != nil {
		started <- err
		return
	}
	root, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		started <- os.NewSyscallError("CreateFile", err)
		return
	}
	defer windows.CloseHandle(root)
	ready, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		started <- os.NewSyscallError("CreateEvent", err)
		return
	}
	defer windows.CloseHandle(ready)

	buffer := make([]uint32, 16<<10) // 64 KiB, the most for a network drive, and aligned.
	size := uint32(len(buffer) * 4)
	request := &windows.Overlapped{HEvent: ready}
	ask := func() error {
		return os.NewSyscallError("ReadDirectoryChanges", windows.ReadDirectoryChanges(root,
			(*byte)(unsafe.Pointer(&buffer[0])), size, true,
			windows.FILE_NOTIFY_CHANGE_FILE_NAME|windows.FILE_NOTIFY_CHANGE_DIR_NAME|windows.FILE_NOTIFY_CHANGE_LAST_WRITE,
			nil, request, 0))
	}
	err = ask()
	started <- err
	for err == nil {
		which, waitErr := windows.WaitForMultipleObjects([]windows.Handle{t.stop, ready}, false, windows.INFINITE)
		if waitErr != nil || which == windows.WAIT_OBJECT_0 {
			// The buffer belongs to Windows until the request has ended.
			var n uint32
			_ = windows.CancelIoEx(root, request)
			_ = windows.GetOverlappedResult(root, request, &n, true)
			runtime.KeepAlive(buffer)
			if waitErr != nil {
				t.fail(os.NewSyscallError("WaitForMultipleObjects", waitErr))
			}
			return
		}
		var n uint32
		err = windows.GetOverlappedResult(root, request, &n, true)
		switch {
		case errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR), err == nil && n == 0:
			t.fail(fsnotify.ErrEventOverflow) // More than the buffer holds.
		case err == nil:
			t.parse(unsafe.Slice((*byte)(unsafe.Pointer(&buffer[0])), n))
		default:
			err = os.NewSyscallError("GetOverlappedResult", err)
			continue
		}
		err = ask()
	}
	// The root is probably gone. After a failed start nobody listens, but Close follows.
	t.tell(fsnotify.Event{Name: t.root, Op: fsnotify.Remove})
	t.fail(err)
}

// parse tells the changes in what Windows wrote.
func (t *tree) parse(data []byte) {
	for {
		change := (*windows.FileNotifyInformation)(unsafe.Pointer(&data[0]))
		name := windows.UTF16ToString(unsafe.Slice(&change.FileName, change.FileNameLength/2))
		event := fsnotify.Event{Name: filepath.Join(t.root, name)}
		switch change.Action {
		case windows.FILE_ACTION_ADDED, windows.FILE_ACTION_RENAMED_NEW_NAME:
			event.Op = fsnotify.Create
		case windows.FILE_ACTION_REMOVED:
			event.Op = fsnotify.Remove
		case windows.FILE_ACTION_RENAMED_OLD_NAME:
			event.Op = fsnotify.Rename
		case windows.FILE_ACTION_MODIFIED:
			event.Op = fsnotify.Write
		}
		if event.Op != 0 {
			t.tell(event)
		}
		if change.NextEntryOffset == 0 {
			return
		}
		data = data[change.NextEntryOffset:]
	}
}
