# Task: Bootstrap planning and documentation for pgmo and pgms

## Context
I'm building PostgreSQL equivalents of my SQL Server tooling. All projects are sibling
repos under `/home/radu/go/`:

| SQL Server project | PostgreSQL project | Role |
|---|---|---|
| `gosmo` | `pgmo` (`/home/radu/go/pgmo`) | Management-object library (SMO-like) |
| `gossms` | `pgms` (`/home/radu/go/pgms`, current working repo) | TUI management tool (SSMS-like) |
| `gotuikit` (likely `/home/radu/go/tuikit`) | shared | Shared TUI library used by both families |

`pgmo` and `pgms` must look, feel and behave like `gosmo` and `gossms`, adapted to
PostgreSQL's object model, catalogs and features. Reuse anything that still makes sense
(structure, UX, keybindings, conventions, patterns, test approach). Don't copy anything
SQL Server-specific.

Confirm the `gotuikit` path and module name from the `go.mod` files of gossms and gosmo
(check `replace` directives and `go.work`) before recording them as the baseline.

## Scope: documentation and planning only
**Do not migrate or write any Go code.** Create only directories and `.md` files.

### Deliverables
1. **Folder structure.** Mirror the directory layout of the siblings (`gossms` for pgms,
   `gosmo` for pgmo). Create empty directories, with `.gitkeep` where needed. No source files.
2. **One shared plan: `pgms/docs/PLAN.md`.** It covers both pgmo and pgms. Use
   phases → steps → substeps with checkboxes, and give each phase an exit criterion, so
   it's easy to adjust later. Cover at least:
   - Feature-parity analysis against gosmo/gossms. Mark each feature *reuse as-is*,
     *adapt*, *replace with a PostgreSQL equivalent* or *drop*.
   - Driver and connection layer.
   - Catalog and metadata layer (`pg_catalog`, `information_schema`).
   - Object model: databases, schemas, tables, views, functions, roles, extensions, tablespaces, etc.
   - Query execution and results UI.
   - Object explorer, scripting (DDL generation) and monitoring (`pg_stat_*`).
   - Testing strategy, based on the test servers described in `pgms/docs/testing.md`.
   - Packaging and release.
   - **gotuikit changes.** List any changes this project needs in the shared library.
     Mark each one as non-breaking or breaking.
   - Mark which phases belong to pgmo (library) and which to pgms (TUI), and the order
     dependency between them.
   - In `pgmo/docs/`, add a short `PLAN.md` pointer to the shared plan.
3. **Project docs for each repo**, modelled on the siblings and adapted for PostgreSQL:
   `CLAUDE.md`, `ARCHITECTURE.md`, `README.md`, plus any other doc the siblings have
   (e.g. `CHANGELOG.md`, `RELEASE.md`, `OPEN-THREADS.md`, docs index). Read what the
   siblings actually contain before deciding what to create. `README.md` already exists
   in both repos, so update it rather than overwrite it blindly. Preserve `LICENSE`,
   `.gitignore`, `.claude/settings.json`, `bin/` and `docs/testing.md` in pgms.
4. **Upstream baseline section** in each `CLAUDE.md` and in `PLAN.md`. Record the exact
   commit hash and date of gosmo, gossms and gotuikit that this work is based on. Add a
   short procedure for later checking `git log <baseline>..HEAD` in those repos for fixes
   or features that should also be applied here.

## Environment
- Test PostgreSQL servers (4 instances on `ubusql1` and `ubusql2`) are described in
  `pgms/docs/testing.md`. Read it first and treat it as the source of truth for
  hosts, ports, versions and access. Reference it from the docs instead of duplicating
  it. If it is missing something the plan needs (e.g. available extensions), check the
  servers over ssh.
- Never write credentials into any file.
- You may install tooling that helps development (e.g. `psql`, `pgcli`, `pg_dump`). Tell me what you install.

## Constraints
- `gotuikit` is shared by other projects. You may propose changes to it, but **don't
  apply any without my approval.** For each proposal give:
  - what changes and why;
  - whether it is breaking or non-breaking;
  - the impact on gosmo and gossms.
  Apply it only after I approve.
- This task is docs only, so propose gotuikit changes in the plan and don't edit that repo.
- Treat gosmo and gossms as read-only references.
- Don't commit unless I ask.

## Process
- Read the siblings first and base everything on what is actually there.
- If something is ambiguous, ask me before guessing. For each question give 2–4
  concrete options and say which you recommend. Likely open decisions:
  - Driver: `pgx` vs `lib/pq`.
  - Minimum supported PostgreSQL version.
  - Module layout: separate modules with `replace`/`go.work` vs published versions.
  - v1 scope for features with no clean PostgreSQL equivalent (Agent jobs, SSIS, Always On, etc.).
  - Naming: package names, binary names, config file locations.

## Output when done
Short summary: files created in each repo, the baseline commits recorded, proposed
gotuikit changes awaiting approval, open questions (with options), and anything installed.
