package tui

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/gate"
	"github.com/radix29/tuikit/propsheet"
)

// new_subscription_dialog.go is New Subscription (a database's Subscriptions
// folder, P16.3): General (name, owner, the publisher and its publications),
// Options (what the CREATE does at once, and the subscription's options) and
// Comment; one CREATE SUBSCRIPTION. The option rows are Subscription
// Properties' too (replication_props.go).

// nsubPrefetch is everything New Subscription reads before it opens.
type nsubPrefetch struct {
	existing nameSet
	roles    []*pgmo.Role
}

func fetchNewSubscriptionPrefetch(ctx context.Context, sc *db.ServerConn, at fetchScope) (*nsubPrefetch, error) {
	subs, err := sc.Server.DatabaseRef(at.database).Subscriptions(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	return &nsubPrefetch{existing: namesOf(subs, func(s *pgmo.Subscription) string { return s.Name }), roles: roles}, nil
}

// NewSubscriptionDialog is the New Subscription dialog.
type NewSubscriptionDialog struct {
	dbFolderDialog[nsubPrefetch]
}

// NewNewSubscriptionDialog creates the dialog and wires its callbacks.
func NewNewSubscriptionDialog(app *App) *NewSubscriptionDialog {
	d := &NewSubscriptionDialog{}
	d.initInFolder(app, newObjectConfig[nsubPrefetch]{
		title: "New Subscription",
		noun:  "Subscription",
		pages: []string{"General", "Options", "Comment"},
		fetch: fetchNewSubscriptionPrefetch,
		build: d.build,
	})
	return d
}

// subOptionRows are a subscription's option rows, nil for one the server
// does not have or does not alter.
type subOptionRows struct {
	commit                                                                        *propsheet.PreservingSelectRow
	streaming, origin                                                             *propsheet.SelectRow
	binary, twoPhase, disableOnError, passwordRequired, runAsOwner, slotsFailover *propsheet.CheckRow
}

var (
	subscriptionCommitItems = []string{"off", "local", "remote_write", "on", "remote_apply"}
	subscriptionOriginItems = []string{"any", "none"}
)

// newSubscriptionDefaults are the options CREATE SUBSCRIPTION gives one that
// names none, on a server of version v: streaming is parallel from 18.
func newSubscriptionDefaults(v pgmo.ServerVersion) *pgmo.Subscription {
	s := &pgmo.Subscription{Enabled: true, SynchronousCommit: "off", Streaming: "off", OriginFilter: "any", PasswordRequired: true}
	if v >= pgmo.PostgreSQL18 {
		s.Streaming = "parallel"
	}
	return s
}

// newSubOptionRows are the rows over s's options, on a server of version v;
// creating for a New dialog, which sets two_phase on any release.
func newSubOptionRows(s *pgmo.Subscription, v pgmo.ServerVersion, creating bool) subOptionRows {
	pick := func(label string, items []string, value string) *propsheet.SelectRow {
		return propsheet.Select(label, items, max(slices.Index(items, value), 0))
	}
	streaming := []string{"off", "on"}
	if v >= pgmo.PostgreSQL16 {
		streaming = append(streaming, "parallel")
	}
	r := subOptionRows{
		commit:         propsheet.SelectPreserving("Synchronous commit", subscriptionCommitItems, s.SynchronousCommit, ""),
		binary:         propsheet.Check("Binary", s.Binary),
		streaming:      pick("Streaming", streaming, s.Streaming),
		disableOnError: propsheet.Check("Disable on error", s.DisableOnError),
	}
	if creating || v >= pgmo.PostgreSQL18 {
		r.twoPhase = propsheet.Check("Two-phase", s.TwoPhaseState != "" && s.TwoPhaseState != "disabled")
	}
	if v >= pgmo.PostgreSQL16 {
		r.origin = pick("Origin", subscriptionOriginItems, s.OriginFilter)
		r.passwordRequired = propsheet.Check("Password required", s.PasswordRequired)
		r.runAsOwner = propsheet.Check("Run as owner", s.RunAsOwner)
	}
	if v >= pgmo.PostgreSQL17 {
		r.slotsFailover = propsheet.Check("Failover", s.Failover)
	}
	return r
}

func (r subOptionRows) rows() []propsheet.Row {
	rows := []propsheet.Row{r.commit, r.binary, r.streaming}
	if r.twoPhase != nil {
		rows = append(rows, r.twoPhase)
	}
	rows = append(rows, r.disableOnError)
	if r.origin != nil {
		rows = append(rows, r.origin, r.passwordRequired, r.runAsOwner)
	}
	if r.slotsFailover != nil {
		rows = append(rows, r.slotsFailover)
	}
	return rows
}

// changes are the options edited, SlotName aside.
func (r subOptionRows) changes() pgmo.SubscriptionOptions {
	flag := func(row *propsheet.CheckRow) *bool {
		if row == nil || !row.Dirty() {
			return nil
		}
		return new(row.Checked())
	}
	text := func(row *propsheet.SelectRow) *string {
		if row == nil || !row.Dirty() {
			return nil
		}
		return new(row.Value())
	}
	o := pgmo.SubscriptionOptions{Binary: flag(r.binary), Streaming: text(r.streaming),
		TwoPhase: flag(r.twoPhase), DisableOnError: flag(r.disableOnError), OriginFilter: text(r.origin),
		PasswordRequired: flag(r.passwordRequired), RunAsOwner: flag(r.runAsOwner), Failover: flag(r.slotsFailover)}
	if to, ok := r.commit.ChangedTo(); ok {
		o.SynchronousCommit = &to
	}
	return o
}

// The notes the New dialog and Properties share.
const (
	subscriptionConnectionNote = "The connection string is libpq's (host=… port=… dbname=… user=…), as the subscriber's server resolves it, not this computer. " +
		"The password is stored in it and sent to the server as typed: its log holds it if it logs DDL. Script Changes writes a placeholder."
	subscriptionPublicationsNote = "Publications are names on the publisher, comma-separated. Each table they publish has to exist here under the same name."
)

func (d *NewSubscriptionDialog) build(pf *nsubPrefetch) {
	sc, dbName := d.sc, d.dbName
	version := gate.FactsOf(sc).Version
	name := newNameRow("Name")
	owner := ownerPicker(pf.roles)
	conn := propsheet.Text("Connection", "", 40)
	password := propsheet.Password("Password", 30)
	pubs := propsheet.Text("Publications", "", 40)
	d.forms[0] = propsheet.NewForm(
		propsheet.Section("Subscription"),
		name,
		propsheet.Static("Database", dbName),
		owner,
		propsheet.Note(newNameNote),
		propsheet.Section("Publisher"),
		conn,
		password,
		pubs,
		propsheet.Note(subscriptionConnectionNote),
		propsheet.Note(subscriptionPublicationsNote),
	)

	connect := propsheet.Check("Connect now", true)
	enabled := propsheet.Check("Enabled", true)
	createSlot := propsheet.Check("Create the slot", true)
	copyData := propsheet.Check("Copy existing rows", true)
	slot := propsheet.Text("Slot name", "", 30)
	connect.SetOnChange(func(on bool) {
		for _, r := range []*propsheet.CheckRow{enabled, createSlot, copyData} {
			r.SetEnabled(on)
		}
	})
	options := newSubOptionRows(newSubscriptionDefaults(version), version, true)
	rows := []propsheet.Row{
		propsheet.Section("On creation"),
		connect, enabled, createSlot, copyData, slot,
		propsheet.Note("Blank, the slot has the subscription's name. Without Connect now the three below it are off: the publisher is not reached, and " +
			"the slot, Enable and Refresh Publications are left to do."),
		propsheet.Note("On a publisher in this same cluster, creating the slot waits for itself for ever: make it there first " +
			"(pg_create_logical_replication_slot('name', 'pgoutput')), and untick Create the slot."),
		propsheet.Section("Options"),
	}
	d.forms[1] = propsheet.NewForm(append(rows, options.rows()...)...)

	var req pgmo.CreateSubscriptionRequest
	d.objectName = func() string { return pgsql.QuoteIdent(typedName(name)) }
	d.preflight = func() error {
		n := typedName(name)
		if err := checkNewName("subscription", n, pf.existing.has, "in database "+dbName); err != nil {
			return err
		}
		if strings.TrimSpace(conn.Value()) == "" {
			return errors.New("type the connection string to the publisher (Connection)")
		}
		names, err := identifierList("Publications", pubs.Value())
		if err != nil {
			return err
		}
		if len(names) == 0 {
			return errors.New("name at least one publication (Publications)")
		}
		req = pgmo.CreateSubscriptionRequest{Name: n, ConnInfo: strings.TrimSpace(conn.Value()), Password: password.Value(),
			Publications: names, Options: options.changes()}
		if s := strings.TrimSpace(slot.Value()); s != "" {
			req.Options.SlotName = &s
		}
		if !connect.Checked() {
			req.Connect = new(false)
			return nil
		}
		for _, o := range []struct {
			row *propsheet.CheckRow
			to  **bool
		}{{enabled, &req.Enabled}, {createSlot, &req.CreateSlot}, {copyData, &req.CopyData}} {
			if !o.row.Checked() {
				*o.to = new(false)
			}
		}
		return nil
	}
	ref := func() *pgmo.Subscription { return sc.Server.DatabaseRef(dbName).SubscriptionRef(req.Name) }
	d.applyFns[0] = func(ctx context.Context) error {
		_, err := sc.Server.DatabaseRef(dbName).CreateSubscription(ctx, req)
		return err
	}
	var comment propApply
	d.forms[2], comment = newCommentForm(func(ctx context.Context, text string) error { return ref().SetComment(ctx, text) })
	d.applyFns[2] = func(ctx context.Context) error {
		if err := comment(ctx); err != nil {
			return err
		}
		// Last: the role may not comment on it once it is another's.
		if to := pickedOwner(owner); to != "" {
			return ref().SetOwner(ctx, to)
		}
		return nil
	}
}

// showNewSubscriptionDialog is a Subscriptions folder's New Subscription....
func (a *App) showNewSubscriptionDialog(node *explorerNode) {
	sc := resolveConn(node)
	if !a.requireConn(sc) {
		return
	}
	a.newSubscriptionDialog().show(sc, node)
}
