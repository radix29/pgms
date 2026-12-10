package scripting

import (
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
)

// ObjectGroup is one kind of object Generate Scripts can be limited to, in
// Object Explorer's words, and the pgmo kinds it scripts. A group naming
// several kinds is one choice to the reader: a base type and its shell, a
// table and a default detached from it, the text search objects.
type ObjectGroup struct {
	Label string
	Kinds []pgmo.ScriptedKind
}

// ObjectGroups is every group, in pgmo's creation order. Every
// pgmo.ScriptedKind is in exactly one group but the two that join others
// (partOfTwo) and the database-wide default privileges, which follow the
// Include privileges choice instead.
var ObjectGroups = []ObjectGroup{
	{"Schemas", []pgmo.ScriptedKind{pgmo.ScriptedSchema}},
	{"Extensions", []pgmo.ScriptedKind{pgmo.ScriptedExtension}},
	{"Languages", []pgmo.ScriptedKind{pgmo.ScriptedLanguage}},
	{"Collations", []pgmo.ScriptedKind{pgmo.ScriptedCollation}},
	{"Types", []pgmo.ScriptedKind{pgmo.ScriptedShellType, pgmo.ScriptedType}},
	{"Domains", []pgmo.ScriptedKind{pgmo.ScriptedDomain}},
	{"Functions", []pgmo.ScriptedKind{pgmo.ScriptedFunction}},
	{"Procedures", []pgmo.ScriptedKind{pgmo.ScriptedProcedure}},
	{"Aggregates", []pgmo.ScriptedKind{pgmo.ScriptedAggregate}},
	{"Operators", []pgmo.ScriptedKind{pgmo.ScriptedOperator}},
	{"Casts", []pgmo.ScriptedKind{pgmo.ScriptedCast}},
	{"Text Search", []pgmo.ScriptedKind{pgmo.ScriptedTextSearchParser, pgmo.ScriptedTextSearchTemplate,
		pgmo.ScriptedTextSearchDictionary, pgmo.ScriptedTextSearchConfiguration}},
	{"Foreign Data Wrappers", []pgmo.ScriptedKind{pgmo.ScriptedForeignDataWrapper}},
	{"Foreign Servers", []pgmo.ScriptedKind{pgmo.ScriptedForeignServer}},
	{"User Mappings", []pgmo.ScriptedKind{pgmo.ScriptedUserMapping}},
	{"Sequences", []pgmo.ScriptedKind{pgmo.ScriptedSequence}},
	{"Tables", []pgmo.ScriptedKind{pgmo.ScriptedTable, pgmo.ScriptedDefault}},
	{"Foreign Tables", []pgmo.ScriptedKind{pgmo.ScriptedForeignTable}},
	{"Views", []pgmo.ScriptedKind{pgmo.ScriptedView}},
	{"Materialized Views", []pgmo.ScriptedKind{pgmo.ScriptedMaterializedView}},
	{"Constraints", []pgmo.ScriptedKind{pgmo.ScriptedConstraint}},
	{"Indexes", []pgmo.ScriptedKind{pgmo.ScriptedIndex}},
	{"Statistics", []pgmo.ScriptedKind{pgmo.ScriptedStatisticsObject}},
	{"Rules", []pgmo.ScriptedKind{pgmo.ScriptedRule}},
	{"Triggers", []pgmo.ScriptedKind{pgmo.ScriptedTrigger}},
	{"Foreign Keys", []pgmo.ScriptedKind{pgmo.ScriptedForeignKey}},
	{"Policies", []pgmo.ScriptedKind{pgmo.ScriptedPolicy}},
	{"Event Triggers", []pgmo.ScriptedKind{pgmo.ScriptedEventTrigger}},
}

// partOfTwo are the kinds that restate a link between two groups' objects:
// a sequence's OWNED BY names its table, so it is scripted only when both
// Sequences and Tables are.
var partOfTwo = map[pgmo.ScriptedKind][2]string{
	pgmo.ScriptedSequenceOwnedBy: {"Sequences", "Tables"},
}

// groupKinds is the pgmo kinds the groups named script, nil for every
// group (nil Kinds: pgmo's every kind). An unknown label is an error.
func groupKinds(groups []string) ([]pgmo.ScriptedKind, error) {
	if groups == nil {
		return nil, nil
	}
	kinds := []pgmo.ScriptedKind{pgmo.ScriptedDefaultPrivileges}
	for _, g := range groups {
		i := slices.IndexFunc(ObjectGroups, func(o ObjectGroup) bool { return o.Label == g })
		if i < 0 {
			return nil, fmt.Errorf("no object group %q", g)
		}
		kinds = append(kinds, ObjectGroups[i].Kinds...)
	}
	for k, both := range partOfTwo {
		if slices.Contains(groups, both[0]) && slices.Contains(groups, both[1]) {
			kinds = append(kinds, k)
		}
	}
	return kinds, nil
}

// subsetHeader is the header line naming the groups a subset script holds,
// "" when it holds every group.
func subsetHeader(groups []string) string {
	if groups == nil || len(groups) == len(ObjectGroups) {
		return ""
	}
	// In ObjectGroups' order, whatever order the caller named them in.
	var names []string
	for _, o := range ObjectGroups {
		if slices.Contains(groups, o.Label) {
			names = append(names, o.Label)
		}
	}
	return "-- Only " + strings.Join(names, ", ") + ": run it where what they\n" +
		"-- name of the other kinds already exists.\n"
}
