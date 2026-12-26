// Package objsearch reads the name typed to search a database's objects by,
// shared by Find Object and the command line's `object search`.
package objsearch

import (
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

// Blank reports a name with nothing in it to look for: every part folds to
// nothing, as `""` does, which pgmo would take as no criterion and list
// everything.
func Blank(text string) bool {
	return !slices.ContainsFunc(parts(text), func(p string) bool { return pgsql.FoldIdent(p) != "" })
}

// Parse reads a typed name: the last part is what an object's name, or with
// column a column's, contains; those before it are exact, as SQL qualifies one
// (schema.name; schema.table.column). Every part is left as typed, for pgmo to
// fold.
func Parse(text string, column bool) (contains string, f pgmo.ObjectFilter, err error) {
	all, limit, form := parts(text), 2, "schema.name"
	if column {
		limit, form = 3, "schema.table.column"
	}
	if len(all) > limit {
		return "", f, fmt.Errorf("type %s at most; quote a name with a dot in it", form)
	}
	equals := func(p string) []pgmo.TextCriterion { return []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: p}} }
	last := len(all) - 1
	above := all[:last]
	if column && len(above) > 0 {
		f.Name = equals(above[len(above)-1])
		above = above[:len(above)-1]
	}
	if len(above) > 0 {
		f.Schema = equals(above[0])
	}
	return all[last], f, nil
}

// parts splits a typed name at the dots outside double quotes, a quote not
// closed yet included: Find Object searches while the name is typed.
func parts(text string) []string {
	var out []string
	start, quoted := 0, false
	for i, r := range text {
		switch {
		case r == '"':
			quoted = !quoted
		case r == '.' && !quoted:
			out = append(out, strings.TrimSpace(text[start:i]))
			start = i + 1
		}
	}
	return append(out, strings.TrimSpace(text[start:]))
}
