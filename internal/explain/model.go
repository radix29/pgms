package explain

import (
	"math"
	"time"

	"github.com/radix29/pgmo"
)

// Plan is a parsed EXPLAIN document.
type Plan struct {
	// Statements holds one statement per plan in the document: one, unless
	// a rule rewrote the statement into several.
	Statements []*Statement
	JSON       string // the source document, decoded to UTF-8
}

// HasActual reports whether the plan was analyzed: its nodes carry what they
// actually did.
func (p *Plan) HasActual() bool {
	for _, st := range p.Statements {
		if st.Root.Analyzed {
			return true
		}
	}
	return false
}

// Statement is one statement's plan. The embedded QueryPlan holds what
// EXPLAIN reports about the statement as a whole: planning and execution
// time, triggers, settings, auto_explain's QueryText, and every key in
// Properties.
type Statement struct {
	*pgmo.QueryPlan
	Root *Node
}

// Nodes returns every node of the statement in preorder, which is the order
// EXPLAIN lists them in: Node.ID indexes it.
func (s *Statement) Nodes() []*Node {
	var out []*Node
	var walk func(n *Node)
	walk = func(n *Node) {
		out = append(out, n)
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(s.Root)
	return out
}

// TotalCost is the statement's estimated cost: its root's — the denominator
// of Node.Cost; 0 for a statement without a tree.
func (s *Statement) TotalCost() float64 {
	if s.Root == nil {
		return 0
	}
	return s.Root.TotalCost
}

// Node is one plan node. The embedded PlanNode holds what EXPLAIN reported
// (its Plans are the same children as Children, unwrapped); the rest is
// derived from the tree when the plan is parsed.
type Node struct {
	*pgmo.PlanNode

	ID       int // position in Statement.Nodes, the root 0
	Depth    int // the root 0
	Parent   *Node
	Children []*Node

	// Processes is how many processes ran the node: below a Gather or
	// Gather Merge, its workers and, as it usually does, the leader —
	// counted from the loops of the Gather's child, so a leader that did
	// not take part is not counted; 1 elsewhere. The node's loops are
	// spread over them, and so is its time.
	Processes int

	// InclusiveTime is the node's time with its children's: what it took
	// over every loop, on the processes' wall clock (Actual Total Time ×
	// loops ÷ Processes). ExclusiveTime is its own: the children's taken
	// out, and the InitPlans charged to it (see charge). Both are zero on
	// a node not timed (Timed).
	InclusiveTime, ExclusiveTime time.Duration

	// ExclusiveBuffers is the node's own buffer use, out of Buffers (which
	// counts its children's) as ExclusiveTime is out of InclusiveTime;
	// each count is at least zero.
	ExclusiveBuffers pgmo.PlanBuffers

	// Warnings are what to look at first in the node, most important
	// first: the most time and the worst row estimate of the statement, a
	// sequential scan of a large relation, a sort or hash that spilled to
	// disk (warnings.go).
	Warnings []string

	// charged are the InitPlans whose work ran inside this node, beyond
	// its children: see charge.
	charged []*Node
}

// Executed reports the node ran at least once: false on an estimated plan
// and on a node the executor never reached ("never executed").
func (n *Node) Executed() bool { return n.Analyzed && n.ActualLoops > 0 }

// Timed reports the node's time was measured: analyzed with TIMING, which
// EXPLAIN ANALYZE has on unless TIMING off.
func (n *Node) Timed() bool {
	if !n.Analyzed {
		return false
	}
	_, ok := n.Properties.Get("Actual Total Time")
	return ok
}

// IsSubplan reports the node heads an InitPlan (a CTE's included) or a
// SubPlan: a plan of its own that its parent's expressions run, not one of
// its inputs.
func (n *Node) IsSubplan() bool {
	return n.ParentRelationship == "InitPlan" || n.ParentRelationship == "SubPlan"
}

// OwnCost returns the node's own estimated cost: its total cost minus its
// children's, at least zero. The planner adds an InitPlan's cost to the node
// it is attached to, and a SubPlan's per call to the node whose expressions
// call it, so a node that calls a SubPlan many times keeps the cost of every
// call after the first.
func (n *Node) OwnCost() float64 {
	own := n.TotalCost
	for _, c := range n.Children {
		own -= c.TotalCost
	}
	return max(own, 0)
}

// Cost returns the node's own cost as a fraction of stmtTotal
// (Statement.TotalCost), 0 when stmtTotal is not positive.
func (n *Node) Cost(stmtTotal float64) float64 {
	if stmtTotal <= 0 {
		return 0
	}
	return n.OwnCost() / stmtTotal
}

// ActualRowsTotal returns the rows the node returned over every loop: Actual
// Rows is their average per loop, rounded to a whole number before 18.
func (n *Node) ActualRowsTotal() int64 {
	return int64(math.Round(n.ActualRows * float64(n.ActualLoops)))
}

// Rows returns the rows the node returned over every loop when it was
// analyzed, else the planner's estimate (per loop: an estimated plan does
// not say how many loops there will be).
func (n *Node) Rows() int64 {
	if n.Analyzed {
		return n.ActualRowsTotal()
	}
	return int64(math.Round(n.PlanRows))
}

// EstimateRatio returns the node's actual rows per loop over the planner's
// estimate, each taken as at least one row — above 1 the planner
// underestimated, below 1 it overestimated — and false on a node that did
// not run. Both are per loop and, below a Gather, per process. A node whose
// parent stopped reading early (a Limit, a Merge Join's exhausted side, an
// EXISTS) returned fewer rows than it would have, which reads as an
// overestimate.
func (n *Node) EstimateRatio() (float64, bool) {
	if !n.Executed() {
		return 0, false
	}
	return max(n.ActualRows, 1) / max(n.PlanRows, 1), true
}

// EstimateFactor returns how many times the row estimate was off, either
// way (EstimateRatio or its inverse, at least 1); 1 on a node that did not
// run.
func (n *Node) EstimateFactor() float64 {
	r, ok := n.EstimateRatio()
	if !ok {
		return 1
	}
	return max(r, 1/r)
}
