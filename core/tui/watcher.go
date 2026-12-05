package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/alajmo/mani/core/tui/misc"
)

// WatchFiles reloads the config of app when one of files is written. The
// watch is set up before the TUI is started: what can't be watched (an inotify
// limit that is reached) is an error then, while the terminal is as it is. An
// error of the watch later stops the TUI with it.
func WatchFiles(app *App, files ...string) error {
	if len(files) < 1 {
		return nil
	}

	w, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("watching the config for changes: %w", err)
	}
	for _, p := range files {
		st, err := os.Lstat(p)
		if err == nil && st.IsDir() {
			err = fmt.Errorf("%s is a directory", p)
		}
		if err == nil {
			err = w.Add(filepath.Dir(p))
		}
		if err != nil {
			_ = w.Close()
			return fmt.Errorf("watching the config for changes: %w", err)
		}
	}

	go func() {
		defer func() {
			_ = w.Close()
		}()
		watchLoop(w.Events, w.Errors, files, reloadDelay, func() string { return misc.FilesState(files...) }, app.Reload, misc.StopWithError)
	}()
	return nil
}

// reloadDelay is how long the config has to be left alone before it's
// reloaded.
const reloadDelay = 150 * time.Millisecond

// watchLoop calls reload when one of files has been written.
//
// A save is often several events (truncate, write, rename), and the file isn't
// complete at the first of them. The reload is therefore done once the events
// have stopped for delay, which also makes it one reload per save.
//
// Not every event is a write: other programs change the attributes of a file
// (indexing, backups). state returns a value that is different when a file has
// been written, and nothing is reloaded when it's what it was.
//
// An error of the watch (its queue of events overflowed) is passed to stop,
// and ends it: the config would no longer be reloaded.
func watchLoop(events <-chan fsnotify.Event, errs <-chan error, files []string, delay time.Duration, state func() string, reload func(), stop func(error)) {
	timer := time.NewTimer(delay)
	timer.Stop()
	defer timer.Stop()

	last := state()

	for {
		select {
		case err, ok := <-errs:
			if !ok {
				return
			}
			stop(fmt.Errorf("watching the config for changes: %w", err))
			return
		case e, ok := <-events:
			if !ok {
				return
			}
			if slices.Contains(files, e.Name) {
				timer.Reset(delay)
			}
		case <-timer.C:
			if now := state(); now != last {
				last = now
				reload()
			}
		}
	}
}
