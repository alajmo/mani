package misc

import (
	"runtime"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestThreadSafeWriter_OneDrawWaitsForABusyEventLoop(t *testing.T) {
	// The event loop is not running, as when it is suspended for an editor:
	// a draw waits for it. Output that streams in meanwhile doesn't schedule
	// more draws, each waiting as well.
	prev := App
	App = tview.NewApplication()
	t.Cleanup(func() { App = prev })

	w := NewThreadSafeWriter(tview.NewTextView())
	before := runtime.NumGoroutine()
	for range 5 {
		if _, err := w.Write([]byte("line\n")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * writerDrawInterval)
	}
	if waiting := runtime.NumGoroutine() - before; waiting > 1 {
		t.Fatalf("%d draws are waiting for the event loop, want 1", waiting)
	}

	// The event loop draws what is waiting, and the next write schedules a
	// draw again
	screen := tcell.NewSimulationScreen("")
	App.SetScreen(screen)
	done := make(chan error)
	go func() { done <- App.Run() }()
	deadline := time.Now().Add(5 * time.Second)
	for w.drawScheduled.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the draw that was waiting never ran")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := w.Write([]byte("line\n")); err != nil {
		t.Fatal(err)
	}
	if !w.drawScheduled.Load() {
		t.Fatal("no draw was scheduled after the event loop drew")
	}
	// It's drawn before the event loop stops
	for w.drawScheduled.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the draw never ran")
		}
		time.Sleep(10 * time.Millisecond)
	}
	App.Stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
