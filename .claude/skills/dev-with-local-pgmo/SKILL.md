---
name: dev-with-local-pgmo
description: How to develop pgms against local, unreleased pgmo or tuikit changes via the go.mod replace directives. Use when a task needs to add or change functionality in pgmo or tuikit (not just pgms) — e.g. pgms needs a pgmo capability or a tuikit widget behaviour that doesn't exist yet.
---

**First, read `~/go/pgmo/CLAUDE.md`** — it is the authority on pgmo's
conventions and does not load automatically from a pgms session.

`pgmo` is the author's own library, not a third-party dependency: add the
capability there rather than working around its absence in pgms.

## The replace directive

`replace github.com/radix29/pgmo => ../pgmo` sits at the bottom of `go.mod`
and is **active during development**, so builds already use `~/go/pgmo`.
Nothing to uncomment; just edit both repos.

Build and test *inside* `~/go/pgmo` (`go build ./...`, `go test ./...`, and
the live tests the change touches against `service=pg15` and
`service=pg18`) before relying on a change from pgms — a pgms build only
compiles the packages it imports.

Once the change is tagged and pushed, comment the `replace` out and bump the
`require` version to the new tag.

## Writing the pgmo side

pgms's "verify against real source, don't guess" rule applies to pgmo too —
read the real code and run catalog SQL on the oldest and newest lab
clusters before writing it.

- A new database-touching method takes `ctx context.Context` first and has
  that one form.
- Never remove or narrow existing pgmo surface for pgms's convenience.

## tuikit

`github.com/radix29/tuikit` (`~/go/tuikit`) is **shared with goSSMS and other
projects**. `replace github.com/radix29/tuikit => ../tuikit` is active, but:

- **Do not edit tuikit without the author's explicit approval.** Propose the
  change first: what and why, breaking or non-breaking, impact on gossms and
  gosmo. Record it in `docs/PLAN.md` § tuikit changes.
- Once approved: read `~/go/tuikit/CLAUDE.md`, its `README.md` § Design
  principles and `ARCHITECTURE.md` § Mouse gestures; build and test inside
  `~/go/tuikit` (`go test ./...`, `staticcheck`); then build **gossms** against
  it too (it shares the `replace`) and run its tests, since a tuikit change
  reaches both apps.
- tuikit imports nothing of pgms, pgmo, gossms or gosmo.
- At release, tag and push tuikit before pgms.
