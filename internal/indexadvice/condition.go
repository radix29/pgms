package indexadvice

import (
	"slices"
	"strings"
	"unicode"

	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/sqltext"
)

// condition.go reads a plan's conditions as EXPLAIN (VERBOSE) deparses them:
// every column qualified by its relation's alias, every AND, OR and operator
// expression in parentheses, keywords in capitals.

// condition is an AND or OR of others (kids), or one comparison. A leaf that
// is no comparison an index could serve has neither.
type condition struct {
	or   bool
	kids []condition
	cmp  *comparison
}

// comparison is left op right; op is =, <, <=, > or >=.
type comparison struct {
	left, right operand
	op          string
	any         bool // = ANY (…): an IN list
}

// operand is one side of a comparison.
type operand struct {
	alias, column string   // set when the side is a column alone, cast or not
	refs          []string // the aliases of every column in it
}

// flipped is c with its sides exchanged.
func (c comparison) flipped() comparison {
	c.left, c.right = c.right, c.left
	if m, ok := map[string]string{"<": ">", "<=": ">=", ">": "<", ">=": "<="}[c.op]; ok {
		c.op = m
	}
	return c
}

type token struct {
	kind       sqltext.Kind
	text       string
	start, end int
}

func tokens(expr string) []token {
	buf := []rune(expr)
	var out []token
	var st sqltext.State
	for i := 0; ; {
		var t sqltext.Token
		t, st = sqltext.Next(buf, i, len(buf), st)
		if t.Kind == sqltext.KindEnd {
			return out
		}
		i = t.End
		if t.Kind != sqltext.KindNewline {
			out = append(out, token{t.Kind, string(buf[t.Start:t.End]), t.Start, t.End})
		}
	}
}

func parseCondition(expr string) condition { return readCondition(tokens(expr)) }

func readCondition(toks []token) condition {
	toks = unwrap(toks)
	for _, word := range []string{"OR", "AND"} {
		parts := splitTop(toks, word)
		if len(parts) < 2 {
			continue
		}
		c := condition{or: word == "OR"}
		for _, part := range parts {
			c.kids = append(c.kids, readCondition(part))
		}
		return c
	}
	return condition{cmp: readComparison(toks)}
}

// unwrap takes off the parentheses around the whole of toks.
func unwrap(toks []token) []token {
	for len(toks) >= 2 && toks[0].text == "(" {
		depth, end := 0, -1
		for i, t := range toks {
			if depth += nesting(t); depth == 0 {
				end = i
				break
			}
		}
		if end != len(toks)-1 {
			break
		}
		toks = toks[1:end]
	}
	return toks
}

func nesting(t token) int {
	if t.kind == sqltext.KindPunct {
		switch t.text {
		case "(", "[":
			return 1
		case ")", "]":
			return -1
		}
	}
	return 0
}

// splitTop parts toks at each word outside parentheses.
func splitTop(toks []token, word string) [][]token {
	var out [][]token
	depth, from := 0, 0
	for i, t := range toks {
		depth += nesting(t)
		if depth == 0 && t.kind == sqltext.KindWord && t.text == word {
			out = append(out, toks[from:i])
			from = i + 1
		}
	}
	return append(out, toks[from:])
}

// readComparison is toks as a comparison, nil when it is anything else: no
// operator or several outside parentheses, or another one (<>, ~~, @>).
func readComparison(toks []token) *comparison {
	op, from, to, depth := "", 0, 0, 0
	for i, t := range toks {
		depth += nesting(t)
		if depth != 0 || t.kind != sqltext.KindPunct || !strings.Contains("<>=!~*@#%^&|?+-/`", t.text) {
			continue
		}
		switch {
		case op == "":
			from = i
		case to != i || toks[i-1].end != t.start:
			return nil
		}
		op += t.text
		to = i + 1
	}
	if !slices.Contains([]string{"=", "<", "<=", ">", ">="}, op) {
		return nil
	}
	c := &comparison{op: op}
	right := toks[to:]
	if len(right) > 0 && right[0].kind == sqltext.KindWord {
		switch right[0].text {
		case "ALL":
			return nil
		case "ANY":
			if op != "=" {
				return nil
			}
			c.any = true
		}
	}
	c.left, c.right = readOperand(toks[:from]), readOperand(right)
	return c
}

func readOperand(toks []token) operand {
	var o operand
	for i := range toks {
		if alias, _, ok := columnAt(toks, i); ok {
			o.refs = append(o.refs, alias)
		}
	}
	for {
		n := len(toks)
		toks = unwrap(toks)
		depth := 0
		for i, t := range toks {
			depth += nesting(t)
			if depth == 0 && t.text == ":" && i+1 < len(toks) && toks[i+1].text == ":" {
				toks = toks[:i]
				break
			}
		}
		if len(toks) == n {
			break
		}
	}
	if len(toks) == 3 {
		if alias, column, ok := columnAt(toks, 0); ok {
			o.alias, o.column = alias, column
		}
	}
	return o
}

// columnAt reads alias.column at i. A schema's function is no column.
func columnAt(toks []token, i int) (alias, column string, ok bool) {
	if i+2 >= len(toks) || !isName(toks[i]) || toks[i+1].text != "." || !isName(toks[i+2]) {
		return "", "", false
	}
	if i > 0 && toks[i-1].text == "." || i+3 < len(toks) && (toks[i+3].text == "(" || toks[i+3].text == ".") {
		return "", "", false
	}
	return pgsql.UnquoteIdent(toks[i].text), pgsql.UnquoteIdent(toks[i+2].text), true
}

// isName tells a name from a keyword: the deparser quotes a name with a
// capital in it.
func isName(t token) bool {
	return t.kind == sqltext.KindQuotedIdent || t.kind == sqltext.KindWord && !strings.ContainsFunc(t.text, unicode.IsUpper)
}

// sortKey is one entry of a Sort's "Sort Key".
type sortKey struct {
	alias, column string
	order         string // "", "DESC", "DESC NULLS LAST", "NULLS FIRST"
}

// parseSortKey reads entry; false for an expression or another collation.
func parseSortKey(entry string) (sortKey, bool) {
	toks := tokens(entry)
	alias, column, ok := columnAt(toks, 0)
	if !ok {
		return sortKey{}, false
	}
	var words []string
	for _, t := range toks[3:] {
		words = append(words, t.text)
	}
	order := strings.Join(words, " ")
	ok = slices.Contains([]string{"", "DESC", "DESC NULLS LAST", "NULLS FIRST"}, order)
	return sortKey{alias, column, order}, ok
}
