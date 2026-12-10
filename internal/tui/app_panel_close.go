package tui

import (
	"runtime/debug"

	"github.com/radix29/tuikit/layout"
)

// app_panel_close.go is closing a panel and quitting. A query panel with an
// open transaction asks first (confirmOpenTransaction); gossms's save
// prompt for unsaved text comes with File > Save (P9.7), and until then
// EmergencySave is what keeps a crashed session's text.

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
//
// A query panel whose session holds an open transaction asks first.
func (a *App) requestClosePanel(i int) {
	p := a.panels.PanelAt(i)
	if !layout.PanelClosable(p) {
		return
	}
	qp, ok := p.(*QueryPanel)
	if !ok {
		a.closePanelAt(i)
		return
	}
	a.confirmOpenTransaction(qp, "closing the window", func() { a.closePanelByPointer(qp) })
}

// closePanelByPointer closes p by finding its index now: a prompt's
// callback holds the panel, whose index may have moved meanwhile.
func (a *App) closePanelByPointer(p layout.Panel) {
	for i := range a.panels.Count() {
		if a.panels.PanelAt(i) == p {
			a.closePanelAt(i)
			return
		}
	}
}

// requestQuit implements Ctrl+Q / File > Exit: offers to commit every query
// panel's open transaction before tearing the screen down, and abandons the
// quit if a prompt is cancelled or a commit fails. It reports whether
// quitting went through; a prompt quits from its callback.
func (a *App) requestQuit() (quitting bool) {
	var pending []*QueryPanel
	for i := range a.panels.Count() {
		if qp, ok := a.panels.PanelAt(i).(*QueryPanel); ok && qp.hasOpenTransaction() {
			pending = append(pending, qp)
		}
	}
	if len(pending) == 0 {
		a.quit()
		return true
	}
	a.askBeforeQuit(pending, 0)
	return false
}

// askBeforeQuit walks panels from index i, asking about each one's open
// transaction, and quits once it runs off the end. Recursion through the
// dialogs' callbacks, since each answer (and its COMMIT) must land before
// the next question; panels are re-checked as reached, as one may have
// closed meanwhile.
func (a *App) askBeforeQuit(panels []*QueryPanel, i int) {
	for i < len(panels) && (!a.panelHosted(panels[i]) || !panels[i].hasOpenTransaction()) {
		i++
	}
	if i >= len(panels) {
		a.quit()
		return
	}
	a.confirmOpenTransaction(panels[i], "exiting", func() { a.askBeforeQuit(panels, i+1) })
}

func (a *App) closeActivePanel() {
	if i := a.panels.ActiveIndex(); i >= 0 {
		a.requestClosePanel(i)
	}
}
