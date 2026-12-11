package explain

import (
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// label.go names a node as EXPLAIN's text format does — the words of its
// line before the costs ("Index Only Scan using customers_pkey on customers
// c") — from the JSON's keys, which hold the parts separately: the JSON's
// "Node Type" is the text's name only for most nodes. Checked against
// FORMAT TEXT of the same statements on pg15 and pg18 (testdata/*.txt).

// DisplayOp returns the node's operation as the text format names it:
// "Node Type" with what the text folds into the name — an aggregate's
// strategy and partial mode ("Finalize GroupAggregate"), a join's type
// ("Hash Left Join"), a set operation's strategy and command ("HashSetOp
// Except All"), a ModifyTable's operation ("Update"), "Parallel" and
// "Async".
func (n *Node) DisplayOp() string {
	op := n.NodeType
	text := func(key string) string {
		v, _ := n.Properties.Get(key)
		s, _ := v.(string)
		return s
	}
	switch n.NodeType {
	case "Aggregate":
		switch n.Strategy {
		case "Sorted":
			op = "GroupAggregate"
		case "Hashed":
			op = "HashAggregate"
		case "Mixed":
			op = "MixedAggregate"
		}
		switch text("Partial Mode") {
		case "Partial", "Finalize":
			op = text("Partial Mode") + " " + op
		}
	case "Nested Loop", "Hash Join", "Merge Join":
		if n.JoinType != "" && n.JoinType != "Inner" {
			op = strings.TrimSuffix(n.NodeType, " Join") + " " + n.JoinType + " Join"
		}
	case "SetOp":
		if n.Strategy == "Hashed" {
			op = "HashSetOp"
		}
		if cmd := text("Command"); cmd != "" {
			op += " " + cmd
		}
	case "ModifyTable":
		if o := text("Operation"); o != "" {
			op = o
		}
	case "Foreign Scan":
		if o := text("Operation"); o != "" && o != "Select" {
			op = "Foreign " + o
		}
	case "Custom Scan":
		if p := text("Custom Plan Provider"); p != "" {
			op += " (" + p + ")"
		}
	}
	if async, _ := n.Properties.Get("Async Capable"); async == true {
		op = "Async " + op
	}
	if n.ParallelAware {
		op = "Parallel " + op
	}
	return op
}

// Label returns the node as the text format's line names it, without the
// figures: DisplayOp, then the index an index scan uses ("using …",
// "Backward" before it), and what the node reads or writes ("on
// schema.relation alias", the alias left out when it is the name).
// Identifiers are quoted as the server quotes them.
func (n *Node) Label() string {
	var b strings.Builder
	b.WriteString(n.DisplayOp())
	switch n.NodeType {
	case "Index Scan", "Index Only Scan":
		if dir, _ := n.Properties.Get("Scan Direction"); dir == "Backward" {
			b.WriteString(" Backward")
		}
		if n.IndexName != "" {
			b.WriteString(" using " + pgsql.QuoteIdent(n.IndexName))
		}
	case "Bitmap Index Scan":
		if n.IndexName != "" {
			b.WriteString(" on " + pgsql.QuoteIdent(n.IndexName))
		}
	}
	object := n.objectName()
	if object == "" && n.Alias == "" {
		return b.String()
	}
	b.WriteString(" on")
	if object != "" {
		b.WriteByte(' ')
		if n.Schema != "" {
			b.WriteString(pgsql.QuoteIdent(n.Schema) + ".")
		}
		b.WriteString(pgsql.QuoteIdent(object))
	}
	if n.Alias != "" && n.Alias != object {
		b.WriteString(" " + pgsql.QuoteIdent(n.Alias))
	}
	return b.String()
}

// objectName is what the node scans or modifies, by the key EXPLAIN names
// it under; "" for a node that names none (a Subquery Scan, a Values Scan,
// which have an alias only).
func (n *Node) objectName() string {
	if n.RelationName != "" {
		return n.RelationName
	}
	for _, key := range []string{"Function Name", "Table Function Name", "CTE Name", "Tuplestore Name"} {
		if v, ok := n.Properties.Get(key); ok {
			if s, _ := v.(string); s != "" {
				return s
			}
		}
	}
	return ""
}
