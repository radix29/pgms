package tui

import (
	"strconv"
	"testing"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/theme"
)

// internal/config can't import tuikit, so it carries its own copy of the
// indent-width default and ceiling. This package imports both and is where
// they are held together.
func TestIndentWidthConstantsAgree(t *testing.T) {
	if config.DefaultIndentWidth != editor.DefaultIndentWidth {
		t.Errorf("config.DefaultIndentWidth = %d, editor.DefaultIndentWidth = %d — they must agree",
			config.DefaultIndentWidth, editor.DefaultIndentWidth)
	}
	if config.MaxIndentWidth != editor.MaxIndentWidth {
		t.Errorf("config.MaxIndentWidth = %d, editor.MaxIndentWidth = %d — they must agree",
			config.MaxIndentWidth, editor.MaxIndentWidth)
	}
}

// OK switches the palette at once, for each theme in the list's order.
func TestOptionsApplySwitchesColorTheme(t *testing.T) {
	saved := *theme.Active()
	defer theme.SetPalette(saved)
	scratchConfigHome(t)

	a := newTestApp()
	a.cfg.Theme = config.ThemeLight
	d := NewOptionsDialog(a)
	d.Show()
	if got := d.ddTheme.Selected(); got != 1 {
		t.Fatalf("Show() selected theme %d, want 1 (Light)", got)
	}
	for i, tc := range []struct {
		theme config.ColorTheme
		bg    theme.Palette
	}{{config.ThemeDark, theme.Default}, {config.ThemeLight, theme.Light}, {config.ThemeMC, theme.MC}, {config.ThemeMCRetro, theme.MCRetro}} {
		d.ddTheme.SetSelected(i)
		d.apply()
		if a.cfg.Theme != tc.theme || theme.Active().Background != tc.bg.Background {
			t.Errorf("apply(%d): Theme = %v, Background = %v", i, a.cfg.Theme, theme.Active().Background)
		}
	}
}

// OK reads every field back into the config, a value out of range or not a
// number falling back to its default, and the indent reaches new editors.
func TestOptionsApplyReadsEveryField(t *testing.T) {
	defer editor.SetDefaultIndentWidth(config.DefaultIndentWidth)
	scratchConfigHome(t)

	a := newTestApp()
	a.cfg.MaxCellLength, a.cfg.MaxTextColumnLength, a.cfg.IndentWidth = 10, 100, 2
	d := NewOptionsDialog(a)
	d.Show()
	if got := d.fIndentWidth.Value(); got != "2" {
		t.Fatalf("Show() indent = %q, want the config's 2", got)
	}
	d.rbIconStyle.SetSelected(2)
	d.fMaxCellLen.SetValue("40")
	d.fMaxTextLen.SetValue("x")
	d.fIndentWidth.SetValue("7")
	d.fMaxFetchRows.SetValue("500")
	d.cbIntelliSense.SetChecked(false)
	d.cbNeutralize.SetChecked(false)
	d.apply()

	c := a.cfg
	if c.IconStyle != config.IconStylePortable || c.MaxCellLength != 40 ||
		c.MaxTextColumnLength != config.DefaultMaxTextColumnLength || c.IndentWidth != 7 ||
		c.MaxFetchRows != 500 || !c.IntelliSenseDisabled || !c.ExportKeepFormulas {
		t.Errorf("config after OK = %+v", *c)
	}
	if got := editor.NewEditor(nil).IndentWidth(); got != 7 {
		t.Errorf("a new editor's indent = %d, want 7", got)
	}
	d.fIndentWidth.SetValue(strconv.Itoa(config.MaxIndentWidth + 1))
	d.apply()
	if c.IndentWidth != config.DefaultIndentWidth {
		t.Errorf("indent %d out of range gave %d, want the default", config.MaxIndentWidth+1, c.IndentWidth)
	}
	waitForSaves(t, a)
	if disk := config.Load(); disk.MaxFetchRows != 500 {
		t.Errorf("MaxFetchRows on disk = %d, want 500", disk.MaxFetchRows)
	}
}
