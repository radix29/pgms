// Package planview is a reusable TUI control that renders a parsed
// PostgreSQL EXPLAIN plan (internal/explain.Plan) as a tabbed view: a
// graphical operator plan, an expandable tree, the plan's JSON and the plan
// as EXPLAIN's text format writes it. gossms's planview, its SQL Server parts
// (live query statistics, missing indexes) left out.
//
// PlanView knows nothing about pgms' App: like every tuikit control it talks
// outward only through callbacks and getters, so it embeds in a query panel or
// a standalone panel.
package planview
