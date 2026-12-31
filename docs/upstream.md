# Upstream

What pgmo and pgms take from their sibling repos: the commits they are modelled
on, how to check for changes to port, and changes made to tuikit.

## Upstream baseline

pgmo and pgms are modelled on these commits. Module paths and locations were
read from the siblings' `go.mod` files: gossms requires
`github.com/radix29/gosmo` and `github.com/radix29/tuikit` with active
`replace … => ../gosmo` and `replace … => ../tuikit`; there is no `go.work`
anywhere under `~/go`. **"gotuikit" is `github.com/radix29/tuikit` at
`~/go/tuikit`** — there is no repo named `gotuikit`.

| Repo | Module | Path | Baseline commit | Commit date | Nearest tag |
|---|---|---|---|---|---|
| gosmo | `github.com/radix29/gosmo` | `~/go/gosmo` | `d810830fbf475168b576384c007b73e29fb9c646` | 2026-12-30 22:35:35 +01:00 | `v0.7.2-23-gd810830` |
| gossms | `github.com/radix29/gossms` | `~/go/gossms` | `b0081352c40f96eef5e225c17f6211ca6d1ea32a` | 2026-12-30 22:35:48 +01:00 | `v1.1.0-78-gb0081352` |
| tuikit | `github.com/radix29/tuikit` | `~/go/tuikit` | `4d277feb0c030cdaeb4825863626df8f97e0eab1` | 2026-12-30 18:49:10 +01:00 | `v0.3.1-18-g4d277fe` |
| gotuipic | `github.com/radix29/gotuipic` | `~/go/gotuipic` | `f552036a8246efc21015e3b1ff123491650bcf1a` | 2026-11-26 15:38:17 +01:00 | `v0.0.4-1-gf552036` (pgms and gossms require v0.0.4) |

Toolchain at baseline: Go 1.27 (siblings' `go` directive 1.27.4; local
`go1.27.3`), tcell v3.6.0, displaywidth v0.11.0.

### Checking upstream for changes to port

Run periodically, and before each pgmo/pgms release:

```bash
cd ~/go
git -C gosmo  fetch -q && git -C gosmo  log --oneline --no-merges d810830fbf47..origin/main
git -C gossms fetch -q && git -C gossms log --oneline --no-merges b0081352c40f..origin/main
git -C tuikit fetch -q && git -C tuikit log --oneline --no-merges 4d277feb0c03..origin/main
git -C gotuipic fetch -q && git -C gotuipic log --oneline --no-merges f552036a8246..origin/main
# detail for one commit, excluding tests and SQL Server-only files:
git -C gosmo show --stat <sha>
```

1. For each commit, decide: **port** (a fix or feature whose idea applies to
   PostgreSQL — a UI bug, a convention, a test technique), **n/a** (SQL
   Server-only), or **already** (pgmo/pgms has it).
2. Port with a commit message citing the upstream sha (`port gossms ffa8e8b: …`).
3. tuikit and gotuipic are *dependencies*, not references: a new tag there is a
   `go.mod` bump (P15), not a port — but read their commits for behaviour
   changes pgms must follow.
4. Record the review in [Upstream sync log](#upstream-sync-log), then move the
   baseline row (here **and** in `~/go/pgmo/CLAUDE.md`) to the reviewed commit.

## tuikit changes

tuikit (`github.com/radix29/tuikit`, `~/go/tuikit`) is shared, and gosmo does
not import it. A change is **announced to the author before it is made** (what,
why, breaking or not, impact on gossms), then logged here until a tag holds it.

None pending: T22–T25 are in tuikit v0.3.1.

Stdlib-only helpers belong in `gokit` (`decisions.md` D11), not tuikit.

## Upstream sync log

The review that set the baseline above, one row per repo, and any partial
review since (procedure:
[Checking upstream](#checking-upstream-for-changes-to-port)). Rows are dropped
when the next full review is logged. A partial review says which commits it took.

| Date | Repo | Reviewed range | Ported | n/a | Notes |
|---|---|---|---|---|---|
| 2026-12-30 | gossms | `f842eab..b0081352` (77) | `50562029` (W133), `15e9aab5` (W134), `41b89586` (W135), `981d3ab5` (W136), `363ee613` (W137), `fb556612`, `e0e31210`, `8ff9808c`, `90f5dd76`, `6bf0fd03`, and cases from `12583cac`, `edcf7ea7`, `f0ddf96b`, `394a5cd3`, `f1228236`, `130d8284` (W138), `782af898`, `2191f640`, `6e8e7f59`, `8de8a622` (W139), `6c857791`, `c15e18ff` (W140), `130d8284`'s `docs/unverified` (W141) | SQL Server's own: Agent jobs, SSIS, availability groups, external data sources and Azure storage, Fabric, table hints, `FULLTEXT`, spatial and XML index options, `9a059ac4`, `59cf62f3`, `2f105bb8`, `afca836f` (`TOP … WITH TIES`). Tests and docs: `215eac3d`, `17566168`, `c49515e1`, `c41ec587`, `ca52c339`, `117e37ee`, `9a15bf8f`, `c33f16b2` | Already in pgms: `e0c074ec`, `b46679ad`, `71874279`, `761e1a77`, `0c561c01`, `769e39ed`, `989e35e7`, `fdd078a7`, `77b0d4e2`, `fef70ac7`, `e61c798a`, `a7cfebc2`. Not ported: VALUES as a source template (`6bf0fd03`). W139 differs: PostgreSQL has no cumulative wait times, so it ranks sampled sessions. Next to review: what follows `b0081352` |
| 2026-12-30 | gosmo | `4366e2c..d810830` (22) | — | 21: Agent, SSIS, availability groups, Entra for Azure storage, index keys for hints, T-SQL literals (`pg_dump` writes ours), docs | `dad026f` (waiting tasks) is covered by W139 with no new pgmo read |
| 2026-12-30 | tuikit | `fd67186..4d277fe` (15) | `59f5f9d` (W136), `3d4594b`, `f6368ed` (W140) | `1f21d3e`, `ed4cd14`, `0514e76` (for gossms's job steps and completion) | The DataGrid and menu fixes (`94faa7c`, `963b652`, `645d265`) come with the build (W132). pgms now needs a tuikit tag after v0.3.1: W136 and W140 use API it lacks |
| 2026-12-30 | gotuipic | `f552036`, nothing new | — | — | |
