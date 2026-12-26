// Package indexadvice reads, out of a statement's estimated plan and what the
// catalog says of its tables, the B-tree indexes worth testing for it
// (Candidates), and picks among tested ones (Best). It proposes, HypoPG
// disposes: internal/query's SuggestIndexes plans the statement with each. No
// screen and no connection (docs/decisions.md § Index suggestions).
package indexadvice
