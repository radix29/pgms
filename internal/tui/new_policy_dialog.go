package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// new_policy_dialog.go is New Policy (P8.7c, a table's Policies folder):
// General (name, permissive or restrictive, the command, the roles, USING
// and WITH CHECK) — one CREATE POLICY — then Comment. It needs ownership of
// the table (the menu's gate). A policy applies only while the table's row
// level security is on, which the page says and Table Properties changes.

// npolPrefetch is everything New Policy reads.
type npolPrefetch struct {
	rel   relationRead
	roles []*pgmo.Role
}

func fetchNewPolicyPrefetch(ctx context.Context, sc *db.ServerConn, at fetchScope) (*npolPrefetch, error) {
	rel, err := readRelation(ctx, sc, at.database, at.relationType, at.relation, relationParts{policies: true})
	if err != nil {
		return nil, err
	}
	roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	return &npolPrefetch{rel: rel, roles: roles}, nil
}

// NewPolicyDialog is the New Policy dialog.
type NewPolicyDialog struct {
	relFolderDialog[npolPrefetch]
}

// NewNewPolicyDialog creates the dialog and wires its callbacks.
func NewNewPolicyDialog(app *App) *NewPolicyDialog {
	d := &NewPolicyDialog{}
	d.initOnRelation(app, newObjectConfig[npolPrefetch]{
		title: "New Policy",
		noun:  "Policy",
		pages: []string{"General", "Comment"},
		fetch: fetchNewPolicyPrefetch,
		build: d.build,
	})
	return d
}

var (
	policyCommandItems = []string{"ALL", "SELECT", "INSERT", "UPDATE", "DELETE"}
	policyCommands     = []pgmo.PolicyCommand{"", pgmo.PolicySelect, pgmo.PolicyInsert, pgmo.PolicyUpdate, pgmo.PolicyDelete}
)

// policyRoles reads the Roles row: role names typed as SQL writes them,
// comma-separated, PUBLIC for every role; nil (blank) is PUBLIC. A name no
// role has is refused.
func policyRoles(text string, roles []*pgmo.Role) ([]string, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	names, err := identifierList("Roles", text)
	if err != nil {
		return nil, err
	}
	known := namesOf(roles, func(r *pgmo.Role) string { return r.Name })
	out := make([]string, len(names))
	for i, n := range names {
		switch {
		case n == "public":
			out[i] = ""
		case !known.has(n):
			return nil, fmt.Errorf("there is no role %s (Roles)", pgsql.QuoteIdent(n))
		default:
			out[i] = n
		}
	}
	return out, nil
}

func (d *NewPolicyDialog) build(pf *npolPrefetch) {
	sc, dbName, schema, table := d.sc, d.dbName, d.schema, d.table
	name := newNameRow("Name")
	restrictive := propsheet.Radio("Type", []string{"Permissive", "Restrictive"}, 0)
	command := propsheet.Select("Command", policyCommandItems, 0)
	roles := propsheet.Text("Roles", "", 40)
	using := propsheet.Text("Using", "", 40)
	check := propsheet.Text("With check", "", 40)
	rls := "off: the policy is kept but applies once row level security is enabled (Table Properties)"
	if pf.rel.rowSec {
		rls = "on"
	}
	d.forms[0] = propsheet.NewForm(
		propsheet.Section("Policy"),
		name,
		d.relationRow(),
		propsheet.Static("Row level security", rls),
		propsheet.Note(newNameNote),
		propsheet.Section("Applies to"),
		restrictive,
		command,
		roles,
		propsheet.Note("A row passes when one permissive policy and every restrictive one allow it. Roles are names, "+
			"comma-separated; blank or PUBLIC is every role."),
		propsheet.Section("Expressions"),
		using,
		check,
		propsheet.Note("Using decides which existing rows are seen or affected, With check which new rows are allowed, "+
			"each a condition as SQL. INSERT takes With check alone; SELECT and DELETE Using alone."),
	)

	var req pgmo.CreatePolicyRequest
	d.objectName = func() string {
		return pgsql.QuoteIdent(typedName(name)) + " on " + pgsql.QualifiedName(schema, table)
	}
	d.preflight = func() error {
		n := typedName(name)
		if err := checkNewName("policy", n, pf.rel.policies.has, "on "+pgsql.QualifiedName(schema, table)); err != nil {
			return err
		}
		rs, err := policyRoles(roles.Value(), pf.roles)
		if err != nil {
			return err
		}
		req = pgmo.CreatePolicyRequest{Schema: schema, Table: table, Name: n, Restrictive: restrictive.Selected() == 1,
			Command: policyCommands[max(command.Selected(), 0)], Roles: rs,
			Using: strings.TrimSpace(using.Value()), WithCheck: strings.TrimSpace(check.Value())}
		switch {
		case req.Command == pgmo.PolicyInsert && req.Using != "":
			return errors.New("an INSERT policy takes no Using: new rows are checked by With check")
		case slices.Contains([]pgmo.PolicyCommand{pgmo.PolicySelect, pgmo.PolicyDelete}, req.Command) && req.WithCheck != "":
			return fmt.Errorf("a %s policy takes no With check: it adds no rows", req.Command)
		case req.Using == "" && req.WithCheck == "":
			return errors.New("type a Using or a With check condition (true allows every row)")
		}
		return nil
	}
	d.applyFns[0] = func(ctx context.Context) error {
		_, err := sc.Server.DatabaseRef(dbName).CreatePolicy(ctx, req)
		return err
	}
	d.forms[1], d.applyFns[1] = newCommentForm(func(ctx context.Context, text string) error {
		return sc.Server.DatabaseRef(dbName).PolicyRef(req.Schema, req.Table, req.Name).SetComment(ctx, text)
	})
}

// showNewPolicyDialog is a table's Policies folder's New Policy....
func (a *App) showNewPolicyDialog(node *explorerNode) {
	sc := resolveConn(node)
	if !a.requireConn(sc) {
		return
	}
	a.newPolicyDialog().show(sc, node)
}
