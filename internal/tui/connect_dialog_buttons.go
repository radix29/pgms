package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/widgets"
)

// setButtons installs the button row: stable action IDs with their live
// gates; tuikit owns selection, arrows, geometry and activation. Cancel is
// never gated — it is the only way out of an attempt. Connect needs no
// field: libpq's defaults (the local socket, the operating-system user) are
// a connection, as a bare psql is.
func (d *ConnectDialog) setButtons() {
	historyEnabled := func() bool { return !d.connecting && d.history.Selected() >= 0 }
	idle := func() bool { return !d.connecting }
	group := widgets.NewButtonGroup([]widgets.ButtonAction{
		{ID: connectBtnDelete, Label: "Delete", Enabled: func() bool { return historyEnabled() && !d.newRow(d.history.Selected()) },
			Run: d.deleteSelectedHistory},
		// On [NEW], once there is a server to name: the connection it saves,
		// typed in the fields or in the Connection String, applied on the click.
		{ID: connectBtnProfile, Label: "Profile...", Run: d.profileSelectedHistory, Enabled: func() bool {
			return historyEnabled() && !(d.newRow(d.history.Selected()) && d.noServerTyped() && !d.connStrEdited())
		}},
		{ID: connectBtnNew, Label: "New", Enabled: idle, Run: d.startNew},
		{ID: connectBtnConnect, Label: "Connect", Enabled: idle, Run: d.connectFromForm},
		{ID: connectBtnCancel, Label: "Cancel", Run: d.Hide},
	})
	options := dialogs.ModalButtonOptions(connectBtnConnect, d.Hide, d.moveFocus)
	options.Alignment, options.LeftCount = widgets.ButtonAlignSplit, 2
	group.SetOptions(options)
	d.SetButtonGroup(group)
}

// connectFromForm is Connect: text typed into the Connection String tab is
// what to connect to, and a bad port is refused before anything is dialled.
func (d *ConnectDialog) connectFromForm() {
	if !d.applyConnStr() {
		d.app.alertDialog().ShowAlert("Connect", "The connection string does not parse: "+d.connStrErr)
		return
	}
	opts, err := d.connectOptions()
	if err != nil {
		d.app.alertDialog().ShowAlert("Connect", "Cannot connect: "+err.Error())
		return
	}
	if opts, err = d.checkNewProfile(opts); err != nil {
		d.app.alertDialog().ShowAlert("Connect", err.Error())
		return
	}
	d.startConnect(opts)
}

// checkNewProfile vets the name New gave opts before it is dialled: refused
// on a clash, and dropped when the connection is already saved under it, so
// its saved ceiling stands (AddOrUpdate keeps it), not the one New was given.
func (d *ConnectDialog) checkNewProfile(opts config.Connection) (config.Connection, error) {
	if !d.isNew || opts.Profile == "" {
		return opts, nil
	}
	key := opts.GeneratedName()
	if err := d.newProfileClash(opts.Profile, key); err != nil {
		return opts, err
	}
	if slices.ContainsFunc(d.app.cfg.Connections, func(e config.Connection) bool {
		return e.Profile != "" && (e.Name == key || e.GeneratedName() == key)
	}) {
		opts.Profile, opts.MaxAllow = "", ""
	}
	return opts, nil
}

// noServerTyped reports a form naming no server, neither a host nor a
// service: Profile... on [NEW] waits for one, so no nameless connection is
// ever shown.
func (d *ConnectDialog) noServerTyped() bool {
	return strings.TrimSpace(d.fHost.Value()) == "" && d.service() == ""
}

// newProfileClash refuses the name Profile... gave a new connection when a
// saved one has it, or when the connection (key, "" while not yet known) is
// already saved under another name: saving would rename that profile, the
// overwrite New is there to avoid.
func (d *ConnectDialog) newProfileClash(name, key string) error {
	for _, e := range d.app.cfg.Connections {
		saved := key != "" && (e.Name == key || e.GeneratedName() == key)
		switch {
		case e.Profile == "":
		case strings.EqualFold(e.Profile, name) && !saved:
			return fmt.Errorf("the profile name %q is already used by %s", e.Profile, connectionLabel(e, 0))
		case saved && !strings.EqualFold(e.Profile, name):
			return fmt.Errorf("%s is already saved as the profile %q: choose that row to use it",
				connectionLabel(e, 0), e.Profile)
		}
	}
	return nil
}

// connectOptions is what Connect dials and, on success, saves: the form, plus
// in New the profile name Profile... gave it (AddOrUpdate keeps it). Not for a form
// naming no server (Profile... is disabled there too): libpq's defaults would
// take a name given to another connection the row once held.
func (d *ConnectDialog) connectOptions() (config.Connection, error) {
	opts, err := d.currentOptions()
	if err == nil && d.isNew && d.newProfile != "" && !d.noServerTyped() {
		opts.Profile, opts.MaxAllow = d.newProfile, d.newAllow
	}
	return opts, err
}
