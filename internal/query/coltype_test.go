package query

import (
	"testing"

	"github.com/radix29/gokit/export"
)

// The OIDs a lab cluster reports (pg15, pg18) map to their kinds; a domain
// arrives as its base type, a user type as text.
func TestKindOf(t *testing.T) {
	for oid, want := range map[uint32]ColumnKind{
		23: KindNumber, 20: KindNumber, 21: KindNumber, 700: KindNumber, 701: KindNumber, 26: KindNumber, 5069: KindNumber, 6437: KindNumber,
		1700: KindDecimal, 790: KindDecimal, 16: KindBool, 114: KindJSON, 3802: KindJSON, 142: KindXML, 17: KindBytea,
		25: KindText, 1184: KindText, 1007: KindText, 3904: KindText, 2950: KindText, 869: KindText, 600: KindText, 455578: KindText,
	} {
		if got := KindOf(oid); got != want {
			t.Errorf("KindOf(%d) = %d, want %d", oid, got, want)
		}
	}
	if !KindDecimal.RightAligned() || KindBool.RightAligned() || KindText.RightAligned() {
		t.Error("RightAligned wrong")
	}
	got := ExportKinds([]uint32{23, 1700, 16, 3802, 25, 17})
	want := []export.Kind{export.KindNumber, export.KindDecimal, export.KindBool, export.KindJSON, export.KindString, export.KindString}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("ExportKinds[%d] = %d, want %d", i, got[i], want[i])
		}
	}
}
