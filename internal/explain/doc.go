// Package explain parses EXPLAIN (FORMAT JSON) — estimated or analyzed, as
// pgmo's Database.Explain returns it or as auto_explain logs it — into an
// operator tree, with the figures a plan viewer derives from it: each node's
// own time, cost and buffers, its rows over every loop, and how far the
// planner's row estimate was off. gossms's showplan, over pgmo's parser
// (pgmo.ParseExplainJSON). Pure data: no TUI or database dependencies.
package explain
