package tui

import (
	"slices"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls/editor"
)

// completion_inventory.go is IntelliSense's metadata: one pgmo.Catalog
// snapshot per server identity and database, shared by every SQL editor on
// that database, loaded on first use and indexed once for per-keystroke
// lookups. UI goroutine only.

// completionInventoryTimeout bounds one Catalog load, so a hung or very slow
// server can't leave the popup on "Loading suggestions..." forever.
const completionInventoryTimeout = 30 * time.Second

// completionInventory is one database's cached snapshot. loading is true
// from a load's start until its result lands; catalog keeps the previous
// snapshot meanwhile, so a reload answers from it rather than from a
// placeholder.
type completionInventory struct {
	sc       *db.ServerConn // the connection the last load read through
	database string

	loading  bool
	err      error
	loadedAt time.Time
	load     latest

	catalog *pgmo.Catalog

	// relations and routines index catalog by schema, then name: names are
	// exact (two names differing only by case are two objects).
	relations map[string]map[string]*pgmo.CatalogRelation
	routines  map[string]map[string][]*pgmo.CatalogRoutine
	types     map[string]map[string]*pgmo.CatalogType
	schemas   map[string]bool

	// waiters are the editors whose popup showed the loading placeholder,
	// re-asked (RefreshCompletion) when the load lands.
	waiters []*editor.Editor
}

// completionKey is the cache key of a database's inventory: who is looking
// (the catalog is the same for all, but a future privilege filter would not
// be) and where.
func completionKey(sc *db.ServerConn, database string) string {
	return sc.Opts.IdentityKey() + "\x00" + database
}

// completionInventoryFor returns the inventory of database on sc, starting a
// load when there is none, the cached one was read through a connection
// since closed, or it is older than since (an editor opened after a create
// sees the new object). ed, when the answer is still loading, is refreshed
// when it lands.
func (a *App) completionInventoryFor(sc *db.ServerConn, database string, since time.Time, ed *editor.Editor) *completionInventory {
	if a.completion == nil {
		a.completion = map[string]*completionInventory{}
	}
	key := completionKey(sc, database)
	inv := a.completion[key]
	if inv == nil {
		inv = &completionInventory{database: database}
		a.completion[key] = inv
	}
	stale := inv.catalog == nil && inv.err == nil || inv.sc == nil || !inv.sc.IsOpen() || inv.loadedAt.Before(since)
	if !inv.loading && stale {
		a.startCompletionLoad(key, inv, sc)
	}
	if inv.loading && ed != nil && !slices.Contains(inv.waiters, ed) {
		inv.waiters = append(inv.waiters, ed)
	}
	return inv
}

// startCompletionLoad reads the catalog in the background and installs it
// on the UI goroutine, unless a newer load superseded it or the entry left
// the cache (a disconnect).
func (a *App) startCompletionLoad(key string, inv *completionInventory, sc *db.ServerConn) {
	inv.loading, inv.sc = true, sc
	ctx, seq := inv.load.BeginTimeout(sc.Server.Context(), completionInventoryTimeout)
	started := time.Now()
	land := func(cat *pgmo.Catalog, err error) {
		if !inv.load.Done(seq) || a.completion[key] != inv {
			return
		}
		inv.loading = false
		if err != nil {
			inv.err = err
			if inv.catalog == nil {
				a.setStatus("IntelliSense: " + err.Error())
			}
		} else {
			inv.err = nil
			inv.loadedAt = started
			inv.apply(cat)
		}
		waiters := inv.waiters
		inv.waiters = nil
		for _, ed := range waiters {
			ed.RefreshCompletion()
		}
	}
	a.safegoRepair("loading the IntelliSense catalog", func() {
		// A panic: forget the entry, so the next keystroke retries cleanly,
		// and close the popups left on the placeholder.
		if a.completion[key] == inv {
			delete(a.completion, key)
		}
		for _, ed := range inv.waiters {
			ed.CloseCompletion()
		}
	}, func() {
		cat, err := sc.Server.DatabaseRef(inv.database).Catalog(ctx)
		a.postAndWake(func() { land(cat, err) })
	})
}

// reloadCompletion re-reads the inventory of database on sc now, a load in
// flight superseded: a query panel's Ctrl+R, after the user changed the
// schema outside pgMS. The cached catalog keeps answering until the new one
// lands.
func (a *App) reloadCompletion(sc *db.ServerConn, database string) {
	if a.completion == nil {
		a.completion = map[string]*completionInventory{}
	}
	key := completionKey(sc, database)
	inv := a.completion[key]
	if inv == nil {
		inv = &completionInventory{database: database}
		a.completion[key] = inv
	}
	a.startCompletionLoad(key, inv, sc)
}

// purgeCompletion drops every inventory read through sc, on disconnect.
func (a *App) purgeCompletion(sc *db.ServerConn) {
	for key, inv := range a.completion {
		if inv.sc == sc {
			inv.load.Abandon()
			delete(a.completion, key)
		}
	}
}

// apply installs cat and rebuilds the indexes.
func (inv *completionInventory) apply(cat *pgmo.Catalog) {
	inv.catalog = cat
	inv.schemas = make(map[string]bool, len(cat.Schemas))
	for _, s := range cat.Schemas {
		inv.schemas[s] = true
	}
	inv.relations = map[string]map[string]*pgmo.CatalogRelation{}
	for i := range cat.Relations {
		r := &cat.Relations[i]
		m := inv.relations[r.Schema]
		if m == nil {
			m = map[string]*pgmo.CatalogRelation{}
			inv.relations[r.Schema] = m
		}
		m[r.Name] = r
	}
	inv.routines = map[string]map[string][]*pgmo.CatalogRoutine{}
	for i := range cat.Routines {
		r := &cat.Routines[i]
		m := inv.routines[r.Schema]
		if m == nil {
			m = map[string][]*pgmo.CatalogRoutine{}
			inv.routines[r.Schema] = m
		}
		m[r.Name] = append(m[r.Name], r)
	}
	inv.types = map[string]map[string]*pgmo.CatalogType{}
	for i := range cat.Types {
		t := &cat.Types[i]
		m := inv.types[t.Schema]
		if m == nil {
			m = map[string]*pgmo.CatalogType{}
			inv.types[t.Schema] = m
		}
		m[t.Name] = t
	}
}

// relation finds schema.name, or a bare name through path, as the server
// resolves it: the first schema on the path holding the name.
func (inv *completionInventory) relation(path []string, schema, name string) *pgmo.CatalogRelation {
	if schema != "" {
		return inv.relations[schema][name]
	}
	for _, s := range path {
		if r := inv.relations[s][name]; r != nil {
			return r
		}
	}
	return nil
}

// routine finds the overloads of schema.name, or of a bare name through
// path (the first schema holding any: overload resolution across schemas
// is the server's, and the common case has one).
func (inv *completionInventory) routine(path []string, schema, name string) []*pgmo.CatalogRoutine {
	if schema != "" {
		return inv.routines[schema][name]
	}
	for _, s := range path {
		if r := inv.routines[s][name]; len(r) > 0 {
			return r
		}
	}
	return nil
}

// relationVisible reports whether a bare name finds r through path: no
// schema ahead of r's on the path holds the name, and r's is on it.
func (inv *completionInventory) relationVisible(path []string, r *pgmo.CatalogRelation) bool {
	return inv.relation(path, "", r.Name) == r
}

// searchPath is the path names resolve through by default: the catalog's
// (the database's pool sessions'); a query tab passes its own session's
// (sqlCompletion.searchPath).
func (inv *completionInventory) searchPath() []string {
	if inv.catalog == nil {
		return nil
	}
	return inv.catalog.SearchPath
}

// ready reports a snapshot to answer from, current or stale.
func (inv *completionInventory) ready() bool { return inv.catalog != nil }
