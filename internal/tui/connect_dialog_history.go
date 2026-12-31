package tui

import (
	"net"
	"slices"
	"strconv"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/core"
)

// applyHistory fills the form from History row i. Choosing a saved row
// leaves New; the [NEW] row stays listed as it reads until the next Show or
// New, and choosing it again is New on an empty form, the name it was given
// still its own. The rows must not move here: this runs from the ListBox's
// OnSelect, and dropping a row under the pointer paired a double-click's
// second press with the next connection (gossms d6ec21d).
func (d *ConnectDialog) applyHistory(i int) {
	if i < 0 || i >= len(d.historyConns) {
		return
	}
	if d.newRow(i) {
		if !d.isNew {
			d.clearForm()
			d.isNew = true
		}
		return
	}
	conn := d.historyConns[i]
	d.PreFill(&conn)
}

// newRow reports whether History row i is the [NEW] row.
func (d *ConnectDialog) newRow(i int) bool { return d.newRowShown && i == 0 }

// syncHistorySelection moves the History highlight onto the row the form is
// showing, matched on the saved-connection key; in New, the [NEW] row. A
// form matching nothing saved leaves it.
func (d *ConnectDialog) syncHistorySelection() {
	if d.isNew {
		d.history.SetSelected(0)
		return
	}
	opts, _ := d.currentOptions()
	name := opts.GeneratedName()
	for i, c := range d.historyConns {
		if c.GeneratedName() == name {
			d.history.SetSelected(i)
			return
		}
	}
}

// deleteSelectedHistory removes the highlighted saved connection after a
// confirmation naming it: it carries the sealed password, which retyping
// does not recover. The confirmation is a nested dialog, leaving this one
// inert, so the selection cannot move under the callback.
func (d *ConnectDialog) deleteSelectedHistory() {
	i := d.history.Selected()
	if i < 0 || i >= len(d.historyConns) || d.newRow(i) || d.app == nil || d.app.cfg == nil {
		return
	}
	name := d.historyConns[i].GeneratedName()
	d.app.confirmDialog().ShowConfirmDefaultNo("Delete Connection",
		"Remove "+connectionLabel(d.historyConns[i], 0)+" from the saved connections? Any password saved with it is deleted too.",
		func(confirmed bool) {
			if !confirmed || !d.app.cfg.RemoveConnection(name) {
				return
			}
			d.refreshConnectionTitles()
			d.app.saveConfig(func(err error) {
				if err != nil {
					d.app.alertDialog().ShowAlert("Delete Connection",
						"Removed, but the configuration could not be saved: "+err.Error())
				}
			})
			d.reloadHistory()
			if d.savedCount() == 0 {
				// With [NEW] listed, the list is never empty: New afresh, not
				// back onto that row with the name it was given.
				if d.newRowShown {
					d.startNew()
				} else {
					d.resetForm()
				}
				return
			}
			// Onto the row that took the deleted one's place, so highlight and
			// form agree.
			next := min(i, len(d.historyConns)-1)
			d.history.SetSelected(next)
			d.applyHistory(next)
		})
}

// profileSelectedHistory opens the Profile dialog on the highlighted saved
// connection (config.Config.SetProfile). The highlight stays on the same
// entry, which reloadHistory may renumber. On the [NEW] row it names the
// connection being typed instead (profileNew).
func (d *ConnectDialog) profileSelectedHistory() {
	i := d.history.Selected()
	if i < 0 || i >= len(d.historyConns) || d.app == nil || d.app.cfg == nil {
		return
	}
	if d.newRow(i) {
		d.applyHistory(i) // New, if a saved row had left it
		// What Connect would dial: a Connection String typed and not yet
		// applied names the server, not the fields under it.
		if !d.applyConnStr() {
			d.app.alertDialog().ShowAlert("Connection Profile", "The connection string does not parse: "+d.connStrErr)
			return
		}
		if d.noServerTyped() {
			// The string parsed but names no server: nothing to name yet.
			d.app.setStatus("Profile...: type a host or service to name first")
			d.focusWidget(d.fHost)
			return
		}
		d.profileNew()
		return
	}
	conn := d.historyConns[i]
	key := conn.GeneratedName()
	d.app.profileDialog().ShowProfile(conn, func(name string, allow config.AllowClass) error {
		if err := d.app.cfg.SetProfile(key, name, allow); err != nil {
			return err
		}
		d.app.saveConfig(func(err error) {
			if err != nil {
				d.app.alertDialog().ShowAlert("Connection Profile",
					"Named, but the configuration could not be saved: "+err.Error())
			}
		})
		d.reloadHistory()
		d.refreshConnectionTitles()
		for j, c := range d.historyConns {
			// [NEW]'s zero Connection keys like a bare saved one.
			if !d.newRow(j) && c.GeneratedName() == key {
				d.history.SetSelected(j)
				break
			}
		}
		return nil
	})
}

// profileNew is Profile... on the [NEW] row: the name and ceiling are kept
// for the connection the form makes, and saved with it once it succeeds. Only
// a name no saved connection has is taken, as SetProfile would refuse.
func (d *ConnectDialog) profileNew() {
	conn, _ := d.currentOptions()
	key := ""
	if !d.noServerTyped() {
		key = conn.GeneratedName() // as Connect checks it
	}
	conn.Profile, conn.MaxAllow = d.newProfile, d.newAllow
	d.app.profileDialog().ShowProfile(conn, func(name string, allow config.AllowClass) error {
		if name == "" {
			allow = ""
		} else if err := d.newProfileClash(name, key); err != nil {
			return err
		}
		d.newProfile, d.newAllow = name, allow
		d.historyItems[0] = d.newRowLabel()
		d.history.SetItems(d.historyItems)
		return nil
	})
}

// refreshConnectionTitles repaints what names a connection by its profile: the
// Object Explorer roots and the shown Details caption, without reloading either
// (gossms 4cbf700).
func (d *ConnectDialog) refreshConnectionTitles() {
	d.app.explorer.rebuild()
	if db := d.app.detailBrowser; db != nil {
		db.Retitle(d.app, db.currentNode)
	}
}

// reloadHistory refills the History pane from the saved connections, most
// recent first, after the [NEW] row while it is shown. For a query window's own
// connection the Entra ones are left out: it cannot sign in to one.
func (d *ConnectDialog) reloadHistory() {
	d.historyConns = nil
	if d.app != nil && d.app.cfg != nil {
		d.historyConns = d.app.cfg.MatchByHost("")
		if d.target != nil {
			d.historyConns = slices.DeleteFunc(d.historyConns, func(c config.Connection) bool {
				return !c.AuthMethod.Ordinary()
			})
		}
	}
	d.historyItems = slicex.Map(d.historyConns, matchLabel)
	if d.newRowShown {
		d.historyConns = append([]config.Connection{{}}, d.historyConns...)
		d.historyItems = append([]string{d.newRowLabel()}, d.historyItems...)
	}
	d.history.SetItems(d.historyItems)
}

// newRowLabel is the [NEW] row's label: "[NEW]", or once Profile... named it
// "[name]" alone, as a saved row leads; then, once an attempt has failed, that
// connection follows as a saved row would read it. Not the form as typed: the
// row would change on every keystroke.
func (d *ConnectDialog) newRowLabel() string {
	conn := d.newTried
	conn.Profile = d.newProfile
	if conn.Host == "" && conn.Service == "" {
		if conn.Profile != "" {
			return "[" + core.Truncate(conn.Profile, matchProfileWidth) + "]"
		}
		return "[NEW]"
	}
	lead := "[NEW] "
	if conn.Profile != "" {
		lead = ""
	}
	if label := labelAfter(lead, conn, historyLabelWidth); lead == "" || core.DisplayWidth(label) <= historyLabelWidth {
		return label
	}
	// What a saved row fits whole: a shorter lead, not the user cut.
	return labelAfter("+ ", conn, historyLabelWidth)
}

// newAttemptFailed names the [NEW] row after the attempt that just failed.
func (d *ConnectDialog) newAttemptFailed(opts config.Connection) {
	if !d.isNew || !d.newRowShown || len(d.historyItems) == 0 {
		return
	}
	d.newTried = opts
	d.historyItems[0] = d.newRowLabel()
	d.history.SetItems(d.historyItems)
}

// savedCount is how many saved connections History lists, the [NEW] row not
// one of them.
func (d *ConnectDialog) savedCount() int {
	if d.newRowShown {
		return len(d.historyConns) - 1
	}
	return len(d.historyConns)
}

// History row label budget: the ListBox's selection marker ("▸ ") and, once
// the list overflows, its scrollbar column are reserved, or the end of the
// label — the user, what tells two entries for one host apart — is cut.
const (
	historyMarkerWidth    = 2
	historyScrollbarWidth = 1
	historyLabelWidth     = connectHistoryPane - historyMarkerWidth - historyScrollbarWidth
)

// Floors a long host or database is clipped no shorter than (ellipsis
// included), and the budget for a profile name.
const (
	matchHostFloor     = 6
	matchDatabaseFloor = 6
	matchProfileWidth  = 10
	matchBastionFloor  = 4
)

// matchViaText leads a row's SSH bastion with how it signs in, a password's
// being plain "via": two entries for one bastion can differ in that alone.
func matchViaText(a config.SSHAuth) string {
	switch a {
	case config.SSHAuthKey:
		return " key@"
	case config.SSHAuthAgent:
		return " agent@"
	}
	return " via "
}

// matchAuthText is a History row's word for a sign-in other than PostgreSQL's
// own: two entries for one server and role can differ in that alone.
func matchAuthText(m config.AuthMethod) string {
	switch m {
	case config.AuthPassword:
		return ""
	case config.AuthEntraMFA:
		return " (Entra)"
	case config.AuthEntraDeviceCode:
		return " (Entra code)"
	case config.AuthAWSIAM:
		return " (AWS)"
	case config.AuthGoogleIAM:
		return " (Google)"
	}
	return " (" + m.Tag() + ")"
}

// clipBastion fits an SSH host to width columns: a name keeps its head, an
// IP address its tail, which is what differs between two of them.
func clipBastion(host string, width int) string {
	if net.ParseIP(host) != nil && len(host) > width {
		return "\u2026" + host[len(host)-width+1:]
	}
	return core.Truncate(host, width)
}

// matchLabel is a saved connection's History row: "host:port/database
// user", a service connection's "service pg18" form when it names no host,
// fitted to historyLabelWidth. The port and user are never clipped; a long
// database gives up room first, down to matchDatabaseFloor, then the host,
// down to matchHostFloor. A named connection leads with its profile name in
// brackets. A cloud sign-in follows the user (matchAuthText). An SSH connection ends in " via bastion" (matchViaText), which
// gives up room before the floors do. Display only: the stored Name stays whole.
func matchLabel(c config.Connection) string {
	return connectionLabel(c, historyLabelWidth)
}

// connectionLabel is matchLabel fitted to width columns; width 0 is whole,
// for a message naming the connection, its SSH bastion included.
func connectionLabel(c config.Connection, width int) string { return labelAfter("", c, width) }

// labelAfter is connectionLabel led by lead, which the host and database give
// room to (the [NEW] row's "[NEW] ").
func labelAfter(lead string, c config.Connection, width int) string {
	prefix := lead
	if c.Profile != "" {
		prefix += "[" + core.Truncate(c.Profile, matchProfileWidth) + "] "
	}
	host := c.Host
	if host == "" && c.Service != "" {
		host = "service " + c.Service
	}
	port := ""
	if c.Port != 0 && c.Port != config.DefaultPort {
		port = ":" + strconv.Itoa(c.Port)
	}
	db := c.Database
	user := ""
	if c.User != "" {
		user = " " + c.User
	}
	if tag := c.AuthMethod.Tag(); width <= 0 && tag != "" {
		user += " (" + tag + ")"
	} else if width > 0 {
		user += matchAuthText(c.AuthMethod)
	}
	if width <= 0 && c.UsesSSH() {
		// What tells it from a direct entry to the same address.
		user += " via " + c.SSH.Endpoint()
	}
	if width > 0 && c.UsesSSH() {
		// After the user, in the room the host's and database's floors leave.
		// A named entry with none goes without: its name tells it apart.
		via := matchViaText(c.SSH.Auth)
		room := width - core.DisplayWidth(prefix+port+user+via) -
			min(core.DisplayWidth(host), matchHostFloor)
		if db != "" {
			room -= 1 + min(core.DisplayWidth(db), matchDatabaseFloor)
		}
		if room >= matchBastionFloor || c.Profile == "" {
			user += via + clipBastion(c.SSH.Host, max(room, matchBastionFloor))
		}
	}
	join := func(h, d string) string {
		s := prefix + h + port
		if d != "" {
			s += "/" + d
		}
		return s + user
	}
	if width <= 0 || core.DisplayWidth(join(host, db)) <= width {
		return join(host, db)
	}
	fixed := core.DisplayWidth(join("", ""))
	if db != "" {
		fixed++ // the "/"
	}
	avail := width - fixed
	hw, dw := core.DisplayWidth(host), core.DisplayWidth(db)
	dw = min(dw, max(matchDatabaseFloor, avail-hw))
	hw = min(hw, max(matchHostFloor, avail-dw))
	// The floors are preferences: past them the database, then the host,
	// gives up more rather than the user being cut off the end.
	if over := hw + dw - avail; over > 0 {
		cut := min(over, max(0, dw-1))
		dw -= cut
		hw = max(1, hw-(over-cut))
	}
	return join(core.Truncate(host, hw), core.Truncate(db, dw))
}
