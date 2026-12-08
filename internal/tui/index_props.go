package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/sqledit"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/theme"
)

// index_props.go is Index Properties (P8.5c), after gossms ffa8e8b6afc7
// (index_props.go): General (what the index is: method, key, uniqueness,
// predicate, its CREATE INDEX), Storage (the tablespace and the storage
// parameters, ALTER INDEX … SET (…)) and Comment. gossms's Options page is
// SQL Server's; PostgreSQL's options are the storage parameters. Its
// Fragmentation page is pgstattuple's, not ported (docs/open-threads.md). An
// index's key cannot be altered: CREATE INDEX a new one (P8.7).

// indexRelation is the relation an index is on: a table's or a materialized
// view's, the two pgmo reads and writes indexes through.
type indexRelation struct {
	sc                  *db.ServerConn
	dbName, schema, rel string
	// matview is a materialized view's index.
	matview bool
}

// noun is the relation's kind as the header names it.
func (r indexRelation) noun() string {
	if r.matview {
		return "Materialized view"
	}
	return "Table"
}

// indexParent is what an index page needs of its relation: whether it is a
// partitioned table, whose indexes hold no data, and its owner, whose
// privileges an index write needs (an index has its table's owner).
type indexParent struct {
	partitioned bool
	owner       string
}

// indexes reads the relation's indexes (both reads need a loaded handle) and
// what the pages need of the relation.
func (r indexRelation) indexes(ctx context.Context) ([]*pgmo.Index, indexParent, error) {
	d := r.sc.Server.DatabaseRef(r.dbName)
	if r.matview {
		m, err := d.MaterializedViewByName(ctx, r.schema, r.rel)
		if err != nil {
			return nil, indexParent{}, err
		}
		idxs, err := m.Indexes(ctx)
		return idxs, indexParent{owner: m.Owner}, err
	}
	t, err := d.TableByName(ctx, r.schema, r.rel)
	if err != nil {
		return nil, indexParent{}, err
	}
	idxs, err := t.Indexes(ctx)
	return idxs, indexParent{partitioned: t.IsPartitioned(), owner: t.Owner}, err
}

// find reads the index name, and what the pages need of its relation.
func (r indexRelation) find(ctx context.Context, name string) (*pgmo.Index, indexParent, error) {
	idxs, parent, err := r.indexes(ctx)
	if err != nil {
		return nil, indexParent{}, err
	}
	for _, i := range idxs {
		if i.Name == name {
			return i, parent, nil
		}
	}
	return nil, indexParent{}, fmt.Errorf("index %s: %w", pgsql.QualifiedName(r.schema, name), pgmo.ErrNotFound)
}

// indexWrites are the index writes of the relation, through a handle.
type indexWrites interface {
	SetIndexOptions(ctx context.Context, name string, options ...pgmo.ParameterSetting) error
	ResetIndexOptions(ctx context.Context, name string, names ...string) error
	SetIndexTablespace(ctx context.Context, name, tablespace string) error
	SetIndexComment(ctx context.Context, name, text string) error
}

func (r indexRelation) writes() indexWrites {
	d := r.sc.Server.DatabaseRef(r.dbName)
	if r.matview {
		return d.MaterializedViewRef(r.schema, r.rel)
	}
	return d.TableRef(r.schema, r.rel)
}

func indexPropPages(r indexRelation, name string) []propPage {
	return []propPage{
		pageIndexGeneral(r, name),
		pageIndexStorage(r, name),
		pageIndexComment(r, name),
	}
}

// indexKeyText is the key columns, then the INCLUDE ones.
func indexKeyText(i *pgmo.Index) string {
	key := strings.Join(i.KeyColumns, ", ")
	if len(i.IncludedColumns) > 0 {
		inc := make([]string, len(i.IncludedColumns))
		for j, c := range i.IncludedColumns {
			inc[j] = pgsql.QuoteIdent(c)
		}
		key += " INCLUDE (" + strings.Join(inc, ", ") + ")"
	}
	return key
}

// definitionEditorHeight is a read-only definition's editor height.
const definitionEditorHeight = 12

// definitionRow is a read-only editor showing a definition (a CREATE INDEX,
// a view's query, a routine's CREATE): copyable, never written back.
func definitionRow(label, text string, height int) *propsheet.EditorRow {
	ed := editor.NewEditor(sqledit.Highlighter(theme.Active()))
	ed.SetGutterVisible(false)
	ed.SetWrapMode(true)
	row := propsheet.NewEditorRow(label, ed, height)
	row.SetValue(text)
	row.SetReadOnly(true)
	return row
}

func pageIndexGeneral(r indexRelation, name string) propPage {
	return propPage{
		title: "General",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			i, _, err := r.find(ctx, name)
			if err != nil {
				return nil, nil, err
			}
			rows := []propsheet.Row{
				propsheet.Section("Index"),
				propsheet.Static("Name", i.Name),
				propsheet.Static(r.noun(), pgsql.QualifiedName(r.schema, r.rel)),
				propsheet.Static("Method", i.Method),
				propsheet.Static("Key", indexKeyText(i)),
				propsheet.Static("Unique", boolStr(i.Unique)),
				propsheet.Static("Nulls not distinct", boolStr(i.NullsNotDistinct)),
				propsheet.Static("Primary key", boolStr(i.Primary)),
				propsheet.Static("Exclusion", boolStr(i.Exclusion)),
				propsheet.Static("Constraint", orDash(i.Constraint)),
				propsheet.Static("Predicate", orDash(i.Predicate)),
				propsheet.Static("Valid", boolStr(i.Valid)),
				propsheet.Static("Clustered", boolStr(i.Clustered)),
			}
			if i.Parent.Name != "" {
				rows = append(rows, propsheet.Static("Partition of", i.Parent.QualifiedName()))
			}
			if !i.Valid {
				rows = append(rows, propsheet.Note("An invalid index is not used by queries: a CREATE INDEX CONCURRENTLY that failed, or a partitioned index not yet on every partition. REINDEX or drop it."))
			}
			rows = append(rows,
				propsheet.Section("Definition"),
				definitionRow("Statement", i.Definition, 6),
				propsheet.Note("An index's key, method and predicate are fixed: create a new index to change them."),
			)
			return propsheet.NewForm(rows...), nil, nil
		},
	}
}

func pageIndexStorage(r indexRelation, name string) propPage {
	return propPage{
		title: "Storage",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			i, parent, err := r.find(ctx, name)
			if err != nil {
				return nil, nil, err
			}
			d, err := r.sc.Server.DatabaseByName(ctx, r.dbName)
			if err != nil {
				return nil, nil, err
			}
			names, err := tablespaceNames(ctx, r.sc)
			if err != nil {
				return nil, nil, err
			}
			w := r.writes()
			f, apply := storageForm(storageSpec{
				what:          "index",
				tablespace:    i.Tablespace,
				dbTablespace:  d.Tablespace,
				tablespaces:   names,
				partitioned:   parent.partitioned,
				options:       i.Options,
				setTablespace: func(ctx context.Context, ts string) error { return w.SetIndexTablespace(ctx, name, ts) },
				setOption: func(ctx context.Context, n, v string) error {
					return w.SetIndexOptions(ctx, name, pgmo.ParameterSetting{Name: n, Value: v})
				},
				resetOption: func(ctx context.Context, n string) error { return w.ResetIndexOptions(ctx, name, n) },
				note: "ALTER INDEX … SET (…): fillfactor, deduplicate_items (btree), fastupdate (gin), pages_per_range (brin)… " +
					"as the method takes them. A new fillfactor applies to pages written from now on; REINDEX rewrites the rest.",
			})
			return ownerGated(r.sc, f, apply, parent.owner)
		},
	}
}

func pageIndexComment(r indexRelation, name string) propPage {
	return propPage{
		title: "Comment",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			i, parent, err := r.find(ctx, name)
			if err != nil {
				return nil, nil, err
			}
			w := r.writes()
			f, apply := commentForm(i.Comment, func(ctx context.Context, text string) error {
				return w.SetIndexComment(ctx, name, text)
			})
			return ownerGated(r.sc, f, apply, parent.owner)
		},
	}
}

// showIndexPropertiesFor opens Index Properties for the index name on r.
func (a *App) showIndexPropertiesFor(r indexRelation, name string) {
	a.propDialog().show(r.sc, r.dbName, "Index Properties", "Index: "+pgsql.QualifiedName(r.schema, name),
		r.noun()+": "+pgsql.QualifiedName(r.schema, r.rel),
		func() []propPage { return indexPropPages(r, name) })
}
