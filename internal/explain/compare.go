package explain

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

// compare.go pairs two plans of the same query for side-by-side comparison
// (gossms's showplan/compare.go, SSMS's Compare Showplan, over EXPLAIN's
// node tree). Pure data; presentation is the caller's.

// ChangeKind classifies one line of a comparison.
type ChangeKind int

const (
	ChangeSame      ChangeKind = iota // matched, and nothing compared differs
	ChangeDifferent                   // matched, but the estimates or counters moved
	ChangeOnlyLeft                    // present in the left plan only
	ChangeOnlyRight                   // present in the right plan only
)

// String names the kind for a grid cell. "Only in A/B" rather than left/right,
// since the caller labels its columns.
func (k ChangeKind) String() string {
	switch k {
	case ChangeSame:
		return "Same"
	case ChangeDifferent:
		return "Changed"
	case ChangeOnlyLeft:
		return "Only in A"
	case ChangeOnlyRight:
		return "Only in B"
	}
	return ""
}

// NodeDiff is one comparison line: a matched node pair, or a node in one plan
// only. Depth is the depth in the left tree (right for right-only lines), for
// indentation.
type NodeDiff struct {
	Depth int
	Kind  ChangeKind
	Left  *Node
	Right *Node

	// Changes names each differing property; empty for identical pairs and
	// one-sided lines.
	Changes []string
}

// Node returns whichever side exists, preferring the left.
func (d NodeDiff) Node() *Node {
	if d.Left != nil {
		return d.Left
	}
	return d.Right
}

// PropDiff is one statement-level property compared across the plans.
type PropDiff struct {
	Name        string
	Left, Right string
	Different   bool
}

// CompareStatements pairs two statements' nodes in preorder and reports what
// differs.
//
// Nodes match by node type and strategy and by what they read, in sibling
// order: two Index Scans of one table pair even if the index changed (the
// comparison users want), and so do a Hash Join and a Hash Left Join. A
// changed operation (a Bitmap Heap Scan become an Index Scan, a Hash Join a
// Nested Loop, a HashAggregate a GroupAggregate) doesn't pair and shows as
// two one-sided lines.
func CompareStatements(a, b *Statement) []NodeDiff {
	var out []NodeDiff
	if a == nil || b == nil {
		return out
	}
	var walk func(l, r *Node, depth int)

	// only emits a subtree as one-sided lines.
	var only func(n *Node, depth int, kind ChangeKind)
	only = func(n *Node, depth int, kind ChangeKind) {
		if n == nil {
			return
		}
		d := NodeDiff{Depth: depth, Kind: kind}
		if kind == ChangeOnlyLeft {
			d.Left = n
		} else {
			d.Right = n
		}
		out = append(out, d)
		for _, c := range n.Children {
			only(c, depth+1, kind)
		}
	}

	walk = func(l, r *Node, depth int) {
		changes := nodeChanges(l, r)
		kind := ChangeSame
		if len(changes) > 0 {
			kind = ChangeDifferent
		}
		out = append(out, NodeDiff{Depth: depth, Kind: kind, Left: l, Right: r, Changes: changes})

		// Pair children greedily in order: each left child takes the first
		// unclaimed right child with the same signature. Siblings are two or
		// three wide (an Append's more, each on its own partition), so an LCS
		// pass wouldn't differ where it matters.
		taken := make([]bool, len(r.Children))
		match := make([]int, len(l.Children))
		for i, lc := range l.Children {
			match[i] = -1
			for j, rc := range r.Children {
				if !taken[j] && signature(lc) == signature(rc) {
					taken[j], match[i] = true, j
					break
				}
			}
		}
		// Emit in left order, each unmatched right child after the matched
		// sibling it follows, so an added subtree shows where it was added.
		next := 0
		emitRightUpTo := func(limit int) {
			for ; next < limit; next++ {
				if !taken[next] {
					only(r.Children[next], depth+1, ChangeOnlyRight)
					taken[next] = true
				}
			}
		}
		for i, lc := range l.Children {
			if j := match[i]; j >= 0 {
				emitRightUpTo(j)
				walk(lc, r.Children[j], depth+1)
				next = j + 1
				continue
			}
			only(lc, depth+1, ChangeOnlyLeft)
		}
		emitRightUpTo(len(r.Children))
	}

	if a.Root == nil || b.Root == nil {
		only(a.Root, 0, ChangeOnlyLeft)
		only(b.Root, 0, ChangeOnlyRight)
		return out
	}
	walk(a.Root, b.Root, 0)
	return out
}

// signature identifies a node across plans: its type and strategy (the
// physical operation) and what it reads, without the index or the join type
// (see CompareStatements). A subplan's name is in it, so a CTE pairs with
// the same CTE.
func signature(n *Node) string {
	return strings.Join([]string{n.NodeType, n.Strategy, n.SubplanName, n.Schema, n.objectName(), n.Alias}, "|")
}

// nodeChanges names what differs between two matched nodes.
//
// Estimates use a relative tolerance, since a re-plan against slightly
// different statistics nudges every number. Runtime counts are compared
// exactly: they are measurements, and hiding a buffers delta hides what the
// user is tuning. Times are not compared: no two runs take the same time.
func nodeChanges(l, r *Node) []string {
	var out []string
	if l.IndexName != r.IndexName {
		out = append(out, "Index "+dashIfEmpty(l.IndexName)+" → "+dashIfEmpty(r.IndexName))
	}
	if l.JoinType != r.JoinType {
		out = append(out, "Join type "+dashIfEmpty(l.JoinType)+" → "+dashIfEmpty(r.JoinType))
	}
	if l.ParallelAware != r.ParallelAware {
		out = append(out, "Parallel "+yesNo(l.ParallelAware)+" → "+yesNo(r.ParallelAware))
	}
	if l.WorkersPlanned != r.WorkersPlanned {
		out = append(out, fmt.Sprintf("Workers planned %d → %d", l.WorkersPlanned, r.WorkersPlanned))
	}
	if moved(l.PlanRows, r.PlanRows) {
		out = append(out, fmt.Sprintf("Est rows %s → %s", rows(l.PlanRows), rows(r.PlanRows)))
	}
	if moved(l.TotalCost, r.TotalCost) {
		out = append(out, fmt.Sprintf("Est cost %s → %s", cost(l.TotalCost), cost(r.TotalCost)))
	}
	if l.Analyzed && r.Analyzed {
		if l.Executed() != r.Executed() {
			out = append(out, "Executed "+yesNo(l.Executed())+" → "+yesNo(r.Executed()))
		}
		if a, b := l.ActualRowsTotal(), r.ActualRowsTotal(); a != b {
			out = append(out, "Actual rows "+FormatCount(a)+" → "+FormatCount(b))
		}
		if l.ActualLoops != r.ActualLoops {
			out = append(out, "Loops "+FormatCount(l.ActualLoops)+" → "+FormatCount(r.ActualLoops))
		}
		if a, b := sharedBlocks(l), sharedBlocks(r); a != b {
			out = append(out, "Own shared buffers "+FormatCount(a)+" → "+FormatCount(b))
		}
	}
	return out
}

// sharedBlocks is the shared buffers a node touched itself, hit or read:
// gossms's logical reads, what a node costs in pages whether or not they
// were cached.
func sharedBlocks(n *Node) int64 {
	return n.ExclusiveBuffers.SharedHit + n.ExclusiveBuffers.SharedRead
}

// changeTolerance is 1%: absorbs a re-estimate, catches real differences.
const changeTolerance = 0.01

// moved reports whether two numbers differ beyond the tolerance. Any move away
// from zero counts. The equality check above also keeps scale non-zero.
func moved(a, b float64) bool {
	if a == b {
		return false
	}
	scale := math.Max(math.Abs(a), math.Abs(b))
	return math.Abs(a-b)/scale > changeTolerance
}

// CostChange is how far an estimated cost moved from before to after, in
// percent: "-97.3%", "none", or a dash from a cost of zero.
func CostChange(before, after float64) string {
	switch {
	case before == after:
		return "none"
	case before <= 0:
		return "-"
	}
	return fmt.Sprintf("%+.1f%%", (after-before)/before*100)
}

// CompareProperties compares the statement-level figures shown above the
// trees. Every property is listed, matching or not, so the table has a fixed
// shape.
func CompareProperties(a, b *Statement) []PropDiff {
	if a == nil || b == nil {
		return nil
	}
	var out []PropDiff
	add := func(name string, get func(*Statement) string) {
		l, r := get(a), get(b)
		out = append(out, PropDiff{Name: name, Left: l, Right: r, Different: l != r})
	}
	root := func(get func(*Node) string) func(*Statement) string {
		return func(s *Statement) string {
			if s.Root == nil {
				return "-"
			}
			return get(s.Root)
		}
	}
	add("Top node", root(func(n *Node) string { return n.DisplayOp() }))
	add("Estimated total cost", root(func(n *Node) string { return cost(n.TotalCost) }))
	add("Estimated rows", root(func(n *Node) string { return rows(n.PlanRows) }))
	add("Actual rows", root(func(n *Node) string {
		if !n.Analyzed {
			return "-"
		}
		return FormatCount(n.ActualRowsTotal())
	}))
	add("Nodes", func(s *Statement) string { return fmt.Sprint(len(s.Nodes())) })
	add("Workers planned", func(s *Statement) string {
		var w int64
		for _, n := range s.Nodes() {
			w += n.WorkersPlanned
		}
		return fmt.Sprint(w)
	})
	add("Warnings", func(s *Statement) string {
		w := 0
		for _, n := range s.Nodes() {
			w += len(n.Warnings)
		}
		return fmt.Sprint(w)
	})
	add("Query identifier", func(s *Statement) string {
		if s.QueryIdentifier == 0 {
			return "-"
		}
		return fmt.Sprint(s.QueryIdentifier)
	})
	add("Planning time", func(s *Statement) string { return durationOrDash(s.PlanningTime) })
	add("Execution time", func(s *Statement) string { return durationOrDash(s.ExecutionTime) })
	add("Shared buffers hit", root(func(n *Node) string { return blocks(n, "Shared Hit Blocks", n.Buffers.SharedHit) }))
	add("Shared buffers read", root(func(n *Node) string { return blocks(n, "Shared Read Blocks", n.Buffers.SharedRead) }))
	add("Temp buffers written", root(func(n *Node) string { return blocks(n, "Temp Written Blocks", n.Buffers.TempWritten) }))
	add("Settings", func(s *Statement) string { return settingsText(s.Settings) })
	return out
}

// blocks is a buffer count EXPLAIN reported under key, or a dash when it
// reported none (no BUFFERS option): a zero would read as nothing touched.
func blocks(n *Node, key string, v int64) string {
	if _, ok := n.Properties.Get(key); !ok {
		return "-"
	}
	return FormatCount(v)
}

// durationOrDash is a statement's time, a dash when EXPLAIN did not report
// it (SUMMARY off, or not analyzed).
func durationOrDash(d time.Duration) string {
	if d == 0 {
		return "-"
	}
	return FormatDuration(d)
}

// settingsText writes SETTINGS' changed planner settings sorted by name, so
// two plans run under different ones read as different.
func settingsText(m map[string]string) string {
	if len(m) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		parts = append(parts, k+" = "+m[k])
	}
	return strings.Join(parts, ", ")
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func yesNo(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}

// rows and cost render as EXPLAIN does: rows whole, costs to two decimals.
func rows(v float64) string { return fmt.Sprintf("%.0f", v) }
func cost(v float64) string { return fmt.Sprintf("%.2f", v) }
