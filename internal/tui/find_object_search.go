package tui

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/objsearch"
)

// find_object_search.go is Find Object without its dialog: what is searched,
// through pgmo's Search, SearchColumns and SearchDefinitions (the command
// line's `object search`), and how the hits are ranked, cut and shown.

// findMode is where Find Object looks for the text.
type findMode int

const (
	findNames findMode = iota
	findColumns
	findDefinitions
)

var findModes = []findMode{findNames, findColumns, findDefinitions}

func (m findMode) String() string {
	switch m {
	case findColumns:
		return "Columns"
	case findDefinitions:
		return "Definitions"
	}
	return "Names"
}

// kinds are the object types the mode can find, after NodeServer for all.
func (m findMode) kinds() []NodeType {
	switch m {
	case findColumns:
		return []NodeType{NodeServer, NodeTable, NodeView, NodeMaterializedView, NodeForeignTable}
	case findDefinitions:
		return []NodeType{NodeServer, NodeView, NodeMaterializedView, NodeFunction, NodeProcedure}
	}
	return []NodeType{NodeServer, NodeTable, NodeView, NodeMaterializedView, NodeForeignTable, NodeFunction,
		NodeProcedure, NodeAggregate, NodeSequence, NodeDataType, NodeDomain, NodeTrigger}
}

func findKindLabel(t NodeType) string {
	if t == NodeServer {
		return "All kinds"
	}
	return nodeTypeName(t)
}

// columns are the results grid's headers.
func (m findMode) columns() []string {
	switch m {
	case findColumns:
		return []string{"Type", "Schema", "Name", "Column", "Data Type"}
	case findDefinitions:
		return []string{"Type", "Schema", "Name"}
	}
	return []string{"Type", "Schema", "Name", "Table"}
}

// foundTypes is each pgmo SearchResult.Type as a node type.
var foundTypes = map[string]NodeType{
	"table":             NodeTable,
	"view":              NodeView,
	"materialized view": NodeMaterializedView,
	"foreign table":     NodeForeignTable,
	"sequence":          NodeSequence,
	"function":          NodeFunction,
	"procedure":         NodeProcedure,
	"aggregate":         NodeAggregate,
	"type":              NodeDataType,
	"domain":            NodeDomain,
	"trigger":           NodeTrigger,
}

// foundObject is one hit. A column's is its relation, with column set.
type foundObject struct {
	typ          NodeType
	oid          pgmo.OID
	system       bool
	schema, name string
	args         string // a routine's, "(integer, text)", as its identity has them
	table        string // a trigger's
	column       string
	dataType     string
}

// cells is h's row under m's columns.
func (h foundObject) cells(m findMode) []string {
	row := []string{nodeTypeName(h.typ), h.schema, h.name + h.args}
	switch m {
	case findNames:
		row = append(row, h.table)
	case findColumns:
		row = append(row, h.column, h.dataType)
	}
	return row
}

// findQuery is what one search asks. Comparable: the dialog tells by it
// whether the hits on screen answer the form.
type findQuery struct {
	database string
	mode     findMode
	text     string // as typed
	kind     NodeType
	system   bool
}

// blank reports a text that names nothing to look for. A name of `""` folds
// to nothing, which pgmo would take as no criterion and list everything.
func (q findQuery) blank() bool {
	if q.mode == findDefinitions {
		return strings.TrimSpace(q.text) == ""
	}
	return objsearch.Blank(q.text)
}

// findLimit is how many hits the grid shows.
const findLimit = 1000

// run searches d, and returns the best hits, at most findLimit, and how many
// there were. A name is typed text, folded as an identifier; a definition is
// matched as written (docs/decisions.md § Filters fold typed text).
func (q findQuery) run(ctx context.Context, d *pgmo.Database) ([]foundObject, int, error) {
	var (
		f    pgmo.ObjectFilter
		name string
	)
	if q.mode != findDefinitions {
		var err error
		if name, f, err = objsearch.Parse(q.text, q.mode == findColumns); err != nil {
			return nil, 0, err
		}
	}
	if !q.system {
		f.System = new(false)
	}
	contains := []pgmo.TextCriterion{{Op: pgmo.TextContains, Value: name}}
	var hits []foundObject
	add := func(h foundObject) {
		if q.kind == NodeServer || h.typ == q.kind {
			hits = append(hits, h)
		}
	}
	if q.mode == findColumns {
		found, err := d.SearchColumns(ctx, contains, f)
		if err != nil {
			return nil, 0, err
		}
		for _, c := range found {
			add(foundObject{typ: foundTypes[c.Type], oid: c.OID, system: c.IsSystem, schema: c.Schema, name: c.Name,
				column: c.Column, dataType: c.DataType})
		}
	} else {
		var found []pgmo.SearchResult
		var err error
		if q.mode == findDefinitions {
			found, err = d.SearchDefinitions(ctx, q.text, f)
		} else {
			f.Name = contains
			found, err = d.Search(ctx, f)
		}
		if err != nil {
			return nil, 0, err
		}
		for _, r := range found {
			h := foundObject{typ: foundTypes[r.Type], oid: r.OID, system: r.IsSystem, schema: r.Schema, name: r.Name, table: r.Table}
			switch h.typ {
			case NodeFunction, NodeProcedure, NodeAggregate:
				h.args = identityArgs(r.Identity)
			}
			add(h)
		}
	}
	if q.mode != findDefinitions {
		rankHits(hits, pgsql.FoldIdent(name))
	}
	total := len(hits)
	return slices.Clip(hits[:min(total, findLimit)]), total, nil
}

// rankHits puts exact matches of name first, then those starting with it,
// then the rest; within each the user's objects before the system's, else in
// the server's order.
func rankHits(hits []foundObject, name string) {
	rank := func(h foundObject) int {
		r, s := 4, h.name
		if h.column != "" {
			s = h.column
		}
		switch {
		case s == name:
			r = 0
		case strings.HasPrefix(s, name):
			r = 2
		}
		if h.system {
			r++
		}
		return r
	}
	slices.SortStableFunc(hits, func(a, b foundObject) int { return cmp.Compare(rank(a), rank(b)) })
}

// identityArgs is the argument list of a routine's identity,
// `"My Schema".f(integer, text)`: from the first parenthesis outside a quoted
// name, a built-in type without the pg_catalog the identity gives it.
func identityArgs(identity string) string {
	quoted := false
	for i, c := range identity {
		switch {
		case c == '"':
			quoted = !quoted
		case c == '(' && !quoted:
			args := strings.ReplaceAll(identity[i:], "pg_catalog.", "")
			return strings.ReplaceAll(args, ",", ", ")
		}
	}
	return ""
}
