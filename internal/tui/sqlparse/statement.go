package sqlparse

// statement.go finds where one statement ends and the next begins with no ';'
// between them. The server reads the two as one and refuses it, so only
// completion looks: a script being written, or run a selection at a time.
// Adapted from gossms's statement.go (DMLStatementStarts, NarrowToDMLStatement).

// DMLStatementStarts is the offsets of the keywords in tokens (from a
// statement's start) that begin another statement at its top level, ascending.
// These continue the one they are in:
//
//   - a SELECT after UNION, EXCEPT or INTERSECT, and the main query of a WITH,
//     an INSERT, or a CREATE ... AS;
//   - FOR UPDATE, ON DELETE, DO UPDATE, DO SELECT, a MERGE's THEN DELETE;
//   - a WITH that binds no name: WITH ORDINALITY, WITH TIES, WITH (...);
//   - a privilege, an event or a name: GRANT SELECT, FOR SELECT, t.update;
//   - an ALTER's own actions: ALTER TABLE t DROP c, ALTER DEFAULT PRIVILEGES GRANT.
func DMLStatementStarts(tokens []Token) []int {
	var starts []int
	depth := 0
	query := false   // in a SELECT, INSERT, UPDATE, DELETE or MERGE, not DDL
	pending := false // a WITH's or INSERT's main query is still to come
	lead := 0        // the index of the statement's first token
	for i, t := range tokens {
		var prev Token
		if i > 0 {
			prev = tokens[i-1]
		}
		switch t.Kind {
		case TokenParenOpen:
			if depth == 0 && pending && i+1 < len(tokens) && tokens[i+1].Kind == TokenKeyword && queryStarters[tokens[i+1].Text] &&
				!(prev.Kind == TokenKeyword && prev.Text == "AS") && !identFold(prev, "materialized") {
				pending = false // INSERT INTO t (SELECT ...)
			}
			depth++
			continue
		case TokenParenClose:
			depth = max(depth-1, 0)
			continue
		}
		if depth > 0 || t.Kind != TokenKeyword {
			continue
		}
		if t.Text == "VALUES" {
			pending = false
			continue
		}
		dml := leadsDML(tokens, i)
		if !dml && !leadsDDL(tokens, i) {
			continue
		}
		if actsInAlter(tokens, lead, i) {
			continue
		}
		starting := i == 0
		switch {
		case starting:
		case prev.Kind == TokenKeyword && prev.Text == "AS":
			if query || !dml {
				continue // a name: "a AS select"
			}
		case pending && dml, t.Text == "SELECT" && continuesChain(tokens, i):
		case query:
			starting = true
		default:
			// After DDL: SELECT may be a privilege or an event there.
			starting = prev.Kind == TokenIdent && !identFold(prev, "revoke") || prev.Kind == TokenParenClose ||
				prev.Kind == TokenLiteral || prev.Kind == TokenStar || leadsSetting(tokens[lead:i])
			if !starting {
				continue
			}
		}
		if starting && i > 0 {
			starts = append(starts, t.Start)
			lead = i
		}
		query = dml
		pending = t.Text == "WITH" || t.Text == "INSERT"
	}
	return starts
}

// leadsDML reports whether the keyword at toks[i] can begin a query or a
// data-modifying statement. SELECT is reserved; the others may name something,
// so what surrounds them has to fit.
func leadsDML(toks []Token, i int) bool {
	if i > 0 && toks[i-1].Kind == TokenDot {
		return false
	}
	next := func(word string) bool {
		return i+1 < len(toks) && toks[i+1].Kind == TokenKeyword && toks[i+1].Text == word
	}
	switch toks[i].Text {
	case "SELECT":
		return !afterDo(toks, i)
	case "WITH":
		return bindsName(toks[i+1:])
	case "INSERT", "MERGE":
		return next("INTO") && !namesColumn(toks, i)
	case "DELETE":
		return next("FROM") && !namesColumn(toks, i)
	case "UPDATE":
		return (next("ONLY") || i+1 < len(toks) && toks[i+1].Kind == TokenIdent && !identFold(toks[i+1], "of")) &&
			!namesColumn(toks, i) && !lockingOrAction(toks, i)
	}
	return false
}

// leadsDDL is leadsDML for the statements that define or grant.
func leadsDDL(toks []Token, i int) bool {
	if i > 0 && toks[i-1].Kind == TokenDot {
		return false
	}
	switch toks[i].Text {
	case "CREATE", "GRANT":
		return true
	case "ALTER", "DROP", "TRUNCATE":
		return i+1 < len(toks) && !namesColumn(toks, i) &&
			(toks[i+1].Kind == TokenIdent || toks[i+1].Kind == TokenKeyword && (toks[i+1].Text == "TABLE" || toks[i+1].Text == "FOREIGN"))
	}
	return false
}

// actsInAlter reports whether the keyword at toks[i] is an action of the ALTER
// at toks[lead] rather than the next statement. "DROP type" may be either: it is
// the statement when a name, or nothing yet, follows the kind of object.
func actsInAlter(toks []Token, lead, i int) bool {
	if i <= lead || toks[lead].Kind != TokenKeyword || toks[lead].Text != "ALTER" {
		return false
	}
	if leadsSetting(toks[lead:]) {
		return false // SET and RESET are all it takes
	}
	switch toks[i].Text {
	case "GRANT":
		return startsWith(toks[lead+1:], "default", "privileges") && topLevel(toks[lead:i], "on") < 0
	case "ALTER", "DROP":
		r := &ddlReader{toks: toks, i: i + 1}
		if _, ok := r.object(); !ok || ddlWord(toks[i+1]) == "constraint" {
			return true
		}
		if r.done() {
			return false
		}
		switch t := toks[r.i]; ddlWord(t) {
		case "type", "cascade", "restrict":
			return true
		case "if", "only":
			return false
		default:
			return t.Kind != TokenIdent
		}
	}
	return false
}

// namesColumn reports whether an expression is expected at toks[i], where an
// unreserved keyword is a column's name: "SELECT delete FROM t".
func namesColumn(toks []Token, i int) bool {
	if i == 0 {
		return false
	}
	switch p := toks[i-1]; p.Kind {
	case TokenComma, TokenOther, TokenCast, TokenArrow:
		return true
	case TokenKeyword:
		return p.Text == "SELECT" || p.Text == "DISTINCT"
	}
	return false
}

// bindsName reports whether toks, past a WITH, start a CTE's binding.
func bindsName(toks []Token) bool {
	if len(toks) > 0 && identFold(toks[0], "recursive") {
		return true
	}
	return len(toks) > 1 && toks[0].Kind == TokenIdent && !identFold(toks[0], "ordinality") &&
		(toks[1].Kind == TokenParenOpen || toks[1].Kind == TokenKeyword && toks[1].Text == "AS")
}

// continuesChain reports whether a set operator, ALL or DISTINCT after it
// included, precedes toks[i].
func continuesChain(toks []Token, i int) bool {
	is := func(i int, words map[string]bool) bool {
		return i >= 0 && toks[i].Kind == TokenKeyword && words[toks[i].Text]
	}
	return is(i-1, setOperators) || is(i-1, map[string]bool{"ALL": true, "DISTINCT": true}) && is(i-2, setOperators)
}

// NarrowToDMLStatement is the part of tokens that is the statement the cursor
// at upTo is in. White space after a statement is still its own.
func NarrowToDMLStatement(tokens []Token, upTo int) []Token {
	lo, hi := 0, len(tokens)
	starts := DMLStatementStarts(tokens)
	for i := range tokens {
		if len(starts) == 0 {
			break
		}
		if tokens[i].Start != starts[0] {
			continue
		}
		if tokens[i].Start >= upTo {
			hi = i
			break
		}
		lo, starts = i, starts[1:]
	}
	return tokens[lo:hi]
}
