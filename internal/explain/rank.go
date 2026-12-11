package explain

import (
	"cmp"
	"slices"
)

// RankBy selects the measure Statement.Rank orders nodes by. The viewer's
// highlights and the CLI's plan digest both rank through it, so the two
// agree on which nodes are the expensive ones.
type RankBy int

const (
	RankByCost     RankBy = iota // own cost (Node.OwnCost)
	RankByRows                   // Node.Rows
	RankByTime                   // Node.ExclusiveTime
	RankByEstimate               // Node.EstimateFactor: the worst row estimates first
)

// compare orders a before b when a ranks higher by by.
func (by RankBy) compare(a, b *Node) int {
	switch by {
	case RankByRows:
		return cmp.Compare(b.Rows(), a.Rows())
	case RankByTime:
		return cmp.Compare(b.ExclusiveTime, a.ExclusiveTime)
	case RankByEstimate:
		return cmp.Compare(b.EstimateFactor(), a.EstimateFactor())
	default:
		return cmp.Compare(b.OwnCost(), a.OwnCost())
	}
}

// Rank returns the statement's nodes sorted descending by by; ties keep
// preorder (Nodes).
func (s *Statement) Rank(by RankBy) []*Node {
	nodes := s.Nodes()
	slices.SortStableFunc(nodes, by.compare)
	return nodes
}

// Ranked is one node of a Plan, with the index of its statement in
// Plan.Statements.
type Ranked struct {
	Stmt int
	Node *Node
}

// Rank returns every node of every statement sorted descending by by. Cost
// ranks by own cost, not by share of the statement, so a trivial
// statement's lone node does not outrank another's expensive scan. Ties
// keep statement order, then preorder.
func (p *Plan) Rank(by RankBy) []Ranked {
	var out []Ranked
	for i, st := range p.Statements {
		for _, n := range st.Nodes() {
			out = append(out, Ranked{Stmt: i, Node: n})
		}
	}
	slices.SortStableFunc(out, func(a, b Ranked) int { return by.compare(a.Node, b.Node) })
	return out
}
