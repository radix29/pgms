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
