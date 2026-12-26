package health

import (
	"context"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

// cacheHit judges the share of blocks found in shared buffers.
func cacheHit(ctx context.Context, r *reader) ([]Finding, string, error) {
	if err := r.needCounts(ctx); err != nil {
		return nil, "", err
	}
	s, err := r.ownStats(ctx)
	if err != nil {
		return nil, "", err
	}
	total := s.BlocksHit + s.BlocksRead
	if total < max(r.lim.CacheBlocks, 1) {
		return nil, "", nil
	}
	ratio := float64(s.BlocksHit) / float64(total)
	if ratio >= r.lim.CacheHit {
		return nil, "", nil
	}
	return []Finding{{Severity: Warning, Object: Object{Kind: KindDatabase, Name: r.db.Name}, Counted: true,
		Evidence: fmt.Sprintf("%.1f%% of %s blocks were in shared buffers", 100*ratio, count(total)),
		Explanation: "Many reads leave shared buffers, though the operating system's cache may still answer them. Look first for queries that read " +
			"whole tables (Top Queries by blocks read), then at shared_buffers. A database that is mostly large scans reads so by nature."}}, "", nil
}

// tempFiles judges what sorts and hashes spill to disk.
func tempFiles(ctx context.Context, r *reader) ([]Finding, string, error) {
	if err := r.needCounts(ctx); err != nil {
		return nil, "", err
	}
	s, err := r.ownStats(ctx)
	if err != nil {
		return nil, "", err
	}
	// Never reset, how long it has counted is not known: ten days' worth is
	// asked of the total.
	days, rate := 10.0, "in all"
	if !s.StatsReset.IsZero() {
		days = max(s.SampledAt.Sub(s.StatsReset).Hours()/24, 1)
		rate = "in " + age(s.SampledAt.Sub(s.StatsReset))
	}
	if s.TempFiles == 0 || float64(s.TempBytes) < days*float64(r.lim.TempBytesPerDay) {
		return nil, "", nil
	}
	return []Finding{{Severity: Warning, Object: Object{Kind: KindDatabase, Name: r.db.Name}, Counted: true,
		Evidence: fmt.Sprintf("%s in %s temporary files %s", size(s.TempBytes), count(s.TempFiles), rate),
		Explanation: "Sorts, hashes and materialized results larger than work_mem go to disk. log_temp_files names the statements; raise work_mem " +
			"for those sessions or roles, rather than for the server, since each sort of each session may take it."}}, "", nil
}

// databaseAge finds the databases autovacuum should have frozen by now.
func databaseAge(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.srv.DatabaseAges(ctx)
	if err != nil {
		return nil, "", err
	}
	var out []Finding
	for _, a := range all {
		sev, evidence, past := r.ages(a.XIDAge, a.FreezeMaxAge, a.MultiXactAge, a.MultiXactFreezeMaxAge)
		if !past {
			continue
		}
		f := Finding{Severity: sev, Object: Object{Kind: KindDatabase, Name: a.Name}, Evidence: evidence,
			Explanation: "Its oldest table is past the age at which autovacuum freezes it." + ageExplanation}
		if a.AllowConnections {
			f.Fix = "-- Connected to " + pgsql.CommentSafe(pgsql.QuoteIdent(a.Name)) + ", as a superuser:\nVACUUM (FREEZE, VERBOSE);\n"
		}
		out = append(out, f)
	}
	return out, "", nil
}

// oldTransactions finds what holds vacuum back in every database: long
// transactions, sessions idle in one, and prepared ones left over.
func oldTransactions(ctx context.Context, r *reader) ([]Finding, string, error) {
	sessions, err := r.srv.Sessions(ctx, pgmo.ClientSessions)
	if err != nil {
		return nil, "", err
	}
	const holds = " While it is open vacuum cannot remove any row deleted since, in any table it might read, and its locks stay."
	var out []Finding
	hidden := 0
	for _, s := range sessions {
		switch {
		case s.DetailsHidden:
			hidden++
			continue
		case s.IsCurrent || s.XactStart.IsZero():
			continue
		}
		open := s.SampledAt.Sub(s.XactStart)
		idle := time.Duration(0)
		if strings.HasPrefix(s.State, "idle in transaction") {
			idle = s.SampledAt.Sub(s.StateChange)
		}
		if open < r.lim.Transaction && (idle == 0 || idle < r.lim.IdleInTransaction) {
			continue
		}
		f := Finding{Severity: Warning, Object: Object{Kind: KindSession, Name: strconv.Itoa(s.PID)},
			Evidence: fmt.Sprintf("transaction open %s, %s, role %s in %s", age(open), s.State, pgsql.QuoteIdent(s.Role), pgsql.QuoteIdent(s.Database))}
		if s.ApplicationName != "" {
			f.Evidence += ", " + s.ApplicationName
		}
		call := "pg_cancel_backend"
		if idle > 0 {
			f.Evidence += fmt.Sprintf(" for %s", age(idle))
			f.Explanation = "The client began a transaction and has sent nothing since: an application that forgot to commit, or a query window left open." +
				holds + " idle_in_transaction_session_timeout ends such sessions."
			call = "pg_terminate_backend"
		} else {
			f.Explanation = "One transaction has run for long." + holds
		}
		if open >= r.lim.Ancient {
			f.Severity = Critical
		}
		// The start time keeps the script off a later session with the pid.
		f.Fix = fmt.Sprintf("-- What it has not committed is rolled back.\nSELECT pg_catalog.%s(a.pid)\nFROM pg_catalog.pg_stat_activity a\n"+
			"WHERE a.pid = %d AND a.backend_start = %s;\n", call, s.PID, pgsql.QuoteLiteral(s.BackendStart.UTC().Format("2006-01-02 15:04:05.999999+00")))
		out = append(out, f)
	}
	prepared, err := r.srv.PreparedTransactions(ctx)
	if err != nil {
		return out, "", err
	}
	for _, p := range prepared {
		open := p.SampledAt.Sub(p.PreparedAt)
		if open < r.lim.Prepared {
			continue
		}
		f := Finding{Severity: Warning, Object: Object{Kind: KindTransaction, Name: p.GID},
			Evidence: fmt.Sprintf("prepared %s ago by %s in %s", age(open), pgsql.QuoteIdent(p.Owner), pgsql.QuoteIdent(p.Database)),
			Explanation: "A two-phase commit was prepared and never finished; no session owns it, and it outlives a restart." + holds +
				" Ask its transaction manager which way it was to go.",
			Fix: "-- Connected to " + pgsql.CommentSafe(pgsql.QuoteIdent(p.Database)) + ", as its owner or a superuser, one of:\n" +
				"-- COMMIT PREPARED " + pgsql.CommentSafe(pgsql.QuoteLiteral(p.GID)) + ";\n" +
				"-- ROLLBACK PREPARED " + pgsql.CommentSafe(pgsql.QuoteLiteral(p.GID)) + ";\n"}
		if open >= r.lim.Ancient {
			f.Severity = Critical
		}
		out = append(out, f)
	}
	partly := ""
	if hidden > 0 {
		partly = fmt.Sprintf("the server withheld %s of other roles: that needs pg_read_all_stats", plural(hidden, "session"))
	}
	return out, partly, nil
}

// replicationSlots finds the slots nobody reads, those far behind, and those
// the server has given up on.
func replicationSlots(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.srv.ReplicationSlots(ctx)
	if err != nil {
		return nil, "", err
	}
	var out []Finding
	for _, s := range all {
		held := max(s.RetainedBytes(), 0)
		lost := s.WALStatus == "lost" || s.InvalidationReason != "" || s.Conflicting
		// One that never reserved WAL holds nothing back.
		idle := !s.Active && !s.Temporary && (s.RestartLSN != 0 || s.Xmin != 0 || s.CatalogXmin != 0)
		if !lost && !idle && held < r.lim.SlotBytes {
			continue
		}
		f := Finding{Severity: Info, Object: Object{Kind: KindSlot, Name: s.Name}}
		state := "active"
		if !s.Active {
			state = "inactive"
			if !s.InactiveSince.IsZero() {
				state += " for " + age(s.SampledAt.Sub(s.InactiveSince))
			}
		}
		f.Evidence = fmt.Sprintf("%s slot, %s, holds back %s of WAL", s.Type, state, size(held))
		drop := "SELECT pg_catalog.pg_drop_replication_slot(" + pgsql.QuoteLiteral(s.Name) + ");\n"
		switch {
		case lost:
			why := s.InvalidationReason
			if why == "" {
				why = "WAL " + s.WALStatus
			}
			f.Severity = Critical
			f.Evidence = fmt.Sprintf("%s slot, unusable (%s)", s.Type, why)
			f.Explanation = "The server has removed what its consumer still needed. The standby or subscriber has to be set up again, and the slot dropped."
			f.Fix = "-- Its consumer cannot go on from it.\n" + drop
		case held >= r.lim.SlotCriticalBytes || s.WALStatus == "unreserved":
			f.Severity = Critical
		case held >= r.lim.SlotBytes:
			f.Severity = Warning
		}
		if !lost {
			f.Explanation = "The server keeps the WAL, and for some slots the dead rows, that a slot's consumer has not confirmed, without limit " +
				"unless max_slot_wal_keep_size is set, until the disk is full. "
			if s.Active {
				f.Explanation += "The consumer is connected but behind: look at its own load and the network."
			} else {
				f.Explanation += "Nothing is reading this one: bring its consumer back, or drop the slot if it is gone for good."
				f.Fix = "-- Only if its consumer is gone for good: a standby or subscriber cannot go on without its slot.\n" + drop
			}
		}
		out = append(out, f)
	}
	return out, "", nil
}

// checkpoints judges how many were forced by the WAL written rather than due.
func checkpoints(ctx context.Context, r *reader) ([]Finding, string, error) {
	s, err := r.srv.CheckpointerStats(ctx)
	if err != nil {
		return nil, "", err
	}
	total := s.Timed + s.Requested
	if total < max(r.lim.Checkpoints, 1) || s.Requested <= s.Timed {
		return nil, "", nil
	}
	since := "since the statistics began"
	if !s.StatsReset.IsZero() {
		since = "since " + when(s.StatsReset)
	}
	limit, err := r.srv.SettingByName(ctx, "max_wal_size")
	if err != nil {
		return nil, "", err
	}
	return []Finding{{Severity: Warning, Object: Object{Kind: KindServer, Name: "checkpoints"},
		// The checkpointer's own reset time, not the database's.
		Evidence: fmt.Sprintf("%s of %s requested, not timed, %s; max_wal_size = %s%s", count(s.Requested), count(total), since, limit.Value, limit.Unit),
		Explanation: "Most checkpoints come early, because max_wal_size was reached (or a backup, CREATE DATABASE or CHECKPOINT asked). " +
			"Each makes the next writes log whole pages again. A larger max_wal_size spaces them out, at the cost of disk and a longer crash recovery.",
		Fix: "-- Choose a size the WAL's disk has room for.\n-- ALTER SYSTEM SET max_wal_size = '<size>';\n-- SELECT pg_catalog.pg_reload_conf();\n"}}, "", nil
}

// hbaRules finds the lines that let anyone in, and those that cannot be read.
func hbaRules(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.srv.HBARules(ctx)
	if err != nil {
		return nil, "", err
	}
	var out []Finding
	for _, h := range all {
		file := h.File
		if file == "" {
			file = "pg_hba.conf"
		}
		f := Finding{Object: Object{Kind: KindRule, Name: fmt.Sprintf("%s:%d", file, h.Line)}}
		switch {
		case h.Error != "":
			f.Severity = Critical
			f.Evidence = h.Error
			f.Explanation = "The server cannot read this line. It keeps the rules it last loaded, refuses every reload, and will not start again."
		case h.Method == "trust":
			f.Evidence = strings.TrimSpace(fmt.Sprintf("trust: %s, database %s, user %s %s", h.Type, strings.Join(h.Databases, ","), strings.Join(h.Users, ","), h.Address))
			if h.Type == "local" || loopback(h) {
				f.Severity = Warning
				f.Explanation = "Anyone on the server's own machine logs in as any of these users without a password. peer (for local) or scram-sha-256 asks who they are."
			} else {
				f.Severity = Critical
				f.Explanation = "Anyone who can reach the server from this address logs in as any of these users without a password. Use scram-sha-256."
			}
		default:
			continue
		}
		out = append(out, f)
	}
	return out, "", nil
}

// loopback reports a host line that matches the server's own machine alone.
func loopback(h *pgmo.HBARule) bool {
	if h.Address == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(h.Address)
	if err != nil || !addr.IsLoopback() {
		return false
	}
	mask, err := netip.ParseAddr(h.Netmask)
	// 127.0.0.0/8 is loopback whole; ::1 has only itself.
	return err == nil && (addr.Is4() && mask.AsSlice()[0] == 255 || addr.Is6() && mask.AsSlice()[15] == 255)
}

// md5Passwords finds the roles whose password is stored as an MD5 hash.
func md5Passwords(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.srv.RolePasswords(ctx)
	if err != nil {
		return nil, "", err
	}
	var out []Finding
	for _, p := range all {
		if p.Kind != pgmo.PasswordMD5 {
			continue
		}
		f := Finding{Severity: Warning, Object: Object{Kind: KindRole, Name: p.Role}, Evidence: "password stored as MD5",
			Explanation: "The stored hash is itself enough to log in with, and quick to guess from; PostgreSQL 18 deprecates it. " +
				"Set password_encryption to scram-sha-256 and give the role its password again (its Properties, or psql's \\password)."}
		if !p.CanLogin {
			f.Severity = Info
			f.Evidence += ", the role cannot log in"
		}
		out = append(out, f)
	}
	return out, "", nil
}

// superuserLogins lists the superusers that can log in besides the one the
// cluster was made with.
func superuserLogins(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.srv.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, "", err
	}
	var out []Finding
	for _, x := range all {
		if !x.Superuser || !x.CanLogin || x.IsBootstrapSuperuser() {
			continue
		}
		out = append(out, Finding{Severity: Info, Object: Object{Kind: KindRole, Name: x.Name}, Evidence: "superuser that can log in",
			Explanation: "No permission check applies to it, and it can run programs on the server's machine. An administrator may need that; " +
				"an application or a monitor does not: pg_monitor, pg_maintain (17) and grants cover most of it."})
	}
	return out, "", nil
}
