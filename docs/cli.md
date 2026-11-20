# Command line

**Post-v1 (`PLAN.md` P16).** Placeholder so the docs set mirrors goSSMS.

pgMS's command line will follow goSSMS's contract
(`~/go/gossms/docs/cli.md` at the baseline in `CLAUDE.md`):
`pgms <group> <command> [arguments] [options]`, profiles named in the TUI,
an `--allow` ceiling enforced by a statement classifier over
`internal/sqltext` (read, write, ddl, admin), `text`/`json`/`jsonl`/`csv`/
`tsv`/`markdown` output in one envelope, exit codes that name the failure, an
always-on audit log beside `config.json`, and `agent guide`/`agent schema` for
AI agents.

PostgreSQL-specific points to settle when P16 starts:

- Classification of utility statements (`VACUUM`, `ANALYZE`, `REINDEX`,
  `CLUSTER`, `COPY`, `DO` blocks, function calls with side effects).
- `--transaction rollback` for DDL (PostgreSQL DDL is transactional — an
  advantage over goSSMS).
- Profiles that are libpq service names.
