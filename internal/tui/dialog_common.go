package tui

import (
	"github.com/radix29/tuikit/core"
)

// dialog_common.go holds the pgms-specific behaviours shared by the
// hand-rolled dialogs — the ones that lay out widgets directly and drive focus
// with a flat slice (dialogs.FieldRing), rather than delegating to
// propsheet.Form's rows: Options now, Connect (P7.5) and the rest as they
// land. The generic operations over that focus ring are tuikit's, in
// dialogs/focus_ring.go and dialogs/field_ring.go.

// focusable is a dialog's focus-ring entry: any tuikit control that takes
// keyboard focus. Ask a ring entry for more through core's other control
// interfaces (core.Enabler, core.KeyHandler), not a switch over widget types.
type focusable = core.Focusable
