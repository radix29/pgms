package tui

import (
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/controls/editor"
)

// completion_expressions.go is the fixed words around an operand: where only a
// query fits in parentheses and what follows it there, an INSERT's rows, a
// CASE's next word, what follows a select list's star, AT TIME ZONE and its
// zones. Modelled on gossms's completion_expressions.go and completion_follow.go
// (fb556612, e0e31210, 8ff9808c, 6bf0fd03), over tokens that keep the operators
// and literals its scan re-reads. Each list was run on pg15, pg18 and pg19.

var (
	// afterOperandKeywords follow a parenthesised query that is an operand. FOR
	// UPDATE is refused with a set operator, so it is left out.
	afterOperandKeywords = []string{"UNION", "UNION ALL", "EXCEPT", "INTERSECT", "ORDER BY", "LIMIT", "OFFSET", "FETCH FIRST"}
	// insertSourceKeywords start the rows of an INSERT.
	insertSourceKeywords = []string{"VALUES", "SELECT", "WITH", "TABLE"}
	// operatorKeywords continue an operand.
	operatorKeywords = []string{"AND", "OR", "NOT", "IS NULL", "IS NOT NULL", "IS DISTINCT FROM", "IN", "LIKE", "ILIKE", "BETWEEN"}
)

// groupUse is what a '(' opens.
type groupUse int

const (
	groupOther   groupUse = iota
	groupOperand          // a query: the statement itself, a set operator's side, the body of a CREATE
	groupExists           // an EXISTS's
	groupCTE              // a WITH's, which may change rows too
)

// groupUseAt is what the '(' at tokens[open] opens; those right around it only
// add parentheses, and make a query in an EXISTS or a WITH an operand.
func groupUseAt(tokens []sqlparse.Token, open int) groupUse {
	at := open
	for at > 0 && tokens[at-1].Kind == sqlparse.TokenParenOpen {
		at--
	}
	before := tokens[:at]
	if at == 0 || sqlparse.OpensQueryBody(before) {
		return groupOperand
	}
	_, frame := innermostGroup(before)
	use := groupOther
	switch {
	case endsInSetOperator(frame):
		return groupOperand
	case wordIs(before[at-1], "exists"):
		use = groupExists
	case withListEnd(append(slices.Clone(frame), sqlparse.Token{Kind: sqlparse.TokenParenOpen}, sqlparse.Token{Kind: sqlparse.TokenParenClose})) >= 0:
		use = groupCTE
	}
	if use != groupOther && at < open {
		use = groupOperand
	}
	return use
}

// endsInSetOperator reports whether frame ends in a set operator, its ALL or
// DISTINCT included.
func endsInSetOperator(frame []sqlparse.Token) bool {
	n := len(frame)
	if n > 1 && (wordIs(frame[n-1], "all") || wordIs(frame[n-1], "distinct")) {
		n--
	}
	return n > 0 && isSetOperator(frame[n-1])
}

// groupStartChoices is the first words in the '(' that ends tokens, where only
// a query fits.
func groupStartChoices(tokens []sqlparse.Token, inv *completionInventory) (choices []string, ok bool) {
	n := len(tokens)
	if n == 0 || tokens[n-1].Kind != sqlparse.TokenParenOpen {
		return nil, false
	}
	switch groupUseAt(tokens, n-1) {
	case groupOther:
		return nil, false
	case groupCTE:
		choices = withBodyKeywords
		if inv.lacks(pgmo.PostgreSQL17) { // a MERGE without a RETURNING yields nothing
			choices = slices.DeleteFunc(slices.Clone(choices), func(w string) bool { return w == "MERGE INTO" })
		}
	default:
		choices = queryKeywords
	}
	return append(slices.Clone(choices), "WITH"), true
}

// afterGroupChoices is what continues the parenthesised query that ends tokens
// and frame, their innermost group: another operand, or what ends the whole.
func afterGroupChoices(tokens, frame []sqlparse.Token) (choices []string, ok bool) {
	n := len(tokens)
	if tokens[n-1].Kind != sqlparse.TokenParenClose {
		return nil, false
	}
	open, _ := innermostGroup(tokens[:n-1])
	first := open
	if open < 0 {
		return nil, false
	}
	for tokens[first].Kind == sqlparse.TokenParenOpen {
		first++
	}
	if !queryWord(tokens[first]) {
		return nil, false
	}
	inserts := insertHead(tokens[n-len(frame):open]) != headNone
	if !inserts && groupUseAt(tokens, open) != groupOperand {
		return nil, false
	}
	choices = slices.Clone(afterOperandKeywords)
	if inserts {
		choices = append(choices, "ON CONFLICT", "RETURNING")
	}
	return choices, true
}

// insertPlace is how far an INSERT's head has got.
type insertPlace int

const (
	headNone       insertPlace = iota
	headTarget                 // INSERT INTO t
	headAlias                  // ... AS a
	headColumns                // ... (a, b)
	headOverriding             // ... OVERRIDING SYSTEM VALUE
)

// insertHead reads frame as the head of an INSERT, whole up to its rows.
func insertHead(frame []sqlparse.Token) insertPlace {
	i := slices.IndexFunc(frame, func(t sqlparse.Token) bool { return wordIs(t, "insert") })
	if i < 0 || i > 0 && withListEnd(frame[:i]) != 0 && !leadsExplain(frame[:i]) {
		return headNone
	}
	rest := frame[i+1:]
	next := func(ok bool, n int) bool {
		if ok {
			rest = rest[n:]
		}
		return ok
	}
	if !next(len(rest) > 1 && wordIs(rest[0], "into") && rest[1].Kind == sqlparse.TokenIdent, 2) {
		return headNone
	}
	for next(len(rest) > 1 && rest[0].Kind == sqlparse.TokenDot && rest[1].Kind == sqlparse.TokenIdent, 2) {
	}
	place := headTarget
	if next(len(rest) > 1 && wordIs(rest[0], "as"), 2) {
		place = headAlias
	}
	if len(rest) > 0 && rest[0].Kind == sqlparse.TokenParenOpen {
		end := slices.IndexFunc(rest, func(t sqlparse.Token) bool { return t.Kind == sqlparse.TokenParenClose })
		if end < 2 || queryWord(rest[1]) {
			return headNone
		}
		rest, place = rest[end+1:], headColumns
	}
	if next(len(rest) > 2 && wordIs(rest[0], "overriding") && wordIs(rest[2], "value"), 3) {
		place = headOverriding
	}
	if len(rest) > 0 {
		return headNone
	}
	return place
}

// queryWord reports whether t starts a query.
func queryWord(t sqlparse.Token) bool {
	return wordIs(t, "select") || wordIs(t, "values") || wordIs(t, "table") || wordIs(t, "with")
}

// insertChoices is what follows an INSERT's head ending frame.
func insertChoices(frame []sqlparse.Token) (choices []string, ok bool) {
	place := insertHead(frame)
	if place == headNone {
		return nil, false
	}
	choices = slices.Clone(insertSourceKeywords)
	if place != headOverriding {
		choices = append(choices, "OVERRIDING SYSTEM VALUE", "OVERRIDING USER VALUE")
	}
	if place == headTarget || place == headAlias {
		choices = append(choices, "DEFAULT VALUES")
	}
	if place == headTarget {
		choices = append(choices, "AS")
	}
	return choices, true
}

// expressionFollowChoices is the words after an operand where no name fits.
func expressionFollowChoices(pos *completionPosition, inv *completionInventory) (choices []string, ok bool) {
	if pos.scope.Clause != sqlparse.ClauseTable {
		if words := timeZoneChoices(pos.before, pos.cur.Prefix, inv); words != nil {
			return words, true
		}
	}
	if words, ok := groupStartChoices(pos.before, inv); ok {
		return words, true
	}
	if words, ok := starFollowChoices(pos); ok {
		return words, true
	}
	if words, ok := windowChoices(pos.before, pos.cur.Prefix); ok {
		return words, true
	}
	if words, ok := caseChoices(pos.before, pos.cur.Prefix); ok {
		return words, true
	}
	if words, ok := mergeChoices(pos.before, pos.cur.Prefix, inv); ok {
		// The left of a SET's '=' is a name with no word after it.
		if pos.scope.TargetColumns {
			return nil, true
		}
		return words, true
	}
	return operandChoices(pos)
}

// caseChoices is the next word of the CASE still open where an operand of its
// ends tokens. Beside a started word an operator may still continue that.
func caseChoices(tokens []sqlparse.Token, prefix string) (choices []string, ok bool) {
	type arm struct {
		word  string // the last of its own words
		value int    // where what follows that starts
		plain bool   // CASE x WHEN 1, not CASE WHEN x = 1
	}
	_, frame := innermostGroup(tokens)
	var cases []arm
	depth := 0
	for i, t := range frame {
		switch t.Kind {
		case sqlparse.TokenParenOpen:
			depth++
		case sqlparse.TokenParenClose:
			depth--
		case sqlparse.TokenKeyword:
			if depth > 0 {
				continue
			}
			n := len(cases)
			switch t.Text {
			case "CASE":
				if i == 0 || frame[i-1].Kind != sqlparse.TokenDot && !wordIs(frame[i-1], "as") {
					cases = append(cases, arm{t.Text, i + 1, false})
				}
			case "WHEN", "THEN", "ELSE":
				if n > 0 {
					c := &cases[n-1]
					c.plain = c.plain || c.word == "CASE" && i > c.value
					c.word, c.value = t.Text, i+1
				}
			case "END":
				cases = cases[:max(n-1, 0)]
			case "FROM":
				if !sqlparse.IsDistinctFrom(frame, i) {
					cases = nil
				}
			case "SELECT", "WHERE", "HAVING", "ORDER", "LIMIT", "OFFSET", "SET", "RETURNING", "UNION", "EXCEPT", "INTERSECT":
				cases = nil // one left open in the clause before
			}
		}
	}
	if len(cases) == 0 {
		return nil, false
	}
	c := cases[len(cases)-1]
	value := frame[c.value:]
	if len(value) == 0 {
		return nil, false
	}
	switch between, whole := operandEnds(value); {
	case !whole:
		return nil, false
	case between:
		return []string{"AND"}, true
	}
	switch c.word {
	case "CASE":
		choices = []string{"WHEN"}
	case "WHEN":
		choices = []string{"THEN", "AND", "OR"}
		if c.plain {
			choices = choices[:1]
		}
	case "THEN":
		choices = []string{"WHEN", "ELSE", "END"}
	case "ELSE":
		choices = []string{"END"}
	}
	if prefix != "" {
		choices = append(choices, operatorKeywords...)
	}
	return choices, true
}

// starFollowChoices is what follows a finished star of a select or RETURNING
// list: it takes no alias, so a comma or the next clause.
func starFollowChoices(pos *completionPosition) (choices []string, ok bool) {
	n := len(pos.before)
	if pos.star != nil || n == 0 {
		return nil, false
	}
	star := sqlparse.StarAt(pos.before, nil, pos.before[n-1].End)
	if star == nil || !star.Item {
		return nil, false
	}
	open, frame := innermostGroup(pos.before)
	for _, t := range slices.Backward(frame) {
		if wordIs(t, "returning") {
			if open < 0 && pos.pl == nil && pos.cur.Prefix != "" {
				choices = statementKeywords // as after COMMIT
			}
			return choices, true
		}
		if wordIs(t, "select") {
			break
		}
	}
	from, comma := false, false
	if len(pos.after) > 0 {
		from, comma = wordIs(pos.after[0], "from"), pos.after[0].Kind == sqlparse.TokenComma
	}
	if comma {
		return nil, true
	}
	if !from {
		choices = append(choices, "FROM")
	}
	// INTO is the outermost query's.
	if open < 0 && (!from || pos.cur.Prefix != "") {
		choices = append(choices, "INTO")
	}
	return choices, true
}

// timeZoneChoices is what is left of AT TIME ZONE, or AT LOCAL, after an operand
// and AT that end tokens; nil anywhere else, and where the word begun shows AT
// to be an alias ("SELECT ts at fr|").
func timeZoneChoices(tokens []sqlparse.Token, prefix string, inv *completionInventory) []string {
	n := len(tokens)
	var words []string
	switch {
	case endsInWords(tokens, "at", "time") && endsOperand(tokens[:n-2]):
		words = []string{"ZONE"}
	case endsInWords(tokens, "at") && endsOperand(tokens[:n-1]):
		words = []string{"TIME ZONE"}
		if !inv.lacks(pgmo.PostgreSQL17) {
			words = append(words, "LOCAL")
		}
	}
	if !slices.ContainsFunc(words, func(w string) bool { return strings.HasPrefix(w, strings.ToUpper(prefix)) }) {
		return nil
	}
	return words
}

// namesTimeZone reports whether tokens end where AT TIME ZONE takes its zone.
func namesTimeZone(tokens []sqlparse.Token) bool {
	return endsInWords(tokens, "at", "time", "zone") && endsOperand(tokens[:len(tokens)-3])
}

// endsInWords reports whether tokens end in the bare words, in lower case.
func endsInWords(tokens []sqlparse.Token, words ...string) bool {
	from := len(tokens) - len(words)
	if from < 0 {
		return false
	}
	for i, w := range words {
		if !wordIs(tokens[from+i], w) {
			return false
		}
	}
	return true
}

// timeZoneItems is the server's zones as literals, then what else an expression
// may start with.
func (c *sqlCompletion) timeZoneItems(pos *completionPosition, inv *completionInventory, path []string) []editor.CompletionItem {
	zones := c.zoneNameItems(pos, inv)
	if len(zones) == 1 && zones[0].Placeholder {
		return zones
	}
	return mergeArgumentItems(zones, c.nameItems(pos, inv, path))
}

// zoneNameItems is the server's zones, each a whole literal.
func (c *sqlCompletion) zoneNameItems(pos *completionPosition, inv *completionInventory) []editor.CompletionItem {
	zones, ready := c.names(inv, sqlparse.DDLTimeZone)
	if !ready {
		return []editor.CompletionItem{loadingCompletionItem}
	}
	pl := strings.ToLower(pos.cur.Prefix)
	var items []editor.CompletionItem
	for _, z := range zones.list {
		if ok, partial := nameMatch(z.name, pl); ok {
			// A city is typed without its region: "buch" is Europe/Bucharest in full.
			partial = partial && !strings.Contains(strings.ToLower(z.name), "/"+pl)
			items = append(items, editor.CompletionItem{Text: pgsql.QuoteLiteral(z.name), Label: z.name, Detail: detailTimeZone, Partial: partial})
		}
	}
	return sortItems(items)
}
