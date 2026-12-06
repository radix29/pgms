package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/gate"
	"github.com/radix29/tuikit/propsheet"
)

// new_role_dialog.go is New Role (P8.7b, the Roles, Login Roles and Group
// Roles folders), after gossms ffa8e8b6afc7 (new_login_dialog.go and
// new_role_dialog.go — PostgreSQL has one kind of role where SQL Server has
// logins and database roles): General (the attributes and password, as Role
// Properties has them), Member Of (IN ROLE), Members (ROLE and ADMIN), all one
// CREATE ROLE, then Comment. Needs CREATEROLE; each attribute and each role
// joined is the gate's (gate.RoleCreateRights, RoleAttributeRights,
// RoleGrantRights).

// nrolePrefetch is everything New Role reads before it opens.
type nrolePrefetch struct {
	roles    []*pgmo.Role
	existing nameSet
}

func fetchNewRolePrefetch(ctx context.Context, sc *db.ServerConn, _ fetchScope) (*nrolePrefetch, error) {
	roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	return &nrolePrefetch{roles: roles, existing: namesOf(roles, func(r *pgmo.Role) string { return r.Name })}, nil
}

// NewRoleDialog is the New Role dialog.
type NewRoleDialog struct {
	newObjectDialog[nrolePrefetch]

	// login starts Can log in ticked: opened from Login Roles. Set by show.
	login bool
}

// NewNewRoleDialog creates the dialog and wires its callbacks.
func NewNewRoleDialog(app *App) *NewRoleDialog {
	d := &NewRoleDialog{}
	d.init(app, newObjectConfig[nrolePrefetch]{
		title: "New Role",
		noun:  "Role",
		pages: []string{"General", "Member Of", "Members", "Comment"},
		fetch: fetchNewRolePrefetch,
		build: d.build,
		// LOGIN decides which folder lists it.
		refresh: func(sc *db.ServerConn) {
			app.explorer.ReloadFolders(sc, folderOf("", NodeLoginRoles, NodeGroupRoles))
		},
	})
	return d
}

// show opens the dialog; login starts Can log in ticked.
func (d *NewRoleDialog) show(sc *db.ServerConn, login bool) {
	d.login = login
	d.newObjectDialog.show(sc, "")
}

// The Members grid's toggles, as OnToggle and Values index them.
const (
	nroleGranted = iota
	nroleAdmin
)

func (d *NewRoleDialog) build(pf *nrolePrefetch) {
	sc := d.sc
	v := sc.Server.Version()
	name := newNameRow("Name")

	// Every row starts at what CREATE ROLE gives a role it names nothing for
	// (NOLOGIN, INHERIT, no limit, no expiry): attributes() writes the rows
	// changed from there.
	var r roleRows
	r.login = propsheet.Check("Can log in", false)
	r.superuser = propsheet.Check("Superuser", false)
	r.createDB = propsheet.Check("Create databases", false)
	r.createRole = propsheet.Check("Create roles", false)
	r.inherit = propsheet.Check("Inherit", true)
	r.replication = propsheet.Check("Replication", false)
	r.bypassRLS = propsheet.Check("Bypass row-level security", false)
	r.connLimit = propsheet.Int("Connection limit", -1, -1, math.MaxInt32, "(-1: no limit)")
	r.validUntil = propsheet.Text("Password expires", "", 28)
	r.validUntil.SetValidate(func(v string) error {
		_, err := parseValidUntil(v)
		return err
	})
	r.password = propsheet.Password("Password", 28)
	r.confirm = propsheet.Password("Confirm password", 28)
	r.password.SetValidate(func(string) error { return r.passwordError() })
	r.confirm.SetValidate(func(string) error { return r.passwordError() })
	if d.login {
		r.login.Edit(true)
	}
	// A role not yet existing: Target names none, so RoleAlter is CREATEROLE
	// alone, as CREATE ROLE asks.
	r.gate(gate.FactsOf(sc), gate.Target{}, v)

	grantNote := "Only a superuser grants Superuser, Replication and Bypass row-level security."
	if v >= pgmo.PostgreSQL16 {
		grantNote = "Only a superuser grants Superuser; Create databases, Replication and Bypass row-level security only a role holding them itself."
	}
	d.forms[0] = propsheet.NewForm(
		propsheet.Section("Role"),
		name,
		propsheet.Note(newNameNote+" A name starting pg_ is reserved."),
		propsheet.Section("Attributes"),
		r.login,
		r.superuser,
		r.createDB,
		r.createRole,
		r.inherit,
		r.replication,
		r.bypassRLS,
		r.connLimit,
		propsheet.Note(grantNote),
		propsheet.Section("Password"),
		r.password,
		r.confirm,
		r.validUntil,
		propsheet.Note("Leave the password blank for none; it is sent as a SCRAM-SHA-256 verifier, never in clear. "+
			"Password expires: blank for never, a date and time (local unless an offset is typed), or -infinity."),
	)

	// Member Of offers every role but pg_database_owner, which the server lets
	// nobody join; Members every role but the predefined ones, which are never
	// members.
	var memberOf, members []*pgmo.Role
	for _, role := range pf.roles {
		if !role.IsDatabaseOwnerRole() {
			memberOf = append(memberOf, role)
		}
		if !role.IsPredefined() {
			members = append(members, role)
		}
	}
	memberOfGrid := nroleGrid([]string{"Role", "Member"}, memberOf)
	membersGrid := nroleGrid([]string{"Member", "Granted", "Admin"}, members)
	// Admin is a grant WITH ADMIN OPTION: ticking it grants, and revoking takes
	// the option with it.
	busy := false
	membersGrid.OnToggle = func(row, col int, on bool) {
		if busy {
			return
		}
		busy = true
		defer func() { busy = false }()
		vals := membersGrid.Values()[row]
		switch {
		case col == nroleAdmin && on && !vals[nroleGranted]:
			membersGrid.Toggle(row, nroleGranted)
		case col == nroleGranted && !on && vals[nroleAdmin]:
			membersGrid.Toggle(row, nroleAdmin)
		}
	}
	d.forms[1] = propsheet.NewForm(
		propsheet.Section("Member Of"),
		memberOfGrid,
		propsheet.Note("Member marks the roles the new role joins (IN ROLE): it holds their privileges. "+
			nroleGrantNote(v)),
	)
	d.forms[2] = propsheet.NewForm(
		propsheet.Section("Members"),
		membersGrid,
		propsheet.Note("Granted marks the roles that join the new role (ROLE): they hold its privileges. "+
			"Admin: the member may grant the role to others and revoke it (ADMIN)."),
	)

	var req pgmo.CreateRoleRequest
	d.objectName = func() string { return pgsql.QuoteIdent(typedName(name)) }
	d.preflight = func() error {
		n := typedName(name)
		if err := checkNewName("role", n, pf.existing.has, ""); err != nil {
			return err
		}
		if strings.HasPrefix(n, "pg_") {
			return errors.New("a role name starting pg_ is reserved")
		}
		if err := r.passwordError(); err != nil {
			return err
		}
		req = pgmo.CreateRoleRequest{Name: n, RoleAttributes: r.attributes(), Password: r.password.Value()}
		f := gate.FactsOf(sc)
		var refused []string
		for i, vals := range memberOfGrid.Values() {
			if role := memberOf[i]; vals[0] {
				if !gate.RightsAllow(f, gate.RoleTarget(role), gate.RoleGrantRights()...) {
					refused = append(refused, pgsql.QuoteIdent(role.Name))
				}
				req.InRole = append(req.InRole, role.Name)
			}
		}
		if len(refused) > 0 {
			return fmt.Errorf("joining %s needs %s", strings.Join(refused, ", "), nroleGrantNeed(v))
		}
		for i, vals := range membersGrid.Values() {
			switch role := members[i].Name; {
			case vals[nroleAdmin]:
				req.AdminMembers = append(req.AdminMembers, role)
			case vals[nroleGranted]:
				req.Members = append(req.Members, role)
			}
		}
		return nil
	}
	d.applyFns[0] = func(ctx context.Context) error {
		_, err := sc.Server.CreateRole(ctx, req)
		return err
	}
	d.forms[3], d.applyFns[3] = newCommentForm(func(ctx context.Context, text string) error {
		return sc.Server.RoleRef(req.Name).SetComment(ctx, text)
	})
}

// nroleGrid is a Member Of or Members grid over rows: the role's name, then
// the toggle columns, all unticked.
func nroleGrid(columns []string, rows []*pgmo.Role) *propsheet.ToggleGridRow {
	toggles := make([]int, len(columns)-1)
	for i := range toggles {
		toggles[i] = i + 1
	}
	grid := propsheet.NewToggleGrid(columns, toggles, 14)
	text := make([][]string, len(rows))
	values := make([][]bool, len(rows))
	for i, r := range rows {
		text[i] = []string{r.Name}
		values[i] = make([]bool, len(toggles))
	}
	grid.SetRows(text, values)
	return grid
}

// nroleGrantNeed is what joining a role takes, by version: ADMIN OPTION on
// it from 16, CREATEROLE (which the dialog already needs) before; a superuser
// role a superuser's alone.
func nroleGrantNeed(v pgmo.ServerVersion) string {
	if v >= pgmo.PostgreSQL16 {
		return "ADMIN OPTION on each (a superuser role: SUPERUSER)"
	}
	return "SUPERUSER for a superuser role"
}

// nroleGrantNote is the Member Of page's note on what joining takes.
func nroleGrantNote(v pgmo.ServerVersion) string {
	if v >= pgmo.PostgreSQL16 {
		return "Joining a role takes ADMIN OPTION on it; the grant's Inherit follows the new role's Inherit, and it may SET ROLE to it."
	}
	return "Joining a superuser role takes a superuser."
}

// showNewRoleDialog is the role folders' New Role...: from Login Roles the
// role starts able to log in.
func (a *App) showNewRoleDialog(node *explorerNode) {
	sc := resolveConn(node)
	if !a.requireConn(sc) {
		return
	}
	a.newRoleDialog().show(sc, node.data.Type == NodeLoginRoles)
}
