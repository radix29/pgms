package tui

import (
	"runtime/debug"

	"github.com/radix29/tuikit/layout"
)

// app_panel_close.go is closing a panel and quitting. gossms's prompts — the
// commit an open transaction earns, the save an unsaved query earns — come
// with the query panel (P9); until then nothing open can lose work.

// closePanelAt removes the panel at index i, first releasing what it owns
// through layout.Disposable (a query panel's dedicated connection, an
// in-flight read), which would otherwise run to completion server-side and
// post its result against a panel that is no longer hosted. One interface
// check, not a per-type switch.
func (a *App) closePanelAt(i int) {
	if d, ok := a.panels.PanelAt(i).(layout.Disposable); ok {
		d.Close()
	}
	a.panels.RemovePanel(i)
	a.releaseClosedPanelMemory()
}

// releaseClosedPanelMemory hands a closed panel's heap back to the OS. A
// panel can hold every row of its last result set while open, and dropping
// the panel only makes garbage: Go's pacer collects it whenever it decides to
// and the scavenger returns pages later still. debug.FreeOSMemory does both.
//
// On a background goroutine because it is a full blocking GC plus a scavenge,
// long enough on a multi-gigabyte heap to stall a redraw. Nothing waits on the
// result.
func (a *App) releaseClosedPanelMemory() {
	if !a.reclaiming.CompareAndSwap(false, true) {
		return // one is already running; it will sweep this panel's heap too
	}
	a.safego("reclaiming a closed panel's memory", func() {
		defer a.reclaiming.Store(false)
		debug.FreeOSMemory()
	})
}

// requestClosePanel implements Ctrl+W / File > Close and a tab's [x] button.
// A panel whose layout.Closable reports false can't be closed; the tab bar
// omits its [x] and this is Ctrl+W's backstop.
func (a *App) requestClosePanel(i int) {
	if !layout.PanelClosable(a.panels.PanelAt(i)) {
		return
	}
	a.closePanelAt(i)
}

// requestQuit implements Ctrl+Q / File > Exit. gossms's walks every query
// panel first, offering to commit each open transaction and save each
// unsaved editor, and abandons the quit if a prompt is cancelled; that walk
// comes with the query panel (P9). It reports whether quitting went through.
func (a *App) requestQuit() (quitting bool) {
	a.quit()
	return true
}

func (a *App) closeActivePanel() {
	if i := a.panels.ActiveIndex(); i >= 0 {
		a.requestClosePanel(i)
	}
}
