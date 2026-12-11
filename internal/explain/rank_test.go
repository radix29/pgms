package explain

import "testing"

func TestRank(t *testing.T) {
	st := mustParseFile(t, "testdata/pg15_sort_spill.json").Statements[0]
	if got := st.Rank(RankByTime)[0]; got.NodeType != "Sort" {
		t.Errorf("most time: %s", got.Label())
	}
	if got := st.Rank(RankByCost)[0]; got.NodeType != "Gather Merge" {
		t.Errorf("most cost: %s", got.Label())
	}
	nl := mustParseFile(t, "testdata/pg15_nested_loop.json").Statements[0]
	byEst := nl.Rank(RankByEstimate)
	// The outer scan (1 estimated, 49 returned) and the join it fed (150,
	// 7,350) tie at 49; preorder breaks the tie.
	if byEst[0] != nl.Root || byEst[1].ID != 1 {
		t.Errorf("worst estimates: %s, %s", byEst[0].Label(), byEst[1].Label())
	}
	if got := nl.Rank(RankByRows)[0]; got.NodeType != "Nested Loop" && got.NodeType != "Bitmap Heap Scan" {
		t.Errorf("most rows: %s", got.Label())
	}
	// Across statements, a trivial statement's lone node does not outrank
	// another's expensive one.
	plan := mustParseFile(t, "testdata/pg15_parallel.json")
	other := mustParseFile(t, "testdata/pg15_never_executed.json")
	plan.Statements = append(plan.Statements, other.Statements...)
	if r := plan.Rank(RankByCost)[0]; r.Stmt != 0 {
		t.Errorf("plan rank: statement %d %s", r.Stmt, r.Node.Label())
	}
}
