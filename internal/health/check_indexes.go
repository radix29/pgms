package health

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

func indexObject(x *pgmo.IndexInfo) Object {
	return Object{Kind: KindIndex, Schema: x.Schema, Name: x.Name, Table: x.Table, OnView: x.TableKind == pgmo.RelationMaterializedView}
}

// dropIndex is the script dropping x: its constraint's, or its own.
func dropIndex(x *pgmo.IndexInfo) string {
	switch {
	case x.Constraint != "":
		return fmt.Sprintf("ALTER TABLE %s DROP CONSTRAINT %s;\n", pgsql.QualifiedName(x.Schema, x.Table), pgsql.QuoteIdent(x.Constraint))
	case x.Partitioned:
		return "-- A partitioned index cannot be dropped CONCURRENTLY: this locks the table and every partition.\n" +
			"DROP INDEX " + pgsql.QualifiedName(x.Schema, x.Name) + ";\n"
	}
	return "DROP INDEX CONCURRENTLY " + pgsql.QualifiedName(x.Schema, x.Name) + ";\n"
}

// invalidIndexes finds the indexes queries cannot use, one being built now
// left out.
func invalidIndexes(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.indexInventory(ctx)
	if err != nil {
		return nil, "", err
	}
	all = slices.DeleteFunc(slices.Clone(all), func(x *pgmo.IndexInfo) bool { return x.Valid })
	if len(all) == 0 {
		return nil, "", nil
	}
	p, err := r.db.Progress(ctx)
	if err != nil {
		return nil, "", err
	}
	building := map[pgmo.OID]bool{}
	hidden := 0
	for _, b := range p.CreateIndex {
		building[b.IndexOID] = true
		if b.DetailsHidden {
			hidden++
		}
	}
	if hidden > 0 {
		return nil, "another role is building an index, and which one needs pg_read_all_stats: an index being built is invalid too", nil
	}
	var out []Finding
	for _, x := range all {
		if building[x.OID] {
			continue
		}
		f := Finding{Severity: Warning, Object: indexObject(x), Evidence: "invalid, " + size(x.Bytes)}
		switch {
		case x.Partitioned:
			f.Evidence = "invalid partitioned index"
			f.Explanation = "Some partition has no matching index attached, so no query on the partitioned table uses this one. " +
				"Create the index on each partition that lacks it and attach it: the last one makes this index valid."
			f.Fix = "-- For each partition without one:\n-- CREATE INDEX CONCURRENTLY <name> ON <partition> (...);\n" +
				"-- ALTER INDEX " + pgsql.CommentSafe(pgsql.QualifiedName(x.Schema, x.Name)) + " ATTACH PARTITION <name>;\n"
		case leftover(x.Name):
			f.Explanation = "A REINDEX CONCURRENTLY that failed left it behind. Writes still maintain it and no query uses it. Drop it; " +
				"the index it was to replace is still there."
			f.Fix = "DROP INDEX CONCURRENTLY " + pgsql.QualifiedName(x.Schema, x.Name) + ";\n"
		default:
			f.Explanation = "A CREATE INDEX CONCURRENTLY that failed left it behind. Writes may still maintain it and no query uses it. " +
				"Rebuild it, or drop it if it is not wanted. A unique index fails again until the duplicate rows are gone."
			f.Fix = "REINDEX INDEX CONCURRENTLY " + pgsql.QualifiedName(x.Schema, x.Name) + ";\n" +
				"-- Or, if it is not wanted:\n-- DROP INDEX CONCURRENTLY " + pgsql.CommentSafe(pgsql.QualifiedName(x.Schema, x.Name)) + ";\n"
		}
		out = append(out, f)
	}
	return out, "", nil
}

// leftover reports a name REINDEX CONCURRENTLY gives the index it builds or
// the one it replaces: a suffix _ccnew or _ccold, numbered where taken.
func leftover(name string) bool {
	name = strings.TrimRight(name, "0123456789")
	return strings.HasSuffix(name, "_ccnew") || strings.HasSuffix(name, "_ccold")
}

// duplicateIndexes finds the indexes another one makes needless: the same
// shape, and nothing enforced that the other does not enforce.
func duplicateIndexes(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.indexInventory(ctx)
	if err != nil {
		return nil, "", err
	}
	groups := map[string][]*pgmo.IndexInfo{}
	var order []string
	for _, x := range all {
		// An index attached to a parent's goes with it, never by itself.
		if !x.Valid || x.Exclusion || x.Root != "" {
			continue
		}
		if groups[x.Shape] == nil {
			order = append(order, x.Shape)
		}
		groups[x.Shape] = append(groups[x.Shape], x)
	}
	var out []Finding
	for _, shape := range order {
		g := groups[shape]
		slices.SortStableFunc(g, func(a, b *pgmo.IndexInfo) int {
			return cmp.Or(-cmp.Compare(keepRank(a), keepRank(b)), cmp.Compare(a.OID, b.OID))
		})
		keep := g[0]
		for _, x := range g[1:] {
			if !covers(keep, x) {
				continue
			}
			f := Finding{Severity: Warning, Object: indexObject(x), Fix: dropIndex(x),
				Evidence: fmt.Sprintf("same as %s, %s", pgsql.QuoteIdent(keep.Name), size(x.Bytes)),
				Explanation: fmt.Sprintf("It has the columns, operator classes, collations, order and predicate of %s, "+
					"so every write maintains both and no query needs the second.", pgsql.QuoteIdent(keep.Name))}
			if x.Constraint != "" {
				f.Explanation += " It enforces the constraint " + pgsql.QuoteIdent(x.Constraint) + ", which the other enforces too; " +
					"a foreign key may refer to it, and the server then refuses the drop."
			}
			out = append(out, f)
		}
	}
	return out, "", nil
}

// keepRank orders the indexes of one shape by which should stay.
func keepRank(x *pgmo.IndexInfo) int {
	rank := 0
	for i, has := range []bool{x.Clustered, x.Unique, x.Unique && x.Immediate, x.Unique && x.NullsNotDistinct,
		x.Constraint != "", x.ReplicaIdentity, x.Primary} {
		if has {
			rank |= 1 << i
		}
	}
	return rank
}

// covers reports that keep enforces and serves all x does.
func covers(keep, x *pgmo.IndexInfo) bool {
	switch {
	case x.Primary || x.ReplicaIdentity:
		return false
	case !x.Unique:
		return true
	}
	return keep.Unique && (keep.Immediate || !x.Immediate) && (keep.NullsNotDistinct || !x.NullsNotDistinct || keep.Primary)
}

// unusedIndexes finds the indexes no scan was started on, those that enforce
// something left out. A partitioned index is unused when every partition's
// is.
func unusedIndexes(ctx context.Context, r *reader) ([]Finding, string, error) {
	if err := r.needCounts(ctx); err != nil {
		return nil, "", err
	}
	all, err := r.indexInventory(ctx)
	if err != nil {
		return nil, "", err
	}
	scans, bytes := map[pgmo.OID]int64{}, map[pgmo.OID]int64{}
	for _, x := range all {
		id := x.OID
		if x.Root != "" {
			id = x.RootOID
		}
		scans[id] += x.Scans
		bytes[id] += x.Bytes
	}
	young := !r.rep.StatsUnknown && !r.rep.StatsReset.IsZero() &&
		time.Since(r.rep.StatsReset) < time.Duration(r.lim.UnusedIndexDays)*24*time.Hour
	var out []Finding
	for _, x := range all {
		if !x.Valid || x.Unique || x.Exclusion || x.ReplicaIdentity || x.Root != "" ||
			scans[x.OID] > 0 || bytes[x.OID] < r.lim.UnusedIndexBytes {
			continue
		}
		f := Finding{Severity: Info, Object: indexObject(x), Counted: true, Fix: dropIndex(x),
			Evidence: "0 scans, " + size(bytes[x.OID]),
			Explanation: "No scan has used it since the statistics were last reset, and every write maintains it. Before dropping it: " +
				"standbys keep their own counts, so look at each one queries run on; and a job that runs once a month or a year " +
				"may need it, as may an index only just created."}
		if bytes[x.OID] >= r.lim.UnusedIndexLarge && !young {
			f.Severity = Warning
		}
		if young {
			f.Explanation = fmt.Sprintf("The statistics have counted for less than %s, too short to judge by. ",
				plural(r.lim.UnusedIndexDays, "day")) + f.Explanation
		}
		out = append(out, f)
	}
	return out, "", nil
}

// unindexedForeignKeys finds the foreign keys the referencing side has no
// index for. A partitioned table's key is served by its own index or by one
// on every partition; the copies the server keeps of a key are its.
func unindexedForeignKeys(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.db.ForeignKeySupport(ctx, userObjects())
	if err != nil {
		return nil, "", err
	}
	byOID := make(map[pgmo.OID]*pgmo.ForeignKeyInfo, len(all))
	for _, k := range all {
		byOID[k.OID] = k
	}
	root := func(k *pgmo.ForeignKeyInfo) *pgmo.ForeignKeyInfo {
		for k.ParentOID != 0 && byOID[k.ParentOID] != nil {
			k = byOID[k.ParentOID]
		}
		return k
	}
	// The tables holding rows under each key, and those of them not served.
	bare, bytes := map[pgmo.OID]map[pgmo.OID]bool{}, map[pgmo.OID]map[pgmo.OID]int64{}
	for _, k := range all {
		if k.Partitioned {
			continue
		}
		top := root(k).OID
		if bytes[top] == nil {
			bare[top], bytes[top] = map[pgmo.OID]bool{}, map[pgmo.OID]int64{}
		}
		bytes[top][k.TableOID] = k.Bytes
		if !k.Indexed {
			bare[top][k.TableOID] = true
		}
	}
	var out []Finding
	for _, k := range all {
		if root(k) != k || k.Indexed || len(bytes[k.OID]) > 0 && len(bare[k.OID]) == 0 {
			continue
		}
		var total int64
		for _, n := range bytes[k.OID] {
			total += n
		}
		cols := make([]string, len(k.Columns))
		for i, c := range k.Columns {
			cols[i] = pgsql.QuoteIdent(c)
		}
		list := strings.Join(cols, ", ")
		f := Finding{Severity: Info, Object: Object{Kind: KindTable, Schema: k.Schema, Name: k.Table},
			Evidence: fmt.Sprintf("%s (%s) references %s, table %s", pgsql.QuoteIdent(k.Name), list,
				pgsql.QualifiedName(k.Referenced.Schema, k.Referenced.Name), size(total)),
			Explanation: fmt.Sprintf("Deleting a row of %s, or changing its key, reads all of this table to look for rows that refer to it, "+
				"holding locks meanwhile. An index on the referencing columns avoids that, and serves joins on them. "+
				"It is not needed where the referenced rows are never deleted.", pgsql.QualifiedName(k.Referenced.Schema, k.Referenced.Name))}
		if total >= r.lim.ForeignKeyBytes {
			f.Severity = Warning
		}
		on := pgsql.QualifiedName(k.Schema, k.Table) + " (" + list + ");\n"
		if k.Partitioned {
			f.Evidence += fmt.Sprintf(" in %s, %d without an index", plural(len(bytes[k.OID]), "partition"), len(bare[k.OID]))
			f.Fix = "-- A partitioned table's index cannot be built CONCURRENTLY: this blocks writes to every partition while it runs.\n" +
				"CREATE INDEX ON " + on
		} else {
			f.Fix = "CREATE INDEX CONCURRENTLY ON " + on
		}
		out = append(out, f)
	}
	return out, "", nil
}
