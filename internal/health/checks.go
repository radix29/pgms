package health

import (
	"time"

	"github.com/radix29/pgmo"
)

// Checks are every check, in the report's order: the database's, then the
// server's.
var Checks = []*Check{
	{ID: "invalid-indexes", Title: "Invalid indexes", Scope: ScopeDatabase, run: invalidIndexes},
	{ID: "duplicate-indexes", Title: "Duplicate indexes", Scope: ScopeDatabase, run: duplicateIndexes},
	{ID: "unused-indexes", Title: "Unused indexes", Scope: ScopeDatabase, run: unusedIndexes},
	{ID: "unindexed-foreign-keys", Title: "Foreign keys, no index", Scope: ScopeDatabase, run: unindexedForeignKeys},
	{ID: "no-primary-key", Title: "No primary key", Scope: ScopeDatabase, run: noPrimaryKey},
	{ID: "vacuum-overdue", Title: "Overdue vacuum, analyze", Scope: ScopeDatabase, run: vacuumOverdue,
		PrimaryOnly: "it does not vacuum, and counts no dead rows"},
	{ID: "autovacuum-score", Title: "Autovacuum backlog", Scope: ScopeDatabase, run: autovacuumScore,
		MinVersion: pgmo.PostgreSQL19, PrimaryOnly: "it does not vacuum"},
	{ID: "table-age", Title: "Table XID age", Scope: ScopeDatabase, run: tableAge},
	{ID: "sequence-limit", Title: "Sequences near limit", Scope: ScopeDatabase, run: sequenceLimit},
	{ID: "public-create", Title: "Schemas open to PUBLIC", Scope: ScopeDatabase, run: publicCreate},
	{ID: "cache-hit", Title: "Cache hit ratio", Scope: ScopeDatabase, run: cacheHit},
	{ID: "temp-files", Title: "Temporary files", Scope: ScopeDatabase, run: tempFiles},
	{ID: "bloat", Title: "Table bloat", Scope: ScopeDatabase, run: bloat, OnRequest: true, timeout: 10 * time.Minute,
		Needs: "a superuser or a member of pg_stat_scan_tables"},

	{ID: "database-age", Title: "Database XID age", Scope: ScopeServer, run: databaseAge},
	{ID: "old-transactions", Title: "Old transactions", Scope: ScopeServer, run: oldTransactions},
	{ID: "replication-slots", Title: "Replication slots", Scope: ScopeServer, run: replicationSlots},
	{ID: "checkpoints", Title: "Requested checkpoints", Scope: ScopeServer, run: checkpoints,
		PrimaryOnly: "its restartpoints follow the primary's checkpoints"},
	{ID: "hba-rules", Title: "Authentication rules", Scope: ScopeServer, run: hbaRules,
		Needs: "a superuser, or SELECT on pg_hba_file_rules and EXECUTE on its function"},
	{ID: "md5-passwords", Title: "MD5 passwords", Scope: ScopeServer, run: md5Passwords, Needs: "a superuser"},
	{ID: "superuser-logins", Title: "Superuser logins", Scope: ScopeServer, run: superuserLogins},
}
