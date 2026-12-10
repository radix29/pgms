// Package tui is pgms's application: the app shell, Object Explorer, Details,
// Properties, query panels and dialogs, over tuikit. Everything here knows
// about pgmo and config.Connection; tuikit knows nothing of either.
//
// The frame (this file, app_events.go, app_focus.go, app_dialogs.go, menu.go
// and the dialogs they open) is gossms's internal/tui at ffa8e8b6afc7 adapted:
// what stays is every mechanism whose action exists in pgms yet; the rest
// arrives with the phase that brings its action (docs/open-threads.md § P7.4).
package tui

import (
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/clipboard"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/loop"
	"github.com/radix29/tuikit/theme"
)

// App is the root application struct, owning the screen and every UI panel —
// the one place tuikit controls are bound to PostgreSQL-specific behaviour.
type App struct {
	// screen is nil until Run initialises it, and in every App a test builds
	// without setScreen.
	screen tcell.Screen

	explorerSplit *layout.Splitter

	explorer *ObjectExplorer

	// detailBrowser is the always-present Object Explorer Details panel (see
	// DetailBrowser.Closable), the first in panels. Its own field rather than
	// found via panels: every selection change feeds it.
	detailBrowser *DetailBrowser

	// panels is the right-hand stack of tabs; the query panels in it are what
	// EmergencySave keeps.
	panels *layout.PanelManager

	// drag is the Object Explorer node drag toward the query editor: armed by
	// a Button1 press over a draggable node, started past the threshold,
	// dropped on release (handleMouse, routeRelease, dropExplorerNode).
	drag core.Drag[*explorerNode]

	// buttonPress tracks whether Button1 is held, wherever the gesture
	// started. The per-widget latches only catch a resend staying inside one
	// widget; this lets handleMouse tell a drag that started elsewhere and
	// drifted across the status row from a fresh press there.
	buttonPress core.PressLatch

	// gestureOwner is the region that claimed the Button1 press currently
	// held. Without it a drag that wanders out of its region is handed to
	// whatever it wanders over: crossing the splitter would resize the panes.
	// Released on ButtonNone.
	gestureOwner core.Gesture[appGestureOwner]

	// gestureOverlay holds the modal layer as it stood when the current
	// gesture began (overlaySnapshot), so handleMouse can drop held Button1
	// once a dialog, context menu or menu dropdown has opened or closed since.
	gestureOverlay core.OverlayGuard[overlayStack]

	menuBar     *controls.MenuBar
	toolbar     *controls.Toolbar
	contextMenu *controls.ContextMenu

	// statusText is the status line's message.
	statusText string

	// statusRect is the footer's message line, statusMenuRect its button row
	// below (status_menu.go); both zero while the terminal is too small.
	statusRect, statusMenuRect core.Rect

	// statusMenu is the button row as last drawn: the click and Alt+digit
	// paths act on what is on screen.
	statusMenu *controls.ToolRow

	// statusHistoryDialog records every status message from startup, open or
	// not, and logStatus feeds it from background goroutines, so unlike every
	// other dialog (app_dialogs.go) it is built eagerly in buildUI.
	statusHistoryDialog *StatusHistoryDialog

	// modals holds every dialog built so far, registered by dialogOf, and the
	// live z-order of the open ones (see dialog_stack.go).
	modals dialogs.Stack

	cfg *config.Config

	// connections is Object Explorer's connections, one root each, in the
	// order they were made (app_connections.go).
	connections []*db.ServerConn

	// groupBySchema is View > Group by Schema (P8.3), off at startup and
	// never saved: flat schema.name lists, goSSMS's default. Flipped by
	// toggleGroupBySchema (View menu, Alt+G, the explorer's title button).
	groupBySchema bool

	// savedFilters remembers each filtered folder's nodeFilter by identity
	// (filterKey), so a reconnect or a Refresh above it comes back filtered;
	// session only. filterMu guards it: fetchChildren restores from it on the
	// loading goroutine, applyNodeFilter writes from the UI goroutine.
	savedFilters map[filterKey]*nodeFilter
	filterMu     sync.Mutex

	// completion is IntelliSense's catalog snapshots, one per server
	// identity and database (completionKey, completion_inventory.go).
	completion map[string]*completionInventory

	// saves is the background config saves (app_saves.go).
	saves appSaves

	// focus is which half of the window has the keyboard.
	focus appFocus

	// lastButtons is the button state of the previous mouse event, which
	// tells pointer motion (coalesced in Run) from a press or release.
	lastButtons tcell.ButtonMask

	// clipDispatcher moves text between the widgets and the system clipboard;
	// reach it through App.clip, which builds it.
	clipDispatcher *clipboard.Dispatcher

	// wake is the queue background goroutines hand results to the UI
	// goroutine through (see postAndWake), and the gate ordering quit's
	// screen.Fini() against a wake in flight (tuikit's loop.Poster).
	wake loop.Poster

	// tasks is the Background Tasks registry (tasks.go), wired to wake by
	// wireTasks.
	tasks loop.Tasks

	// queryPanelCnt numbers new query panels' titles ("Query N").
	queryPanelCnt int

	// startupPath is the file OpenAtStartup named, "" for none, and
	// startupPanel the query panel Run opened it in until the first connect
	// connects it (connectStartupPanel).
	startupPath  string
	startupPanel *QueryPanel

	// reclaiming is true while releaseClosedPanelMemory's background
	// FreeOSMemory is running, so closing several panels in a row queues one
	// reclaim rather than one per panel.
	reclaiming atomic.Bool
}

// readyStatus is the status line's opening message. The keys that work
// before anything is open are on the button row below it (gossms 10f5be3).
const readyStatus = "Ready"

// NewApp constructs the application.
func NewApp() *App {
	a := new(App{
		focus:      focusOnExplorer,
		statusText: readyStatus,
		cfg:        config.Load(),
	})
	// Editors built where the config is out of reach pick the width up from
	// this default; the ones that can reach it call SetIndentWidth as well, so a
	// live change from Options reaches them without a restart.
	editor.SetDefaultIndentWidth(a.cfg.IndentWidth)
	a.wireTasks()
	return a
}

// Run initialises the screen and enters the event loop.
func (a *App) Run() error {
	s, err := core.Init()
	if err != nil {
		return fmt.Errorf("init screen: %w", err)
	}
	a.setScreen(s)
	defer s.Fini()
	defer a.closeConnections()

	applyColorTheme(s, a.cfg.Theme)
	a.buildUI()
	a.layoutAll()
	// Before the Connect dialog, so the dialog opens over the file's panel.
	a.openStartupFile()
	// Open Connect on startup — nothing works without a server. modals.Sync
	// must run before the first draw: draw renders the open dialogs, which
	// are otherwise synced only inside the event loop, so the dialog would not
	// appear until the first keypress.
	a.connectDialog().Show()
	a.modals.Sync()
	a.draw()

	// tcell v3 has no PollEvent/PostEvent; events come from the EventQ()
	// channel, which Fini() closes, so the range exits on quit without a
	// sentinel.
	for ev := range s.EventQ() {
		quit, need := a.handleEvent(ev)
		if quit {
			return nil
		}
		// All-motion tracking sends an event per cell the pointer crosses; a
		// motion event with more already queued is not drawn — the queued one
		// will be, and the last of a burst always is. Presses, releases and
		// wheel notches still draw each, so a widget that lays itself out in
		// Draw (a menu just opened by the press) is on screen before the next
		// event is hit-tested against it.
		if need == skipFrame || need == frameUnlessQueued && len(s.EventQ()) > 0 {
			continue
		}
		a.draw()
	}
	return nil
}

// frameNeed is whether the event handleEvent just dispatched needs a frame.
type frameNeed int

const (
	drawFrame         frameNeed = iota
	frameUnlessQueued           // pointer motion: skippable while more is queued
	skipFrame                   // nothing on screen changed
)

// handleEvent dispatches one event from the queue and reports whether the
// event loop should quit and whether the event needs a frame. Run owns the
// drawing, so a test can count frames across an event sequence.
func (a *App) handleEvent(ev tcell.Event) (quit bool, need frameNeed) {
	// Every iteration, whatever woke it: Drain clears the wake coalescing
	// flag before taking the queue, so a post racing this instant still gets
	// its own wake (loop.Poster.Drain).
	a.drainPending()
	if a.wake.Closed() {
		// A posted callback quit (SaveOnSignal).
		return true, skipFrame
	}
	a.modals.Sync()

	// The clipboard's share first: a bracketed paste's markers and every key
	// between them, and the terminal's OSC 52 reply to a Ctrl+V. A buffered
	// key changes nothing on screen, so only keys skip the frame, and a lost
	// end marker never freezes the screen.
	if consumed, skip := a.clip().HandleEvent(ev); skip {
		return false, skipFrame
	} else if !consumed {
		switch e := ev.(type) {
		case *tcell.EventResize:
			a.screen.Sync()
			a.layoutAll()
		case *tcell.EventInterrupt:
			// triggered after background goroutine posts result
		case *tcell.EventKey:
			if a.handleKey(e) {
				return true, skipFrame
			}
		case *tcell.EventMouse:
			a.handleMouse(e)
			// A press, a release and every wheel notch change the button
			// state; motion alone repeats it. Only motion is coalesced.
			btns := e.Buttons()
			if btns == a.lastButtons && btns&wheelButtons == 0 {
				need = frameUnlessQueued
			}
			a.lastButtons = btns
		}
	}

	// Re-sync before drawing: the event just handled may have opened or
	// closed a dialog, and draw() renders straight from modals.Open().
	a.modals.Sync()
	a.abandonStaleFormat()
	return false, need
}

// wheelButtons is every wheel direction in a tcell.ButtonMask — wheel notches
// arrive as repeated identical masks, but each is a discrete scroll, not motion.
const wheelButtons = tcell.WheelUp | tcell.WheelDown | tcell.WheelLeft | tcell.WheelRight

// postAndWake queues fn to run on the UI goroutine and immediately wakes the
// event loop, without waiting for an unrelated key or mouse event. Call it from
// a background goroutine, never from the UI goroutine.
//
// This is how every background operation in internal/tui reports its result,
// and the only way one should: writing the two calls out by hand invites
// nesting the wakeup inside the very closure waiting to be drained, which never
// fires.
func (a *App) postAndWake(fn func()) { a.wake.Post(fn) }

// drainPending runs the callbacks background goroutines have posted.
// handleEvent calls it at the top of every iteration; tests without an event
// loop call it by hand.
func (a *App) drainPending() { a.wake.Drain() }

// wakeEventLoop nudges the event loop to run one more iteration (drain and
// redraw). From a background goroutine only; see loop.Poster.Wake.
func (a *App) wakeEventLoop() { a.wake.Wake() }

// animateUntil wakes the event loop every period until done closes — the
// redraw clock for a widgets.Spinner, which is drawn from elapsed time and has
// nothing else to repaint it while the work it stands for is quiet
// (loop.Runner.Tick).
func (a *App) animateUntil(what string, period time.Duration, done <-chan struct{}) {
	a.runner().Tick(what, period, done, a.wakeEventLoop)
}

// buildUI creates all UI components from tuikit building blocks.
func (a *App) buildUI() {
	a.explorer = NewObjectExplorer(a)
	a.explorer.Focus(true)

	a.explorerSplit = newVerticalSplitter()

	a.panels = layout.NewPanelManager()
	a.panels.SetFramed(true)
	a.panels.EmptyText = "(no panels open)"
	a.panels.OnCloseTab = a.requestClosePanel
	a.detailBrowser = a.newDetailBrowser()
	a.panels.AddPanel(a.detailBrowser)

	a.menuBar = controls.NewMenuBar()
	a.menuBar.SetMenus(a.buildMenus())
	// Rebuilt on every open, as gossms's, so a submenu listing what is open
	// right now stays current.
	a.menuBar.OnBeforeOpen = func() { a.menuBar.SetMenus(a.buildMenus()) }

	// The toolbar's query buttons; the plan toggles (P12) and Activity
	// Monitor (P11) join them as they land.
	a.toolbar = controls.NewToolbar()
	a.toolbar.SetButtons(a.queryToolbar())

	a.contextMenu = new(controls.ContextMenu{})

	// Every other dialog is built on first use (app_dialogs.go).
	a.statusHistoryDialog = NewStatusHistoryDialog(a)
	a.modals.Register(a.statusHistoryDialog)
}

// newVerticalSplitter is the app's explorer | panels split: the explorer
// starts at 30% and can take at most 80%.
//
// The bar is the one border the explorer's frame and the panels' frame share
// (SetJoinedFrames), not a line between two borders of their own, which cost
// three columns. Focus marks it as always belonging to the focused frame:
// keyboard focus is always on one side or the other, and each draws it as
// part of its box.
func newVerticalSplitter() *layout.Splitter {
	sp := layout.NewSplitter(layout.SplitterVertical, 0.3)
	sp.SetLimits(0.1, 0.8)
	sp.SetJoinedFrames(true)
	sp.Focus(true)
	return sp
}

// layoutAll recalculates every region from current screen size.
func (a *App) layoutAll() {
	// Dialogs first, and above the too-small guard: a dialog that outgrows the
	// terminal draws its borders and button row off-screen while still taking
	// every key, so the smallest sizes are where re-fitting matters most.
	a.modals.Relayout()

	// Zero until placed below: a too-small terminal draws no footer and
	// takes no click on one.
	a.statusRect, a.statusMenuRect = core.Rect{}, core.Rect{}
	if a.statusMenu != nil {
		a.statusMenu.Layout(core.Rect{}, "")
	}
	w, h := a.screen.Size()
	if w < 20 || h < 5 {
		return
	}
	// The footer is two rows: the status line, then the button row.
	const menuH, footerH = 1, 2
	contentH := h - menuH - footerH
	a.statusRect = core.Rect{Y: h - 2, W: w, H: 1}
	a.statusMenuRect = core.Rect{Y: h - 1, W: w, H: 1}

	a.menuBar.SetBounds(0, 0, w)
	labelsEnd := a.menuBar.LabelsEnd() + 1 // one blank column after Help
	a.toolbar.SetBounds(labelsEnd, 0, w-labelsEnd)
	a.explorerSplit.SetBounds(0, menuH, w, contentH)

	// A hidden explorer is a collapsed first pane: an empty FirstRect, and
	// the panels get the whole width. Otherwise both rects take the bar's
	// column, where the two frames share a border.
	left := a.explorerSplit.FirstRect()
	right := a.explorerSplit.SecondRect()
	a.explorer.SetBounds(left.X, left.Y, left.W, left.H)
	a.panels.SetBounds(right.X, right.Y, right.W, right.H)
}

func (a *App) draw() {
	s := a.screen
	w, _ := s.Size()
	s.Clear()
	// Clear leaves the terminal cursor where it was. An Editor shows it while
	// it draws active and nothing else ever hides it; whatever is active this
	// frame shows it again below.
	s.HideCursor()

	a.menuBar.Draw(s)
	a.toolbar.Draw(s)
	if !a.explorerHidden() {
		a.explorer.Draw(s)
	}

	// Status line. DrawTextLine, not DrawTextClipped: a status can carry an
	// error joined from several, and DrawTextClipped drops the line break,
	// running the second message into the first without a space.
	if r := a.statusRect; r.W > 0 {
		statusStyle := theme.StyleStatusBar()
		core.FillRect(s, r, ' ', statusStyle)
		core.DrawTextLine(s, 1, r.Y, r.W-2, statusStyle, a.statusText+a.runningTasksSuffix())
	}
	a.drawStatusMenu(s)
	// After the footer: a panel's floating menus must stay above it.
	a.panels.Draw(s)
	// After both frames: the bar joins the edges they each drew on it.
	a.explorerSplit.Draw(s)

	// Overlays last, so the panels and status bar don't paint over the rows the
	// menu dropdown and context menu extend into.
	a.menuBar.DrawOverlay(s)
	a.toolbar.DrawOverlay(s)
	if !a.explorerHidden() {
		a.explorer.DrawOverlay(s)
	}
	a.drawDragGhost(s, w)

	// Modal dialogs, drawn bottom-to-top so a nested dialog paints over its
	// parent. An open one has the keyboard, so an editor beneath it, still
	// drawn active, must not leave its cursor blinking inside the dialog; an
	// editor in the dialog shows it again.
	if a.modals.Top() != nil {
		s.HideCursor()
	}
	a.modals.Draw(s)

	// The context menu tops everything: it can open over a dialog's field.
	a.contextMenu.DrawOverlay(s)

	s.Show()
}

// quit tears the screen down unconditionally — Fini closes EventQ(), ending
// Run's loop. User actions want requestQuit instead.
//
// a.wake.Close marks the app quitting and calls Fini() under the lock a wake
// sends under, so a racing wakeEventLoop either completes its send first or
// sees the close and skips it, never sending on the closed channel.
//
// screen is nil for an App a test builds without setScreen, and quitting
// (a.wake.Closed) is what everything else keys off, so it must be set either
// way.
func (a *App) quit() {
	a.wake.Close(func() {
		if a.screen != nil {
			a.screen.Fini()
		}
	})
}

// setStatus puts msg on the status bar and in the status history.
func (a *App) setStatus(msg string) {
	a.statusText = msg
	// nil for an App a test builds without buildUI.
	if a.statusHistoryDialog != nil {
		a.statusHistoryDialog.Record(msg)
	}
}

// logStatus records msg in the log file and the status-history dialog but,
// unlike setStatus, leaves a.statusText alone — for diagnostic detail that
// shouldn't clobber the status bar, such as a config-save failure.
func (a *App) logStatus(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	log.Print(msg)
	if a.statusHistoryDialog != nil {
		a.statusHistoryDialog.Record(msg)
	}
}
