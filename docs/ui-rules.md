# UI rules

Rules for `internal/tui` that the code doesn't make obvious — each is a bug
that shipped, in goSSMS or here. `ARCHITECTURE.md` has the reasoning behind
the mouse and async rules. The library-level form of the widget, dialog,
overlay and gesture rules is tuikit's `ARCHITECTURE.md` (`~/go/tuikit`), which
owns them.

## Inherited from goSSMS

**Every rule in goSSMS's `docs/ui-rules.md` (`~/go/gossms/docs/ui-rules.md`,
at the baseline in `CLAUDE.md`) applies to pgMS** wherever the same widget,
dialog or panel exists — its sections *Editor, widgets and grids*, *Dialogs
and the clipboard*, *Panels, toolbars and grid hosts* and *Mouse, overlays,
and async UI*. Read the relevant section there before writing the
corresponding pgMS code. When a rule is ported with its code, restate it here
in pgMS's terms and add a pointer to its test.

Rules that name a SQL Server feature (Agent, Always On, Query Store, Live
Query Statistics, Extended Events) apply to the pgMS feature that replaces it
(`PLAN.md` § Feature-parity analysis) when the mechanism is the same.

## pgMS-specific

Added as code lands. Expected first entries:

- **Dollar-quoted bodies are one token** to the highlighter, the
  Ctrl+Enter statement finder and the completion scanner alike — all three go
  through `internal/sqltext`; none lexes on its own.
- **A query tab's database is fixed by its connection.** Changing it
  reconnects the tab; the status bar shows the database from the session
  (`current_database()`), never from what the picker last asked for.
- **Transaction state is shown, not guessed**: the status bar reads it from
  pgconn's `TxStatus` after each statement (`I`, `T`, `E`).

### Panels

- **One line between frames, never two or three** (gossms `dbcbd7c`,
  `856b76f`, `8547c18`). The panels share one frame (tuikit
  `PanelManager.SetFramed`, its focus set by `syncActivePanelFocus`), and
  Object Explorer's frame and theirs share the splitter bar as one border
  (`newVerticalSplitter`, `Splitter.SetJoinedFrames`), drawn after both
  frames so it joins their lines. The explorer's scrollbar is inset
  (`TreeView.SetInsetScrollbar`): a press on the bar is a resize. A grid
  flush against the frame calls `SetFrameEdges` for each side touching it
  and `SetFrameBottom` when a frame or splitter line is the next row down
  (not over the Details chart strip, which opens with a text bar); an
  editor there calls `Editor.SetFrameEdges` the same way. The Details
  selector treats the object pane's │ divider as its right frame and drops
  its trailing bar; the divider draws ┤ where the selector's header line
  meets it. A new panel grid, editor or viewport does the same. Property
  sheets need nothing: tuikit's `PropertySheet` frames its forms. Test:
  `TestWorkspaceFrameTracksLayoutAndFocus`.

### Footer

- **The footer is ten fixed buttons, Midnight Commander's function-key bar**
  (gossms `a048389`, `ae7c604`, `10f5be3`, `12a99d6`, `b8b09e4`;
  `status_menu.go`). Help is always 1 and Quit always 10; the focused pane's
  actions fill the slots between, the rest blank buttons that do nothing,
  sharing the width equally (`ToolRow.Uniform`). Labels are CamelCase with no
  spaces or dots; each lists shorter forms (`statusAction.abbreviated`), the
  last at most four columns, and `layoutStatusRow` steps every label down
  before giving up on the slots. Only then does the row pack, blank slots
  dropped but numbers kept (a packed row still ends `10Quit`), and only then
  does the remaining suffix go behind More, by full label. Alt+1..9 and Alt+0
  press them; a panel's open menu takes Alt+digit first. Footer buttons are
  not Tab stops. Tests: `status_menu_test.go`.
- **Every footer button is an existing command behind its existing gate**,
  asked again when the click lands, and only while the context it was drawn
  for (focus, panel, selection, Details row) still holds: a More menu opened
  over one selection must not run its Properties on the next.
- **Action order is stable.** Explorer: Connect, Disconnect, Refresh, then
  Properties where the node has a sheet; Details: Enter, Up (not at a server
  root), Refresh, Properties of the row's object (none for a multi-row
  selection); then ObjectExplorerDetails (Explorer visible, Details not shown)
  or ObjectExplorer (Explorer hidden), and Quit. gossms's NewQuery and Monitor
  take their slots when P9 and P11 bring them, moving the later numbers up as
  gossms numbers them.
- **Details Enter opens the selected row's child**, as double-click does
  (`DetailBrowser.OnRowEnter`, after the grid declines Enter); footer 2Enter
  is the same action.
- **Object Explorer hides its selection while unfocused**
  (`SetHideInactiveSelection`): the highlight marks where the keys and the
  footer's actions go.
