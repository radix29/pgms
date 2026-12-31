package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/tui/dashboard"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/core"
)

// A dashboard tab (History, Sample, Waits) is a charts.ChartCanvas hosted directly as
// a page of the panel's TabGroup, and Waits' over its two grids (gossms ae1060d; its amCanvasPage wrapper is
// there for Fabric's controls row). The canvas owns the render cache, plot
// hits, viewport, scrollbars, keys, wheel and drag; this file supplies its
// size, inputs, renderer and what a click and a pan mean.

// The rows of a renderer's own header, which the panel does not show: the
// identity row lives above the tabs, so that header lands above the canvas.
const (
	historyHeaderCut = 1
	sampleHeaderCut  = 2
	waitsHeaderCut   = 1
)

// canvas is the active tab's chart canvas.
func (am *ActivityMonitor) canvas() *charts.ChartCanvas[amCanvasKey] { return am.canvasFor(am.tab) }

// canvasFor is tab's chart canvas, bound on first use.
func (am *ActivityMonitor) canvasFor(tab amTab) *charts.ChartCanvas[amCanvasKey] {
	c := &am.canvases[tab]
	if c.Size != nil {
		return c
	}
	c.Size = func(view core.Rect) (int, int) { return am.canvasSizeFor(tab, view) }
	c.RenderKey = func() amCanvasKey {
		return amCanvasKey{tab: tab, gen: am.viewGen, header: am.header(), interval: am.feed().rate()}
	}
	c.DrawChart = am.drawDashboard
	c.ScrollStep = hScrollStep
	vp := c.Viewport()
	vp.FrameRight, vp.FrameBottom = true, true
	// A pinned readout would cover what the user scrolled to.
	c.OnPan = func() { am.tooltip = nil }
	// A showing tooltip is dismissed by the next click, which does nothing
	// else, so one click never closes one box and opens another.
	c.OnClick = func(x, y int) {
		if am.tooltip != nil {
			am.tooltip = nil
		} else {
			am.tooltip = am.pinTooltip(x, y)
		}
	}
	c.Readout = func(s tcell.Screen, b *core.Buffer, _ bool) {
		am.refreshTooltip()
		am.drawTooltip(s, b)
	}
	return c
}

// drawDashboard renders key's dashboard into r. Everything it reads must be in
// amCanvasKey (the views are, through gen), or the panel shows a stale one.
func (am *ActivityMonitor) drawDashboard(s tcell.Screen, r core.Rect, key amCanvasKey) []charts.PlotHit {
	if key.tab == amTabSample {
		r.Y -= sampleHeaderCut
		r.H += sampleHeaderCut
		v := am.sample
		v.Header = key.header
		return dashboard.DrawSample(s, r, v)
	}
	if key.tab == amTabWaits {
		r.Y -= waitsHeaderCut
		r.H += waitsHeaderCut
		v := am.waits
		v.Header, v.Interval = key.header, key.interval
		return dashboard.DrawWaits(s, r, v)
	}
	r.Y -= historyHeaderCut
	r.H += historyHeaderCut
	v := am.history
	v.Header, v.Interval = key.header, key.interval
	return dashboard.DrawHistory(s, r, v)
}
