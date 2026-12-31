package tui

import (
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/tui/sqlparse"
)

// completion_operands.go is the words after an operand that is whole, where a
// column would be a syntax error: a select item, a condition, a GROUP BY's item,
// an assignment; a window's definition and frame; a MERGE's WHEN clauses. Each
// list was run on pg15 to pg19 (TestLiveCompletionExpressions).

var (
	conditionKeywords = []string{"AND", "OR"}
	joinKeywords      = []string{"JOIN", "INNER JOIN", "LEFT JOIN", "RIGHT JOIN", "FULL JOIN", "CROSS JOIN", "NATURAL JOIN"}
	setKeywords       = []string{"UNION", "UNION ALL", "EXCEPT", "INTERSECT"}
	// queryTailKeywords are a query's clauses past its WHERE, in their order.
	queryTailKeywords = slices.Concat([]string{"GROUP BY", "HAVING", "WINDOW"}, setKeywords, []string{"ORDER BY", "LIMIT", "OFFSET", "FETCH FIRST", "FOR UPDATE"})
	// operandTailKeywords are what else may continue an operand, once typed.
	operandTailKeywords = append(slices.Clone(operatorKeywords), "AT TIME ZONE", "COLLATE")
)

// clauseRank orders the clause words: none goes ahead of one that already
// follows the cursor.
var clauseRank = map[string]int{"INTO": 1, "FROM": 2, "WHERE": 4, "GROUP": 5, "HAVING": 6, "WINDOW": 7,
	"UNION": 8, "EXCEPT": 8, "INTERSECT": 8, "ORDER": 9, "LIMIT": 10, "OFFSET": 10, "FETCH": 10, "FOR": 11, "RETURNING": 12,
	"JOIN": 3, "INNER": 3, "LEFT": 3, "RIGHT": 3, "FULL": 3, "CROSS": 3, "NATURAL": 3}

// openClause is the clause a query's tokens end in.
type openClause struct {
	word     string // SELECT, WHERE, GROUP, ON ...; "" for one not read here
	verb     string // the statement's: SELECT, INSERT, UPDATE, DELETE, MERGE
	source   bool   // the SELECT is an INSERT's rows
	conflict bool   // in an ON CONFLICT, ahead of its DO
	item     int    // where the clause's last item starts
	bracket  bool   // in an array's or subscript's brackets
}

// openClauseAt reads frame, a query's own tokens or those of a group in one.
func openClauseAt(frame []sqlparse.Token) openClause {
	var c openClause
	depth, brackets, cases := 0, 0, 0
	for i, t := range frame {
		switch t.Kind {
		case sqlparse.TokenParenOpen:
			depth++
		case sqlparse.TokenParenClose:
			depth--
		case sqlparse.TokenOther:
			switch t.Text {
			case "[":
				brackets++
			case "]":
				brackets--
			}
		case sqlparse.TokenComma:
			if depth > 0 || brackets > 0 {
				continue
			}
			c.item = i + 1
			if c.word == "ON" || c.word == "USING" {
				c.word = "" // the next FROM item
			}
		case sqlparse.TokenKeyword:
			if depth > 0 || i > 0 && (frame[i-1].Kind == sqlparse.TokenDot || wordIs(frame[i-1], "as")) {
				continue
			}
			prev := func(words ...string) bool {
				return i > 0 && slices.ContainsFunc(words, func(w string) bool { return wordIs(frame[i-1], w) })
			}
			start := func(word string) { c.word, c.item, brackets = word, i+1, 0 }
			switch t.Text {
			case "CASE":
				cases++
			case "END":
				cases = max(cases-1, 0)
			case "WHEN":
				if cases == 0 {
					start("")
				}
			case "SELECT", "INSERT", "UPDATE", "DELETE", "MERGE":
				if prev("for", "on", "do", "then", "key") {
					start("")
					continue
				}
				c.source = t.Text == "SELECT" && (c.verb == "INSERT" || c.source)
				c.verb = t.Text
				start("")
				if t.Text == "SELECT" {
					start("SELECT")
				}
			case "WHERE", "HAVING", "SET", "RETURNING", "USING":
				start(t.Text)
			case "ON":
				switch {
				case prev("distinct"):
				case i+1 < len(frame) && wordIs(frame[i+1], "conflict"):
					start("CONFLICT")
					c.item, c.conflict, c.verb = i+2, true, "INSERT"
				default:
					start("ON")
				}
			case "BY":
				switch {
				case prev("group"):
					start("GROUP")
				default:
					start("")
				}
			case "FROM":
				if !sqlparse.IsDistinctFrom(frame, i) {
					start("")
				}
			case "UNION", "EXCEPT", "INTERSECT":
				start("")
			case "DO":
				c.conflict = false
				start("")
			case "JOIN", "VALUES", "LIMIT", "OFFSET", "FETCH", "FOR", "WINDOW", "INTO", "TABLE":
				start("")
			}
		}
	}
	c.bracket = brackets > 0
	return c
}

// operandChoices is what may follow the whole operand that ends the tokens
// ahead of the cursor.
func operandChoices(pos *completionPosition) (choices []string, ok bool) {
	open, frame := innermostGroup(pos.before)
	if len(frame) == 0 || pos.scope.Clause != sqlparse.ClauseColumn || namesTimeZone(pos.before) {
		return nil, false
	}
	if pos.scope.TargetColumns || pos.scope.Using != nil {
		return nil, endsOperand(frame) // '=' or a comma, which are no words
	}
	c := openClauseAt(frame)
	item := frame[min(c.item, len(frame)):]
	if c.word == "SELECT" {
		item = pastSelectModifiers(item)
	}
	n := len(item)
	if n == 0 {
		return nil, false
	}
	prefix := pos.cur.Prefix
	// An alias ends its item, whatever word it is.
	list := c.word == "SELECT" || c.word == "RETURNING"
	aliased := n > 1 && (list || c.word == "USING") && !c.bracket && (wordIs(item[n-2], "as") ||
		item[n-1].Kind == sqlparse.TokenIdent && item[n-2].Kind != sqlparse.TokenOther && endsOperand(item[:n-1]))
	if awaitsGroup(item) {
		return nil, true
	}
	if !aliased {
		between, ends := operandEnds(item)
		if n > 1 && !ends && item[n-1].Kind == sqlparse.TokenIdent {
			ends = endsOperand(item[:n-1]) // "ts AT TIME ZONE z", "a ISNULL"
		}
		ends = ends || c.word == "SET" && wordIs(item[n-1], "default")
		switch {
		case !ends:
			return nil, false
		case between:
			return []string{"AND"}, true
		}
	}
	if pos.pl != nil && pos.pl.Expression && open < 0 {
		if prefix != "" {
			return nil, false // THEN and LOOP are among the usual words
		}
		return conditionKeywords, true
	}

	condition, grouped := false, false
	switch {
	case c.bracket:
	case c.word == "" && open >= 0 && c.verb == "" && !hasClause(frame):
		grouped = true // what follows the cursor may be the query's around it
		choices, condition = groupedChoices(pos.before, open, prefix)
	case c.word == "":
		return nil, false
	default:
		choices, condition = c.next(open < 0, aliased, pos.pl != nil)
	}
	if condition && bareOperand(item) {
		choices = slices.Concat(operatorKeywords[2:], choices) // AND and OR are there
	}
	if !grouped {
		choices = aheadOf(choices, pos.after)
	}
	if prefix != "" {
		if !aliased {
			choices = append(slices.Clone(choices), operandTailKeywords...)
			if item[n-1].Kind == sqlparse.TokenParenClose {
				choices = append(choices, "OVER", "FILTER", "WITHIN GROUP")
			}
		}
		if open < 0 && pos.pl == nil && slices.Contains(pos.buf[pos.before[len(pos.before)-1].End:pos.cur.ReplaceFrom], '\n') {
			choices = append(slices.Clone(choices), statementKeywords...) // the next one, no ';' typed yet
		}
	}
	return choices, true
}

// next is the words after a whole item of c. top is a query in no parentheses.
// condition reports one that a comparison may still make.
func (c openClause) next(top, aliased, plpgsql bool) (choices []string, condition bool) {
	tail := queryTailKeywords
	switch {
	case c.verb == "INSERT" || c.verb == "UPDATE" || c.verb == "DELETE":
		tail = []string{"RETURNING"}
	case c.verb != "SELECT":
		tail = nil
	case c.source:
		tail = append(slices.Clone(tail), "ON CONFLICT", "RETURNING")
	}
	from := func(word string) []string {
		return tail[max(slices.Index(tail, word), 0):]
	}
	switch c.word {
	case "SELECT":
		if !aliased {
			choices = []string{"AS"}
		}
		if top && !c.source {
			choices = append(choices, "INTO")
		}
		return slices.Concat(choices, []string{"FROM", "WHERE"}, from("UNION")), false
	case "RETURNING":
		if !aliased {
			choices = []string{"AS"}
		}
		if plpgsql {
			choices = append(choices, "INTO")
		}
		return choices, false
	case "WHERE":
		if c.conflict {
			tail = []string{"DO NOTHING", "DO UPDATE SET"}
		}
		return slices.Concat(conditionKeywords, tail), true
	case "HAVING":
		return withoutLock(slices.Concat(conditionKeywords, from("WINDOW"))), true
	case "GROUP":
		return withoutLock(from("HAVING")), false
	case "CONFLICT":
		return []string{"DO NOTHING", "DO UPDATE SET", "WHERE"}, false
	case "ON":
		if c.verb == "MERGE" {
			return slices.Concat(conditionKeywords, mergeWhenKeywords), true
		}
		return slices.Concat(conditionKeywords, joinKeywords, []string{"WHERE"}, tail), true
	case "USING":
		if !aliased {
			choices = []string{"AS"}
		}
		return slices.Concat(choices, joinKeywords, []string{"WHERE"}, tail), false
	case "SET":
		choices = []string{"WHERE", "RETURNING"}
		if c.verb == "UPDATE" {
			choices = append([]string{"FROM"}, choices...)
		}
	}
	return choices, false
}

// withoutLock is choices less FOR UPDATE, refused in a query that groups.
func withoutLock(choices []string) []string {
	return slices.DeleteFunc(slices.Clone(choices), func(w string) bool { return w == "FOR UPDATE" })
}

// groupedChoices is next in the '(' at tokens[open] that opens no query.
func groupedChoices(tokens []sqlparse.Token, open int, prefix string) (choices []string, condition bool) {
	at := open
	for at > 0 && tokens[at-1].Kind == sqlparse.TokenParenOpen {
		at--
	}
	if at == 0 {
		return nil, false
	}
	before := tokens[at-1]
	for _, w := range []string{"where", "and", "or", "not", "on", "having", "when"} {
		if wordIs(before, w) {
			return conditionKeywords, true
		}
	}
	if at < open {
		return nil, false
	}
	switch {
	case wordIs(before, "cast"):
		return []string{"AS"}, false
	case wordIs(before, "extract"), wordIs(before, "trim"):
		return []string{"FROM"}, false
	case wordIs(before, "substring"):
		return []string{"FROM", "FOR"}, false
	case wordIs(before, "overlay"):
		return []string{"PLACING"}, false
	case prefix != "" && before.Kind == sqlparse.TokenIdent:
		return []string{"ORDER BY"}, false // an aggregate's
	}
	return nil, false
}

// hasClause reports whether frame has a clause word of a query's own.
func hasClause(frame []sqlparse.Token) bool {
	depth := 0
	for i, t := range frame {
		switch t.Kind {
		case sqlparse.TokenParenOpen:
			depth++
		case sqlparse.TokenParenClose:
			depth--
		case sqlparse.TokenKeyword:
			if depth == 0 && (clauseRank[t.Text] > 0 || t.Text == "BY" || t.Text == "VALUES") && !sqlparse.IsDistinctFrom(frame, i) {
				return true
			}
		}
	}
	return false
}

// aheadOf is choices without the clauses that cannot go ahead of after, what
// follows the cursor.
func aheadOf(choices []string, after []sqlparse.Token) []string {
	if len(after) == 0 {
		return choices
	}
	limit := 100
	switch t := after[0]; {
	case t.Kind == sqlparse.TokenComma, wordIs(t, "and"), wordIs(t, "or"):
		limit = 1
	case wordIs(t, "as"):
		return nil
	case t.Kind == sqlparse.TokenKeyword && clauseRank[t.Text] > 0:
		limit = clauseRank[t.Text]
		if limit == clauseRank["JOIN"] {
			limit++ // one join may go ahead of another
		}
	}
	return slices.DeleteFunc(slices.Clone(choices), func(w string) bool {
		first, _, _ := strings.Cut(w, " ")
		return clauseRank[first] >= limit
	})
}

// pastSelectModifiers is item, a select list's first, past ALL, DISTINCT and
// DISTINCT ON (...).
func pastSelectModifiers(item []sqlparse.Token) []sqlparse.Token {
	if len(item) == 0 || !wordIs(item[0], "all") && !wordIs(item[0], "distinct") {
		return item
	}
	item = item[1:]
	if len(item) < 2 || !wordIs(item[0], "on") || item[1].Kind != sqlparse.TokenParenOpen {
		return item
	}
	depth := 0
	for i, t := range item {
		switch t.Kind {
		case sqlparse.TokenParenOpen:
			depth++
		case sqlparse.TokenParenClose:
			if depth--; depth == 0 {
				return item[i+1:]
			}
		}
	}
	return nil
}

// awaitsGroup reports whether item ends in a call's OVER, FILTER or WITHIN
// GROUP, which a '(' or a window's name follows.
func awaitsGroup(item []sqlparse.Token) bool {
	n := len(item)
	return n > 1 && item[n-2].Kind == sqlparse.TokenParenClose &&
		(wordIs(item[n-1], "over") || wordIs(item[n-1], "filter")) ||
		n > 2 && wordIs(item[n-1], "group") && wordIs(item[n-2], "within")
}

// bareOperand reports whether the condition's last term is a name alone, which
// a comparison would make a condition of.
func bareOperand(item []sqlparse.Token) bool {
	for _, t := range slices.Backward(item) {
		switch {
		case wordIs(t, "and"), wordIs(t, "or"), wordIs(t, "not"):
			return true
		case t.Kind != sqlparse.TokenIdent && t.Kind != sqlparse.TokenDot:
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Windows
// ---------------------------------------------------------------------------

var (
	frameKeywords     = []string{"ROWS", "RANGE", "GROUPS"}
	frameExclusions   = []string{"CURRENT ROW", "GROUP", "TIES", "NO OTHERS"}
	frameStartingWith = []string{"UNBOUNDED PRECEDING", "CURRENT ROW"}
)

// windowChoices is what comes next in a window's definition: OVER (...), or
// WINDOW w AS (...). GROUPS is refused without an ORDER BY.
func windowChoices(tokens []sqlparse.Token, prefix string) (choices []string, ok bool) {
	open, frame := innermostGroup(tokens)
	if open < 1 || !wordIs(tokens[open-1], "over") && !(wordIs(tokens[open-1], "as") && inWindowClause(tokens[:open])) {
		return nil, false
	}
	n := len(frame)
	if n == 0 {
		return append([]string{"PARTITION BY", "ORDER BY"}, frameKeywords[:2]...), true
	}
	if i := frameUnit(frame); i >= 0 {
		return frameChoices(frame[i+1:])
	}
	if n == 1 {
		switch {
		case wordIs(frame[0], "partition"), wordIs(frame[0], "order"):
			return []string{"BY"}, true
		case frame[0].Kind == sqlparse.TokenIdent: // another window's name
			return append([]string{"ORDER BY"}, frameKeywords[:2]...), true
		}
	}
	if item, _ := sortItemAt(frame); item != nil {
		choices, ok = sortFollowChoices(tokens, prefix)
		if ok && !wordIs(frame[n-1], "nulls") {
			choices = append(slices.Clone(choices), frameKeywords...)
		}
		return choices, ok
	}
	c := 0
	depth := 0
	for i, t := range frame {
		switch {
		case t.Kind == sqlparse.TokenParenOpen:
			depth++
		case t.Kind == sqlparse.TokenParenClose:
			depth--
		case depth == 0 && (t.Kind == sqlparse.TokenComma || wordIs(t, "by")):
			c = i + 1
		}
	}
	if c == 0 || !endsExpression(frame[c:]) {
		return nil, false
	}
	choices = append([]string{"ORDER BY"}, frameKeywords[:2]...)
	if prefix != "" {
		choices = append(choices, operandTailKeywords...)
	}
	return choices, true
}

// inWindowClause reports whether tokens end in a query's WINDOW clause.
func inWindowClause(tokens []sqlparse.Token) bool {
	_, frame := innermostGroup(tokens)
	in, depth := false, 0
	for _, t := range frame {
		switch {
		case t.Kind == sqlparse.TokenParenOpen:
			depth++
		case t.Kind == sqlparse.TokenParenClose:
			depth--
		case depth > 0:
		case wordIs(t, "window"):
			in = true
		case t.Kind == sqlparse.TokenKeyword && t.Text != "AS":
			in = false
		}
	}
	return in
}

// frameUnit is the index of a window's ROWS, RANGE or GROUPS, or -1: past a
// whole item, where it is no column's name.
func frameUnit(frame []sqlparse.Token) int {
	depth := 0
	for i, t := range frame {
		switch t.Kind {
		case sqlparse.TokenParenOpen:
			depth++
		case sqlparse.TokenParenClose:
			depth--
		case sqlparse.TokenIdent:
			if depth > 0 || !wordIs(t, "rows") && !wordIs(t, "range") && !wordIs(t, "groups") {
				continue
			}
			if i == 0 || endsOperand(frame[:i]) || wordIs(frame[i-1], "asc") || wordIs(frame[i-1], "desc") {
				return i
			}
		}
	}
	return -1
}

// frameChoices is what comes next in a frame, past its unit.
func frameChoices(frame []sqlparse.Token) (choices []string, ok bool) {
	if len(frame) == 0 {
		return append([]string{"BETWEEN"}, frameStartingWith...), true
	}
	for i, t := range frame {
		if !wordIs(t, "exclude") {
			continue
		}
		switch rest := frame[i+1:]; {
		case len(rest) == 0:
			return frameExclusions, true
		case len(rest) == 1 && wordIs(rest[0], "current"):
			return []string{"ROW"}, true
		case len(rest) == 1 && wordIs(rest[0], "no"):
			return []string{"OTHERS"}, true
		}
		return nil, true
	}
	between := wordIs(frame[0], "between")
	bound := frame
	var start string // how the first of two bounds ends
	past := false
	if between {
		bound = frame[1:]
		if i := slices.IndexFunc(frame, func(t sqlparse.Token) bool { return wordIs(t, "and") }); i > 1 {
			start, past, bound = frame[i-1].Text, true, frame[i+1:]
		}
	}
	if len(bound) == 0 {
		switch {
		case !past:
			return frameStartingWith, true
		case start == "following":
			return []string{"UNBOUNDED FOLLOWING"}, true
		}
		return []string{"CURRENT ROW", "UNBOUNDED FOLLOWING"}, true
	}
	last := bound[len(bound)-1]
	switch {
	case wordIs(last, "unbounded") && past:
		return []string{"FOLLOWING"}, true
	case wordIs(last, "unbounded"):
		return []string{"PRECEDING"}, true
	case wordIs(last, "current"):
		return []string{"ROW"}, true
	case wordIs(last, "preceding"), wordIs(last, "following"), wordIs(last, "row"):
		if between && !past {
			return []string{"AND"}, true
		}
		return []string{"EXCLUDE"}, true
	case !endsExpression(bound):
		return nil, false
	case !between:
		return []string{"PRECEDING"}, true
	case past && start != "preceding":
		return []string{"FOLLOWING"}, true
	}
	return []string{"PRECEDING", "FOLLOWING"}, true
}

// ---------------------------------------------------------------------------
// MERGE
// ---------------------------------------------------------------------------

var mergeWhenKeywords = []string{"WHEN MATCHED", "WHEN NOT MATCHED"}

// mergeChoices is what comes next in a WHEN clause of a MERGE. BY SOURCE, BY
// TARGET and RETURNING are PostgreSQL 17's.
func mergeChoices(tokens []sqlparse.Token, prefix string, inv *completionInventory) (choices []string, ok bool) {
	_, frame := innermostGroup(tokens)
	when, then, merge, depth, cases := -1, -1, false, 0, 0
	var taken []string // the WHENs that had no condition: another is unreachable
	for i, t := range frame {
		switch t.Kind {
		case sqlparse.TokenParenOpen:
			depth++
		case sqlparse.TokenParenClose:
			depth--
		case sqlparse.TokenKeyword:
			switch {
			case depth > 0:
			case t.Text == "MERGE":
				merge = true
			case t.Text == "CASE":
				cases++
			case t.Text == "END":
				cases--
			case cases > 0:
			case t.Text == "WHEN":
				when, then = i, -1
			case t.Text == "THEN" && when >= 0:
				then = i
				if match := mergeMatch(frame[when+1 : i]); match != "" {
					taken = append(taken, match)
				}
			case t.Text == "RETURNING":
				return nil, false
			}
		}
	}
	if !merge || when < 0 || cases > 0 {
		return nil, false
	}
	since17 := !inv.lacks(pgmo.PostgreSQL17)
	if then >= 0 {
		return mergeActionChoices(frame[when+1:then], frame[then+1:], mergeNext(taken, since17))
	}
	rest := frame[when+1:]
	not := len(rest) > 0 && wordIs(rest[0], "not")
	if not {
		rest = rest[1:]
	}
	switch {
	case len(rest) == 0 && not:
		return []string{"MATCHED"}, true
	case len(rest) == 0:
		return []string{"MATCHED", "NOT MATCHED"}, true
	case !wordIs(rest[0], "matched"):
		return nil, false
	}
	rest = rest[1:]
	by := not && len(rest) > 0 && wordIs(rest[0], "by")
	if by {
		if len(rest) == 1 {
			return []string{"SOURCE", "TARGET"}, true
		}
		rest = rest[2:]
	}
	if len(rest) == 0 {
		choices = []string{"THEN", "AND"}
		if not && !by && since17 {
			choices = append(choices, "BY SOURCE", "BY TARGET")
		}
		return choices, true
	}
	condition := rest[1:]
	if len(condition) == 0 {
		return nil, false
	}
	switch between, ends := operandEnds(condition); {
	case !ends:
		return nil, false
	case between:
		return []string{"AND"}, true
	}
	choices = append([]string{"THEN"}, conditionKeywords...)
	if bareOperand(condition) {
		choices = append(slices.Clone(operatorKeywords[2:]), choices...)
	}
	if prefix != "" {
		choices = append(choices, operandTailKeywords...)
	}
	return choices, true
}

// mergeMatch is the WHEN clause whose tokens up to its THEN are match, "" for
// one with a condition.
func mergeMatch(match []sqlparse.Token) string {
	words := "WHEN"
	for _, t := range match {
		if wordIs(t, "and") {
			return ""
		}
		words += " " + strings.ToUpper(t.Text)
	}
	return strings.TrimSuffix(words, " BY TARGET")
}

// mergeNext is what follows a whole WHEN clause.
func mergeNext(taken []string, since17 bool) []string {
	next := slices.Clone(mergeWhenKeywords)
	if since17 {
		if slices.Contains(taken, "WHEN NOT MATCHED") {
			next = append(next, "WHEN NOT MATCHED BY SOURCE") // else a word away
		}
		next = append(next, "RETURNING")
	}
	return slices.DeleteFunc(next, func(w string) bool { return slices.Contains(taken, w) })
}

// mergeActionChoices is what comes next in action, the tokens past a WHEN
// clause's THEN; match is those ahead of it, next what follows a whole action.
func mergeActionChoices(match, action []sqlparse.Token, next []string) (choices []string, ok bool) {
	if len(match) == 0 {
		return nil, false
	}
	n := len(action)
	if n == 0 {
		if wordIs(match[0], "not") && !(len(match) > 3 && wordIs(match[2], "by") && wordIs(match[3], "source")) {
			return []string{"INSERT", "DO NOTHING"}, true
		}
		return []string{"UPDATE SET", "DELETE", "DO NOTHING"}, true
	}
	last := action[n-1]
	overriding := []string{"VALUES", "OVERRIDING SYSTEM VALUE", "OVERRIDING USER VALUE"}
	switch {
	case wordIs(action[0], "delete"):
		return next, true
	case wordIs(action[0], "do"):
		if n == 1 {
			return []string{"NOTHING"}, true
		}
		return next, true
	case wordIs(action[0], "update"):
		if n == 1 {
			return []string{"SET"}, true
		}
		c := openClauseAt(action)
		if c.bracket || c.item >= n || !wordIs(last, "default") && !endsExpression(action[c.item:]) {
			return nil, false
		}
		return next, true
	case !wordIs(action[0], "insert"):
		return nil, false
	case n == 1:
		return append(slices.Clone(overriding), "DEFAULT VALUES"), true
	case n == 2 && wordIs(last, "default"):
		return []string{"VALUES"}, true
	case n == 3 && wordIs(action[1], "default"):
		return next, true
	case wordIs(last, "value"):
		return overriding[:1], true
	case last.Kind != sqlparse.TokenParenClose:
		return nil, wordIs(last, "values")
	}
	open, _ := innermostGroup(action[:n-1])
	if open < 1 {
		return nil, false
	}
	if wordIs(action[open-1], "values") {
		return next, true
	}
	return overriding, true
}
