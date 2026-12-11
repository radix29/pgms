// Package dashboard lays out the Activity Monitor's dashboards: History (the
// last 30 minutes) and Sample (the newest reading), each in four sections —
// server activity (sessions by state, transactions, cache hits, tuples,
// temporary files), waits, data I/O, and checkpoints and WAL.
//
// It is a leaf of the application layer, like planview and sqlparse: it depends
// on tuikit and the standard library, never on internal/tui, and knows nothing
// about PostgreSQL, connections or collection. Its input is a plain view model
// (view.go), so the Activity Monitor panel and cmd/amdemo draw the same
// dashboards.
//
// A dashboard draws into a fixed-size canvas, not the terminal: a full dashboard
// exceeds most terminals, so the caller renders once at canvas size and scrolls
// a viewport. The *CanvasW/*CanvasH constants are those sizes.
package dashboard
