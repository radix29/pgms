// Package tui is pgms's application: the app shell, Object Explorer, Details,
// Properties, query panels and dialogs, over tuikit.
package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/loop"
)

// App is the root of the application. Only the plumbing every later part
// leans on exists so far — the wake queue, the status text, the panel stack
// and quitting; P7.4 builds the frame (menus, toolbars, dialogs, event loop)
// around it, as gossms's App.
type App struct {
	// screen is nil until Run (P7.4) initialises it, and in every App a test
	// builds.
	screen tcell.Screen

	// panels is the right-hand stack of tabs; the query panels in it are what
	// EmergencySave keeps.
	panels *layout.PanelManager

	// statusText is the status bar's message.
	statusText string

	// wake is the queue background goroutines hand results to the UI
	// goroutine through (see postAndWake), and the gate ordering quit's
	// screen.Fini() against a wake in flight (tuikit's loop.Poster).
	wake loop.Poster
}

// postAndWake queues fn to run on the UI goroutine and immediately wakes the
// event loop, without waiting for an unrelated key or mouse event. Call it from
// a background goroutine, never from the UI goroutine.
//
// This is how every background operation in internal/tui reports its result,
// and the only way one should: writing the two calls out by hand invites
// nesting the wakeup inside the very closure waiting to be drained, which never
// fires.
func (a *App) postAndWake(fn func()) { a.wake.Post(fn) }

// drainPending runs the callbacks background goroutines have posted. The event
// loop calls it at the top of every iteration; tests without an event loop call
// it by hand.
func (a *App) drainPending() { a.wake.Drain() }

// quit ends the event loop and restores the terminal. It is the immediate
// form, for the emergency paths (SaveOnSignal); user actions will want a
// requestQuit (P7.4) that offers to save unsaved query panels first.
//
// a.wake.Close marks the app quitting and calls Fini() under the lock a wake
// sends under, so a racing wake either completes its send first or sees the
// close and skips it, never sending on the closed channel.
//
// screen is nil for an App built without Run, and quitting (a.wake.Closed) is
// what everything else keys off, so it must be set either way.
func (a *App) quit() {
	a.wake.Close(func() {
		if a.screen != nil {
			a.screen.Fini()
		}
	})
}

// setStatus puts msg on the status bar.
func (a *App) setStatus(msg string) {
	a.statusText = msg
}
