package explain

import (
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/radix29/gokit/textenc"
	"github.com/radix29/pgmo"
)

// Parse decodes an EXPLAIN (FORMAT JSON) document — EXPLAIN's array, or
// auto_explain's single plan — in UTF-8 or UTF-16 with a BOM (a plan saved
// by a Windows editor). What is not such a document is refused with pgmo's
// error (pgmo.ErrInvalidRequest).
func Parse(data []byte) (*Plan, error) {
	text, _, _ := textenc.Decode(data)
	qps, err := pgmo.ParseExplainJSON([]byte(text))
	if err != nil {
		return nil, err
	}
	if len(qps) == 0 { // a DO INSTEAD NOTHING rule's statement
		return nil, errors.New("explain: the document holds no plan")
	}
	plan := &Plan{JSON: text}
	for _, qp := range qps {
		plan.Statements = append(plan.Statements, newStatement(qp))
	}
	return plan, nil
}

// newStatement builds a statement's tree and derives its figures.
func newStatement(qp *pgmo.QueryPlan) *Statement {
	st := &Statement{QueryPlan: qp}
	id := 0
	// procs is how many processes run pn (Node.Processes).
	var build func(pn *pgmo.PlanNode, parent *Node, procs int) *Node
	build = func(pn *pgmo.PlanNode, parent *Node, procs int) *Node {
		n := &Node{PlanNode: pn, ID: id, Parent: parent, Processes: procs}
		id++
		if parent != nil {
			n.Depth = parent.Depth + 1
		}
		inputs := procs
		if (pn.NodeType == "Gather" || pn.NodeType == "Gather Merge") && pn.ActualLoops > 0 {
			// The Gather's input runs once in every process per Gather loop.
			inputs = max(int(math.Round(float64(firstInput(pn).ActualLoops)/float64(pn.ActualLoops))), 1)
		}
		for _, c := range pn.Plans {
			if c.ParentRelationship == "InitPlan" {
				// An InitPlan runs once, in the leader, even below a Gather.
				n.Children = append(n.Children, build(c, n, 1))
			} else {
				n.Children = append(n.Children, build(c, n, inputs))
			}
		}
		return n
	}
	st.Root = build(qp.Plan, nil, 1)
	nodes := st.Nodes()
	// Every inclusive time first: charge compares them, and a node charged
	// with an InitPlan may come before it in preorder.
	for _, n := range nodes {
		if n.Timed() {
			n.InclusiveTime = time.Duration(int64(n.ActualTotalTime) * n.ActualLoops / int64(n.Processes))
		}
	}
	for _, n := range nodes {
		for _, c := range n.Children {
			if c.ParentRelationship == "InitPlan" {
				charge(n, c)
			}
		}
	}
	for _, n := range nodes {
		n.deriveExclusive()
	}
	st.deriveWarnings()
	return st
}

// firstInput is the Gather's input: its first child that is not an
// InitPlan; the Gather itself if it has none.
func firstInput(pn *pgmo.PlanNode) *pgmo.PlanNode {
	for _, c := range pn.Plans {
		if c.ParentRelationship != "InitPlan" {
			return c
		}
	}
	return pn
}

// charge files InitPlan init, attached to attach, with the node whose time
// holds its work. An InitPlan is listed under the node at the top of its
// query level, but it runs where its result is first needed: a CTE in the
// CTE Scan that reads it, any other in the node whose expressions use its
// output — attach itself, or a node far below it (a filter's comparison
// with a scalar subquery). Its time is then in that node's, and in every
// node above it: so it is that node's own time it comes out of, not
// attach's — and attach's children's time, one of which holds it, already
// takes it out of attach's.
//
// A node is found by the reference EXPLAIN writes for it: "(InitPlan
// 2).col1" from 17, "$1" — the "(returns $1)" of "InitPlan 2 (returns $1)"
// — before, a CTE by its CTE Scan's "CTE Name"; the first such node in
// preorder is the one. When none mentions it (its use is in an Output
// list, shown only with VERBOSE), attach is charged. A CTE read by several
// CTE Scans is charged in full to the first.
//
// An index scan's Index Cond (and Order By, TID Cond) is evaluated when the
// scan is rescanned, and a Nested Loop rescans its inner side itself, before
// the scan is timed: an InitPlan used only there ran in the Nested Loop's
// time (probed on pg16 and pg17: the inner scan took less time than the
// InitPlan). Last, on a timed plan, a node that took less time than the
// InitPlan cannot hold it: the charge moves up to the first that can.
func charge(attach, init *Node) {
	var uses func(n *Node, key string) bool
	if name, ok := strings.CutPrefix(init.SubplanName, "CTE "); ok {
		uses = func(n *Node, key string) bool {
			return n.NodeType == "CTE Scan" && key == "CTE Name" && cteName(n) == name
		}
	} else {
		refs := initPlanRefs(init.SubplanName)
		uses = func(n *Node, key string) bool {
			v, _ := n.Properties.Get(key)
			return key != "Subplan Name" && mentions(v, func(s string) bool {
				for _, ref := range refs {
					if containsRef(s, ref) {
						return true
					}
				}
				return false
			})
		}
	}
	// keys are the node's keys that use init.
	keys := func(n *Node) []string {
		var out []string
		for _, kv := range n.Properties {
			if uses(n, kv.Key) {
				out = append(out, kv.Key)
			}
		}
		return out
	}
	var used []string
	var find func(n *Node) *Node
	find = func(n *Node) *Node {
		if n == init {
			return nil
		}
		if used = keys(n); len(used) > 0 {
			return n
		}
		for _, c := range n.Children {
			if f := find(c); f != nil {
				return f
			}
		}
		return nil
	}
	target := find(attach)
	switch {
	case target == nil:
		target = attach
	case target != attach && target.ParentRelationship == "Inner" && target.Parent.NodeType == "Nested Loop" &&
		!slices.ContainsFunc(used, func(k string) bool { return !runtimeKeys[k] }):
		target = target.Parent
	}
	for target != attach && init.InclusiveTime > target.InclusiveTime {
		target = target.Parent
	}
	target.charged = append(target.charged, init)
}

// cteName is a CTE Scan's "CTE Name".
func cteName(n *Node) string {
	v, _ := n.Properties.Get("CTE Name")
	s, _ := v.(string)
	return s
}

// runtimeKeys are the keys of an index or TID scan's conditions evaluated
// when the scan starts or is rescanned, rather than per row.
var runtimeKeys = map[string]bool{"Index Cond": true, "Order By": true, "TID Cond": true}

// initPlanRefs are the references to an InitPlan's output: its parameters
// before 17 ("InitPlan 1 (returns $0,$1)"), "(InitPlan 1)" from 17, where
// an expression reads "(InitPlan 1).col1".
func initPlanRefs(name string) []string {
	if _, list, ok := strings.Cut(name, "(returns "); ok {
		list = strings.TrimSuffix(list, ")")
		return strings.Split(list, ",")
	}
	return []string{"(" + name + ")"}
}

// containsRef reports whether s holds ref, where a "$1" is not the start of
// a "$10".
func containsRef(s, ref string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], ref)
		if j < 0 {
			return false
		}
		end := i + j + len(ref)
		if !strings.HasPrefix(ref, "$") || end == len(s) || s[end] < '0' || s[end] > '9' {
			return true
		}
		i = end
	}
}

// mentions reports whether any text in v — a string, or those of a list or
// object — satisfies match.
func mentions(v any, match func(string) bool) bool {
	switch t := v.(type) {
	case string:
		return match(t)
	case []any:
		return slices.ContainsFunc(t, func(e any) bool { return mentions(e, match) })
	case pgmo.PlanProperties:
		return slices.ContainsFunc(t, func(kv pgmo.PlanProperty) bool { return mentions(kv.Value, match) })
	}
	return false
}

// deriveExclusive computes the node's own time and buffers, once every
// node's InclusiveTime is known: what its children did is taken out of what
// the node did, but for an InitPlan child, which is taken out of the node
// charged with it instead (charge).
func (n *Node) deriveExclusive() {
	own, buf := n.InclusiveTime, n.Buffers
	sub := func(c *Node) {
		own -= c.InclusiveTime
		buf = minusBuffers(buf, c.Buffers)
	}
	for _, c := range n.Children {
		if c.ParentRelationship != "InitPlan" {
			sub(c)
		}
	}
	for _, c := range n.charged {
		sub(c)
	}
	n.ExclusiveTime = max(own, 0)
	n.ExclusiveBuffers = buffersAtLeastZero(buf)
}

// minusBuffers is b less c, count by count.
func minusBuffers(b, c pgmo.PlanBuffers) pgmo.PlanBuffers {
	return pgmo.PlanBuffers{
		SharedHit: b.SharedHit - c.SharedHit, SharedRead: b.SharedRead - c.SharedRead,
		SharedDirtied: b.SharedDirtied - c.SharedDirtied, SharedWritten: b.SharedWritten - c.SharedWritten,
		LocalHit: b.LocalHit - c.LocalHit, LocalRead: b.LocalRead - c.LocalRead,
		LocalDirtied: b.LocalDirtied - c.LocalDirtied, LocalWritten: b.LocalWritten - c.LocalWritten,
		TempRead: b.TempRead - c.TempRead, TempWritten: b.TempWritten - c.TempWritten,
	}
}

// buffersAtLeastZero is b with every negative count made zero.
func buffersAtLeastZero(b pgmo.PlanBuffers) pgmo.PlanBuffers {
	return pgmo.PlanBuffers{
		SharedHit: max(b.SharedHit, 0), SharedRead: max(b.SharedRead, 0),
		SharedDirtied: max(b.SharedDirtied, 0), SharedWritten: max(b.SharedWritten, 0),
		LocalHit: max(b.LocalHit, 0), LocalRead: max(b.LocalRead, 0),
		LocalDirtied: max(b.LocalDirtied, 0), LocalWritten: max(b.LocalWritten, 0),
		TempRead: max(b.TempRead, 0), TempWritten: max(b.TempWritten, 0),
	}
}
