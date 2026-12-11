package tui

import (
	"math"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/color"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/dashboard"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// panelRefreshRect is the title bar's refresh button on a monitor panel at
// r, zero when hidden (nothing collected yet to refresh).
func panelRefreshRect(r core.Rect, visible bool) core.Rect {
	if !visible || r.H <= 0 {
		return core.Rect{}
	}
	return layout.TitleBarRightRect(r, refreshButtonLabel)
}

// drawPanelTitle draws a monitor panel's title bar: the server and refresh
// time (dashboard.DrawMonitorHeader) in the title's colours, and the refresh
// button, dimmed while disabled.
func drawPanelTitle(s tcell.Screen, r core.Rect, h dashboard.Header, active, refresh, disabled bool) {
	right := ""
	if refresh {
		right = refreshButtonLabel
	}
	button := layout.DrawTitleBar(s, r, "", active, right)
	titleStyle := theme.StyleTitleInactive()
	if active {
		titleStyle = theme.StyleTitleActive()
	}
	headerRect := r
	if !button.IsZero() {
		headerRect.W = button.X - r.X
	}
	dashboard.DrawMonitorHeader(s, headerRect, h, titleStyle)
	if !button.IsZero() {
		core.DrawText(s, button.X, button.Y, panelRefreshStyle(titleStyle).Dim(disabled), right)
	}
}

// panelRefreshStyle tints the title's background for the refresh button,
// lighter or darker, whichever stands out more while its text stays
// readable.
func panelRefreshStyle(title tcell.Style) tcell.Style {
	r, g, b := title.GetBackground().RGB()
	foreground := title.GetForeground()
	fr, _, _ := foreground.RGB()
	if r < 0 || fr < 0 {
		return title.Bold(true)
	}
	bg := title.GetBackground()
	floor := min(4.5, panelTitleContrast(bg, foreground))
	bestChange := int32(0)
	// Prefer the more visible tint that keeps the title's text readable.
	for _, target := range []int32{0, 255} {
		nr, ng, nb := (3*r+target)/4, (3*g+target)/4, (3*b+target)/4
		candidate := color.NewRGBColor(nr, ng, nb)
		if panelTitleContrast(candidate, foreground) < floor {
			continue
		}
		change := max(nr-r, r-nr, ng-g, g-ng, nb-b, b-nb)
		if change > bestChange {
			bg, bestChange = candidate, change
		}
	}
	return theme.On(bg, foreground).Bold(true)
}

// panelTitleContrast is the WCAG contrast ratio of bg and fg.
func panelTitleContrast(bg, fg color.Color) float64 {
	luminance := func(c color.Color) float64 {
		r, g, b := c.RGB()
		linear := func(v int32) float64 {
			x := float64(v) / 255
			if x <= 0.04045 {
				return x / 12.92
			}
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
	}
	a, b := luminance(bg), luminance(fg)
	return (max(a, b) + 0.05) / (min(a, b) + 0.05)
}

// connectionHeader names the watched server for a monitor's header: its
// profile, else the host[:port] Object Explorer's root shows, and its
// release.
func connectionHeader(app *App, sc *dbconn.ServerConn) dashboard.Header {
	if sc == nil {
		return dashboard.Header{}
	}
	h := dashboard.Header{Instance: sc.Address()}
	if sc.Server != nil {
		h.Version = sc.Server.Version().String()
	}
	if profile := app.profileOf(sc.Opts); profile != "" {
		h.Instance = profile
	}
	return h
}
