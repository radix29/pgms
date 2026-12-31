package tui

import (
	"context"
	"fmt"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/gate"
	"github.com/radix29/tuikit/controls"
)

// explorer_replication.go is replication in Object Explorer (P14.3), and a
// subscription's Enable, Disable and Refresh (P16.3; New, Properties, Rename
// and Delete are the other objects' own: docs/decisions.md § Replication). The server's Replication folder, after Settings
// as gossms hangs its after Server Objects, holds Replication Slots, one
// leaf per slot of the cluster, physical and logical. A database's
// Publications and Subscriptions folders list its logical replication: a
// publication is the database's object, and a subscription applies its
// changes in the database it belongs to (subdbid), though pg_subscription
// is a shared catalog.
//
// Lag is the Replication Dashboard's (replication_dashboard.go), opened from
// every node here: the tree lists what exists, the dashboard how far behind
// each consumer is, refreshed. The slots' Details show each one's retained
// WAL as of the folder's read.

// loadReplicationChildren is the Replication folder's folder.
func loadReplicationChildren(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
	return l.folders("", NodeReplicationSlots), nil
}

// loadReplicationSlotsChildren lists the cluster's slots by name, a logical
// one labelled with its database: one slot name is unique in the cluster,
// but which database decodes through it is what tells logical slots apart
// at a glance. pg_replication_slots takes no filter, so the folder has none.
func loadReplicationSlotsChildren(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
	retention := readSlotWALRetention(l.ctx, l.sc.Server)
	return listChildren(
		func() ([]*pgmo.ReplicationSlot, error) { return l.sc.Server.ReplicationSlots(l.ctx) },
		func(s *pgmo.ReplicationSlot) *explorerNode {
			n := l.node(replicationSlotLabel(s), NodeReplicationSlot, "", s.Name, "")
			// A slot whose WAL is gone can never be used again: dimmed, as an
			// invalid index is.
			n.data.Disabled = replicationSlotLost(s)
			if s.Active {
				// The server refuses it (55006) whoever asks.
				n.data.NoDelete = fmt.Sprintf("in use by process %d", s.ActivePID)
			}
			n.detail = replicationSlotDetail(s, retention)
			return n
		})
}

// replicationSlotLabel is "name (logical, db)" or "name (physical)", with
// "inactive" when no process uses it — the state that makes a slot hold WAL
// back unboundedly — and "lost" for one invalidated.
func replicationSlotLabel(s *pgmo.ReplicationSlot) string {
	kind := s.Type
	if s.Database != "" {
		kind += ", " + s.Database
	}
	switch {
	case replicationSlotLost(s):
		kind += ", lost"
	case !s.Active:
		kind += ", inactive"
	}
	return s.Name + " (" + kind + ")"
}

// replicationSlotLost reports a slot that can no longer be used: its WAL
// removed (wal_status lost), or invalidated for another reason (17's
// invalidation_reason, 16's conflicting).
func replicationSlotLost(s *pgmo.ReplicationSlot) bool {
	return s.WALStatus == "lost" || s.InvalidationReason != "" || s.Conflicting
}

// loadPublicationsChildren lists a database's publications.
var loadPublicationsChildren = familyLoader((*pgmo.Database).Publications, pgmo.ObjectFilter{}, NodeServer,
	func(l loaderCtx, dbName string, p *pgmo.Publication) *explorerNode {
		n := l.node(p.Name, NodePublication, "", p.Name, dbName)
		owned(n, p.Owner, false).detail = publicationDetail(p)
		return n
	})

// loadSubscriptionsChildren lists the subscriptions belonging to a
// database, a disabled one dimmed and marked as a disabled trigger is.
var loadSubscriptionsChildren = familyLoader((*pgmo.Database).Subscriptions, pgmo.ObjectFilter{}, NodeServer,
	func(l loaderCtx, dbName string, s *pgmo.Subscription) *explorerNode {
		n := l.node(disabledLabel(s.Name, !s.Enabled), NodeSubscription, "", s.Name, dbName)
		n.data.Disabled = !s.Enabled
		owned(n, s.Owner, false).detail = subscriptionDetail(s)
		return n
	})

// replicationDashboardTypes are the nodes whose menu offers Show Dashboard:
// the replication family's, server and database side alike. The dashboard
// is the cluster's whichever opened it (pg_stat_subscription is
// cluster-wide), as gossms's Always On dashboard is the instance's from any
// of its folders.
var replicationDashboardTypes = map[NodeType]bool{
	NodeReplication:      true,
	NodeReplicationSlots: true,
	NodeReplicationSlot:  true,
	NodePublications:     true,
	NodePublication:      true,
	NodeSubscriptions:    true,
	NodeSubscription:     true,
}

// replicationMenuItems is a replication node's Show Dashboard, under a
// subscription's own items, or nil. The dashboard is not permission-gated: every view the dashboard reads is readable by PUBLIC,
// and what pg_read_all_stats withholds the dashboard says it withheld.
func (a *App) replicationMenuItems(node *explorerNode) []controls.MenuItem {
	if !replicationDashboardTypes[node.data.Type] {
		return nil
	}
	sc := resolveConn(node)
	return append(a.subscriptionMenuItems(sc, node), showReplicationDashboardItem(a, sc))
}

// subscriptionMenuItems is a subscription's Enable or Disable and its
// refreshes, a divider after them, or nil for another node. The refreshes
// need a running subscription, so a disabled one's are withheld.
func (a *App) subscriptionMenuItems(sc *db.ServerConn, node *explorerNode) []controls.MenuItem {
	d := node.data
	if d.Type != NodeSubscription {
		return nil
	}
	item := func(label string, act subscriptionAction) controls.MenuItem {
		it := controls.MenuItem{Label: label, Action: func() { a.runSubscriptionAction(sc, d, act) }}
		if act.running && d.Disabled {
			it.Enabled = func() bool { return false }
			it.Note = "disabled"
			return it
		}
		return gate.Item(it, sc, gate.Target{Owner: d.Owner}, gate.OwnerRights()...)
	}
	toggle := item("Disable Subscription", disableSubscription)
	if d.Disabled {
		toggle = item("Enable Subscription", enableSubscription)
	}
	items := []controls.MenuItem{toggle, item("Refresh Publications", refreshSubscription),
		item("Refresh Without Copying Rows", refreshSubscriptionNoCopy)}
	if gate.FactsOf(sc).Version >= pgmo.PostgreSQL19 {
		items = append(items, item("Refresh Sequences", refreshSubscriptionSequences))
	}
	return append(items, controls.MenuItem{Divider: true})
}

// subscriptionAction is one statement of a subscription's menu: doing and
// done as the messages say them, before and after its name; running for one
// the server refuses of a disabled subscription; relists for one that changes
// how the folder lists it.
type subscriptionAction struct {
	title, doing, done string
	running, relists   bool
	run                func(ctx context.Context, s *pgmo.Subscription) error
}

var (
	enableSubscription = subscriptionAction{title: "Enable Subscription", doing: "Enabling", done: "enabled", relists: true,
		run: func(ctx context.Context, s *pgmo.Subscription) error { return s.Enable(ctx) }}
	disableSubscription = subscriptionAction{title: "Disable Subscription", doing: "Disabling", done: "disabled", relists: true,
		run: func(ctx context.Context, s *pgmo.Subscription) error { return s.Disable(ctx) }}
	refreshSubscription = subscriptionAction{title: "Refresh Publications", doing: "Refreshing the publications of", done: "refreshed", running: true,
		run: func(ctx context.Context, s *pgmo.Subscription) error {
			return s.RefreshPublication(ctx, pgmo.SubscriptionRefresh{})
		}}
	// The only refresh the server takes with two_phase enabled.
	refreshSubscriptionNoCopy = subscriptionAction{title: "Refresh Without Copying Rows", doing: "Refreshing the publications of", done: "refreshed", running: true,
		run: func(ctx context.Context, s *pgmo.Subscription) error {
			return s.RefreshPublication(ctx, pgmo.SubscriptionRefresh{NoCopy: true})
		}}
	refreshSubscriptionSequences = subscriptionAction{title: "Refresh Sequences", doing: "Refreshing the sequences of", done: "refreshed", running: true,
		run: func(ctx context.Context, s *pgmo.Subscription) error { return s.RefreshSequences(ctx) }}
)

// runSubscriptionAction runs act on the subscription d behind the progress
// dialog, unconfirmed as pg_cron's Enable Job is: each is undone by another.
// A refresh waits on the publisher, so it can be cancelled.
func (a *App) runSubscriptionAction(sc *db.ServerConn, d nodeData, act subscriptionAction) {
	if !a.requireConn(sc) || !gate.Allows(sc, gate.Target{Owner: d.Owner}, gate.OwnerRights()...) {
		return
	}
	s, name := dbOf(sc, d).SubscriptionRef(d.Name), pgsql.QuoteIdent(d.Name)
	a.runWithProgress(progressJob{
		title:   act.title,
		message: fmt.Sprintf("%s subscription %s...", act.doing, name),
		what:    "changing a subscription",
		sc:      sc,
	}, func(ctx context.Context, _ progressReport) error {
		return act.run(ctx, s)
	}, func(err error, cancelled bool) {
		switch {
		case cancelled:
			a.setStatus(fmt.Sprintf("%s subscription %s cancelled", act.doing, name))
		case err != nil:
			a.setStatus(fmt.Sprintf("%s failed: %v", act.title, displayError(err)))
			return
		default:
			a.setStatus(fmt.Sprintf("Subscription %s %s", name, act.done))
		}
		// After a cancel too: it may have arrived once the change committed.
		if act.relists {
			a.explorer.ReloadFolders(sc, folderOf(d.DBName, NodeSubscriptions))
		}
	})
}

// showReplicationDashboardItem is the menus' Show Dashboard, SSMS's label
// for the Always On dashboard.
func showReplicationDashboardItem(a *App, sc *db.ServerConn) controls.MenuItem {
	return controls.MenuItem{Label: "Show Dashboard", Action: func() { a.showReplicationDashboardFor(sc) }}
}
