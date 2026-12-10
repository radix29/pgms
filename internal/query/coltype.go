package query

import "github.com/radix29/gokit/export"

// Cells are the server's own text output for every type (ResultSet), which
// already renders each type as psql shows it: numeric exact to its last
// digit, timestamptz in the session's TimeZone, interval in the session's
// IntervalStyle, arrays, ranges, json, jsonb, bytea (per bytea_output), uuid,
// inet and the geometric types in their input syntax. pgMS formats none of
// them a second way. What a column's type OID decides is everything around
// the text: alignment, how Show Value opens a cell, and how an export types
// it (docs/decisions.md § Results).
//
// RowDescription reports a domain's base type, so a domain over int4 is
// int4 here; an enum, composite or other user type reports its own OID and
// is text.

// Built-in type OIDs (pg_type.oid, fixed across versions; checked on pg15
// and pg18).
const (
	oidBool    = 16
	oidBytea   = 17
	oidInt8    = 20
	oidInt2    = 21
	oidInt4    = 23
	oidOID     = 26
	oidXID     = 28
	oidCID     = 29
	oidJSON    = 114
	oidXML     = 142
	oidFloat4  = 700
	oidFloat8  = 701
	oidMoney   = 790
	oidNumeric = 1700
	oidJSONB   = 3802
	oidXID8    = 5069
)

// ColumnKind is what a column's cells are, by type OID.
type ColumnKind int

const (
	KindText    ColumnKind = iota // every type not below, user types included
	KindNumber                    // integers, floats, oid, xid, cid
	KindDecimal                   // numeric and money: exact, never a float
	KindBool                      // t / f
	KindJSON                      // json, jsonb
	KindXML                       // xml
	KindBytea                     // bytea: \x… hex (or escape format, per bytea_output)
)

// KindOf is the kind of a column of type oid.
func KindOf(oid uint32) ColumnKind {
	switch oid {
	case oidInt2, oidInt4, oidInt8, oidFloat4, oidFloat8, oidOID, oidXID, oidXID8, oidCID:
		return KindNumber
	case oidNumeric, oidMoney:
		return KindDecimal
	case oidBool:
		return KindBool
	case oidJSON, oidJSONB:
		return KindJSON
	case oidXML:
		return KindXML
	case oidBytea:
		return KindBytea
	}
	return KindText
}

// RightAligned reports whether k's cells align right: psql's set (its
// column_type_alignment), the numbers.
func (k ColumnKind) RightAligned() bool { return k == KindNumber || k == KindDecimal }

// ExportKind is k as gokit's export package types a column: numbers bare in
// JSON and exempt from formula neutralization, decimals as JSON strings so
// no digit is lost, json documents as values.
func (k ColumnKind) ExportKind() export.Kind {
	switch k {
	case KindNumber:
		return export.KindNumber
	case KindDecimal:
		return export.KindDecimal
	case KindBool:
		return export.KindBool
	case KindJSON:
		return export.KindJSON
	}
	return export.KindString
}

// Kinds is each column's kind, parallel to Columns.
func (rs ResultSet) Kinds() []ColumnKind {
	return kindsOf(rs.ColumnOIDs)
}

// kindsOf maps type OIDs to their kinds.
func kindsOf(oids []uint32) []ColumnKind {
	kinds := make([]ColumnKind, len(oids))
	for i, oid := range oids {
		kinds[i] = KindOf(oid)
	}
	return kinds
}

// ExportKinds is each column's export.Kind, parallel to Columns.
func ExportKinds(oids []uint32) []export.Kind {
	kinds := make([]export.Kind, len(oids))
	for i, oid := range oids {
		kinds[i] = KindOf(oid).ExportKind()
	}
	return kinds
}
