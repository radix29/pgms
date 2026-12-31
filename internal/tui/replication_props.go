package tui

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/gate"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/propsheet"
)

// replication_props.go is the Properties of a publication and a subscription
// (W11, writes P16.3; gossms's replication_props.go, which only shows them).
// A publication's pages are gossms's General, Articles (here Tables: the FOR
// TABLE members with their column lists and row filters, and the TABLES IN
// SCHEMA schemas) and Filter Rows, plus Published Tables, the server's
// expansion of all of it (pg_publication_tables), and Comment; SQL Server's
// Snapshot, Subscription Options and publisher-side Subscriptions have no
// PostgreSQL counterpart — a publisher does not know its subscribers, only
// their slots, which are the dashboard's. A subscription's are General,
// Options, Tables, each table's synchronization state (pg_subscription_rel),
// and Comment. The option rows and the Tables page's editor are the New
// dialogs' (new_publication_dialog.go, new_subscription_dialog.go).
//
// The finders read through the database's pool, the one the Details pane's
// listing read through, so the two agree on what the object is.

// findPublication resolves a publication of dbName by name.
func findPublication(ctx context.Context, sc *db.ServerConn, dbName, name string) (*pgmo.Publication, error) {
	return sc.Server.DatabaseRef(dbName).PublicationByName(ctx, name)
}

// findSubscription resolves a subscription belonging to dbName by name.
func findSubscription(ctx context.Context, sc *db.ServerConn, dbName, name string) (*pgmo.Subscription, error) {
	return sc.Server.DatabaseRef(dbName).SubscriptionByName(ctx, name)
}

// -- Publication ----------------------------------------------------------------

func publicationPropPages(sc *db.ServerConn, dbName, name string) []propPage {
	load := func(ctx context.Context) (*pgmo.Publication, error) { return findPublication(ctx, sc, dbName, name) }
	return []propPage{
		pagePublicationGeneral(sc, load, dbName, name),
		pagePublicationTables(sc, load, dbName, name),
		pagePublicationFilterRows(load),
		pagePublishedTables(load),
		commentPage(sc, func(ctx context.Context) (text, owner string, err error) {
			p, err := load(ctx)
			if err != nil {
				return "", "", err
			}
			return p.Comment, p.Owner, nil
		}, func(ctx context.Context, text string) error {
			return sc.Server.DatabaseRef(dbName).PublicationRef(name).SetComment(ctx, text)
		}),
	}
}

func pagePublicationGeneral(sc *db.ServerConn, find func(context.Context) (*pgmo.Publication, error), dbName, name string) propPage {
	return propPage{
		title: "General",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			p, err := find(ctx)
			if err != nil {
				return nil, nil, err
			}
			roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
			if err != nil {
				return nil, nil, err
			}
			owner, picker := ownerRow(p.Owner, roles, true)
			options := newPubOptionRows(p, gate.FactsOf(sc).Version)
			rows := []propsheet.Row{
				propsheet.Section("Publication"),
				propsheet.Static("Name", p.Name),
				propsheet.Static("OID", strconv.FormatUint(uint64(p.OID), 10)),
				owner,
				propsheet.Static("Database", p.Database().Name),
				propsheet.Static("All tables", boolStr(p.AllTables)),
				propsheet.Static("All sequences", boolStr(p.AllSequences)),
			}
			apply := func(ctx context.Context) error {
				ref := sc.Server.DatabaseRef(dbName).PublicationRef(name)
				if err := ref.Alter(ctx, options.changes()); err != nil {
					return err
				}
				// Last: the role may not alter it once it is another's.
				if to, ok := picker.ChangedTo(); ok {
					return ref.SetOwner(ctx, to)
				}
				return nil
			}
			return ownerGated(sc, propsheet.NewForm(append(rows, options.rows()...)...), apply, p.Owner)
		},
	}
}

// publicationTableName is a member's "schema.table", as Details names a
// relation.
func publicationTableName(t *pgmo.PublicationTable) string {
	return t.Schema + "." + t.Name
}

// publishedColumns is a member's column list, "(all)" for none: every
// column is published.
func publishedColumns(t *pgmo.PublicationTable) string {
	if t.Columns == nil {
		return "(all)"
	}
	return strings.Join(t.Columns, ", ")
}

// publicationTableColumns are the Tables and Published Tables grids'
// columns.
var publicationTableColumns = []string{"Table", "Columns", "Row filter"}

// publicationTableRows is a grid row per member: its name, column list and
// row filter.
func publicationTableRows(ts []*pgmo.PublicationTable) [][]string {
	return slicex.Map(ts, func(t *pgmo.PublicationTable) []string {
		return []string{publicationTableName(t), publishedColumns(t), t.RowFilter}
	})
}

// publicationMembersNote is what the Tables page says of a publication whose
// tables are not (only) its FOR TABLE list; "" for one whose list is all.
func publicationMembersNote(p *pgmo.Publication, except, schemas []string) string {
	switch {
	case p.AllTables && len(except) > 0:
		return "FOR ALL TABLES EXCEPT: every table of the database, now and later, is published but those left out above; " +
			"Published Tables lists them."
	case p.AllTables:
		return "FOR ALL TABLES: every table of the database, now and later, is published; Published Tables lists them."
	case len(schemas) > 0:
		return "Every table in the schemas above, now and later, is published too; Published Tables lists them all."
	}
	return ""
}

// pagePublicationTables is the members' page: edited where the publication
// names them, shown for one of all tables or sequences, whose members the
// server fixes at its creation (19 can change them: docs/open-threads.md).
func pagePublicationTables(sc *db.ServerConn, find func(context.Context) (*pgmo.Publication, error), dbName, name string) propPage {
	return propPage{
		title: "Tables",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			p, err := find(ctx)
			if err != nil {
				return nil, nil, err
			}
			tables, err := p.Tables(ctx)
			if err != nil {
				return nil, nil, err
			}
			schemas, err := p.Schemas(ctx)
			if err != nil {
				return nil, nil, err
			}
			if !p.AllTables && !p.AllSequences {
				page, f := newPubMembersPage(tables, schemas)
				apply := func(ctx context.Context) error {
					return setPublicationMembers(ctx, sc.Server.DatabaseRef(dbName).PublicationRef(name), page,
						pgmo.PublicationMembers{Tables: tables, Schemas: schemas})
				}
				return ownerGated(sc, f, apply, p.Owner)
			}
			left, err := p.ExceptTables(ctx)
			if err != nil {
				return nil, nil, err
			}
			except := slicex.Map(left, publicationTableName)
			grid := controls.NewDataGrid()
			grid.SetData(publicationTableColumns, publicationTableRows(tables))

			// The selected member's list and filter in full: a grid cell cuts
			// a long one.
			columns := propsheet.Static("Columns", "")
			filter := propsheet.Static("Row filter", "")
			propsheet.NewStaticBlock(columns, filter).BindGrid(grid, func(row int) []string {
				return []string{publishedColumns(tables[row]), orNone(tables[row].RowFilter)}
			})

			rows := []propsheet.Row{
				propsheet.Section("Tables (FOR TABLE): " + strconv.Itoa(len(tables))),
				propsheet.NewGridRow(grid, 8),
				propsheet.Section("Selected table"),
				columns, filter,
				propsheet.Section("Schemas (FOR TABLES IN SCHEMA)"),
				propsheet.Static("Schemas", orNone(strings.Join(schemas, ", "))),
			}
			if len(except) > 0 {
				rows = append(rows,
					propsheet.Section("Left out (FOR ALL TABLES EXCEPT): "+strconv.Itoa(len(except))),
					propsheet.Static("Tables", strings.Join(except, ", ")))
			}
			if note := publicationMembersNote(p, except, schemas); note != "" {
				rows = append(rows, propsheet.Note(note))
			}
			return propsheet.NewForm(rows...), nil, nil
		},
	}
}

// setPublicationMembers writes the page's members over those loaded: SET takes
// the whole list, but not an empty one, which is a DROP of what there was.
func setPublicationMembers(ctx context.Context, p *pgmo.Publication, page *pubMembersPage, loaded pgmo.PublicationMembers) error {
	m, err := page.members()
	if err != nil {
		return err
	}
	if len(m.Tables)+len(m.Schemas) > 0 {
		return p.SetMembers(ctx, m)
	}
	if len(loaded.Tables)+len(loaded.Schemas) == 0 {
		return nil
	}
	return p.DropMembers(ctx, loaded)
}

// publicationFilterRows is the Filter Rows grid's rows: the members with a
// row filter.
func publicationFilterRows(ts []*pgmo.PublicationTable) [][]string {
	var rows [][]string
	for _, t := range ts {
		if t.RowFilter != "" {
			rows = append(rows, []string{publicationTableName(t), t.RowFilter})
		}
	}
	return rows
}

func pagePublicationFilterRows(find func(context.Context) (*pgmo.Publication, error)) propPage {
	return propPage{
		title: "Filter Rows",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			p, err := find(ctx)
			if err != nil {
				return nil, nil, err
			}
			tables, err := p.Tables(ctx)
			if err != nil {
				return nil, nil, err
			}
			rows := publicationFilterRows(tables)
			grid := controls.NewDataGrid()
			grid.SetData([]string{"Table", "Row filter"}, rows)
			f := propsheet.NewForm(
				propsheet.Section("Filtered tables"),
				propsheet.NewGridRow(grid, 10),
			)
			// Only a FOR TABLE member takes WHERE (…): a schema's tables and
			// FOR ALL TABLES publish every row.
			if len(rows) == 0 {
				f.Add(propsheet.Note("No table of this publication is filtered: every row of every published table is replicated."))
			}
			return f, nil, nil
		},
	}
}

func pagePublishedTables(find func(context.Context) (*pgmo.Publication, error)) propPage {
	return propPage{
		title: "Published Tables",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			p, err := find(ctx)
			if err != nil {
				return nil, nil, err
			}
			tables, err := p.PublishedTables(ctx)
			if err != nil {
				return nil, nil, err
			}
			grid := controls.NewDataGrid()
			grid.SetData(publicationTableColumns, publicationTableRows(tables))
			note := "What the server publishes now (pg_publication_tables): FOR ALL TABLES and schemas expanded, the columns actually sent."
			if p.ViaRoot {
				note += " A partition's changes are published as its root's."
			}
			return propsheet.NewForm(
				propsheet.Section("Published tables: "+strconv.Itoa(len(tables))),
				propsheet.NewGridRow(grid, 14),
				propsheet.Note(note),
			), nil, nil
		},
	}
}

// showPublicationPropertiesFor opens Publication Properties.
func (a *App) showPublicationPropertiesFor(sc *db.ServerConn, dbName, name string) {
	a.propDialog().showReloadingRights(sc, dbName, "Publication Properties", "Publication: "+name, "Database: "+dbName,
		func() []propPage { return publicationPropPages(sc, dbName, name) },
		nodeData{Type: NodePublication, DBName: dbName, Name: name}.key(),
		NodePublications)
}

// -- Subscription ---------------------------------------------------------------

func subscriptionPropPages(sc *db.ServerConn, dbName, name string) []propPage {
	load := func(ctx context.Context) (*pgmo.Subscription, error) { return findSubscription(ctx, sc, dbName, name) }
	return []propPage{
		pageSubscriptionGeneral(sc, load, dbName, name),
		pageSubscriptionOptions(sc, load, dbName, name),
		pageSubscriptionTables(load),
		commentPage(sc, func(ctx context.Context) (text, owner string, err error) {
			s, err := load(ctx)
			if err != nil {
				return "", "", err
			}
			return s.Comment, s.Owner, nil
		}, func(ctx context.Context, text string) error {
			return sc.Server.DatabaseRef(dbName).SubscriptionRef(name).SetComment(ctx, text)
		}),
	}
}

// subscriptionSlot is the slot_name row: NONE, as CREATE SUBSCRIPTION
// writes it, for a subscription without one.
func subscriptionSlot(s *pgmo.Subscription) string {
	if s.SlotName == "" {
		return "NONE"
	}
	return s.SlotName
}

// subscriptionConnRows are the rows changing a subscription's connection
// string. conn starts as the stored one, its password masked; blank where the
// role may not read it.
type subscriptionConnRows struct{ conn, password *propsheet.TextRow }

// changed is the string and password to write, ok false for no change. A
// masked secret never goes back as its mask: the password has to be typed
// again, as the string is written whole.
func (r subscriptionConnRows) changed() (conninfo, password string, ok bool, err error) {
	if !r.conn.Dirty() && !r.password.Dirty() {
		return "", "", false, nil
	}
	conninfo, password = strings.TrimSpace(r.conn.Value()), r.password.Value()
	masks := strings.Count(conninfo, pgmo.MaskedPassword)
	switch {
	case conninfo == "":
		return "", "", false, errors.New("type the whole connection string: it is replaced, not added to (Connection)")
	case masks == 0:
	case password == "":
		return "", "", false, errors.New("type the password again, or take it out of the string: the stored one is not read back (Password)")
	case masks > 1 || !strings.Contains(" "+conninfo, " password="+pgmo.MaskedPassword):
		return "", "", false, errors.New("type the masked values of the string again: the stored ones are not read back (Connection)")
	}
	return conninfo, password, true, nil
}

func pageSubscriptionGeneral(sc *db.ServerConn, find func(context.Context) (*pgmo.Subscription, error), dbName, name string) propPage {
	return propPage{
		title: "General",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			s, err := find(ctx)
			if err != nil {
				return nil, nil, err
			}
			roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
			if err != nil {
				return nil, nil, err
			}
			owner, picker := ownerRow(s.Owner, roles, true)
			pubs := propsheet.Text("Publications", quotedList(s.Publications), 40)
			conn := subscriptionConnRows{conn: propsheet.Text("Connection", s.ConnInfo, 40), password: propsheet.Password("Password", 30)}
			rows := []propsheet.Row{
				propsheet.Section("Subscription"),
				propsheet.Static("Name", s.Name),
				propsheet.Static("OID", strconv.FormatUint(uint64(s.OID), 10)),
				owner,
				propsheet.Static("Database", s.Database),
				propsheet.Section("Publisher"),
			}
			switch {
			case s.ForeignServerOID != 0:
				rows = append(rows, propsheet.Static("Connection", subscriptionConnInfo(s)))
			case s.ConnInfoHidden:
				rows = append(rows, conn.conn, conn.password, propsheet.Note("The server shows the stored string to a superuser only. Blank leaves it as it is."))
			default:
				rows = append(rows, conn.conn, conn.password)
			}
			refresh := "Changing the publications reads their tables from the publisher at once, and copies the rows of the new ones."
			if !s.Enabled {
				refresh = "The subscription is disabled: once it is enabled, Refresh Publications reads the tables of changed publications."
			}
			rows = append(rows, pubs,
				propsheet.Note(subscriptionPublicationsNote+" "+refresh),
				propsheet.Note(subscriptionConnectionNote))
			apply := func(ctx context.Context) error {
				names, err := identifierList("Publications", pubs.Value())
				if err != nil {
					return err
				}
				if pubs.Dirty() && len(names) == 0 {
					// Before the connection is written: the two are one Apply.
					return errors.New("name at least one publication (Publications)")
				}
				conninfo, password, reconnect, err := conn.changed()
				if err != nil {
					return err
				}
				ref := sc.Server.DatabaseRef(dbName).SubscriptionRef(name)
				if reconnect {
					if err := ref.SetConnection(ctx, conninfo, password); err != nil {
						return err
					}
				}
				if pubs.Dirty() {
					if err := ref.SetPublications(ctx, names, pgmo.SubscriptionRefresh{Skip: !s.Enabled}); err != nil {
						return err
					}
				}
				// Last: the role may not alter it once it is another's.
				if to, ok := picker.ChangedTo(); ok {
					return ref.SetOwner(ctx, to)
				}
				return nil
			}
			return ownerGated(sc, propsheet.NewForm(rows...), apply, s.Owner)
		},
	}
}

func pageSubscriptionOptions(sc *db.ServerConn, find func(context.Context) (*pgmo.Subscription, error), dbName, name string) propPage {
	return propPage{
		title: "Options",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			s, err := find(ctx)
			if err != nil {
				return nil, nil, err
			}
			enabled := propsheet.Check("Enabled", s.Enabled)
			slot := propsheet.Text("Slot name", s.SlotName, 30)
			options := newSubOptionRows(s, gate.FactsOf(sc).Version, false)
			rows := []propsheet.Row{
				propsheet.Section("State"),
				enabled,
				slot,
				propsheet.Note("The slot is the publisher's; blank is none (NONE), and a subscription without one cannot be enabled. " +
					"The slot, Two-phase and Failover change only while it is disabled: untick Enabled, apply, then tick it again."),
				propsheet.Section("Options"),
			}
			rows = append(rows, options.rows()...)
			if options.twoPhase == nil {
				rows = append(rows, propsheet.Static("Two-phase", s.TwoPhaseState))
			}
			if s.SkipLSN != 0 {
				rows = append(rows, propsheet.Static("Skip LSN", s.SkipLSN.String()))
			}
			// 19's options; WALReceiverTimeout is "" before.
			if s.WALReceiverTimeout != "" {
				rows = append(rows,
					propsheet.Static("Retain dead tuples", subscriptionRetention(s)),
					propsheet.Static("WAL receiver timeout", subscriptionReceiverTimeout(s)))
			}
			apply := func(ctx context.Context) error {
				ref := sc.Server.DatabaseRef(dbName).SubscriptionRef(name)
				c := options.changes()
				if slot.Dirty() {
					c.SlotName = new(strings.TrimSpace(slot.Value()))
				}
				// Disabled before the options, enabled after them: some change
				// only while it is disabled.
				if enabled.Dirty() && !enabled.Checked() {
					if err := ref.Disable(ctx); err != nil {
						return err
					}
				}
				if err := ref.Alter(ctx, c); err != nil {
					return err
				}
				if enabled.Dirty() && enabled.Checked() {
					return ref.Enable(ctx)
				}
				return nil
			}
			return ownerGated(sc, propsheet.NewForm(rows...), apply, s.Owner)
		},
	}
}

// subscriptionTableColumns are the subscription's Tables grid's columns.
var subscriptionTableColumns = []string{"Table", "State", "LSN"}

// subscriptionSequenceColumns are the Sequences grid's columns.
var subscriptionSequenceColumns = []string{"Sequence", "State", "LSN"}

// subscriptionTableRows is a grid row per relation: its name, state and the
// position of its last state change.
func subscriptionTableRows(ts []*pgmo.SubscriptionTable) [][]string {
	return slicex.Map(ts, func(t *pgmo.SubscriptionTable) []string {
		return []string{t.Schema + "." + t.Name, t.State.String(), lsnText(t.LSN)}
	})
}

// splitSubscriptionRelations separates a subscription's tables from its
// sequences (19), which pg_subscription_rel lists together.
func splitSubscriptionRelations(rs []*pgmo.SubscriptionTable) (tables, sequences []*pgmo.SubscriptionTable) {
	for _, r := range rs {
		if r.Kind == pgmo.RelationSequence {
			sequences = append(sequences, r)
		} else {
			tables = append(tables, r)
		}
	}
	return tables, sequences
}

// subscriptionStateSummary counts the relations by state, in the states' order
// of progress: "2 ready, 1 data copy"; "" for none.
func subscriptionStateSummary(ts []*pgmo.SubscriptionTable) string {
	counts := map[pgmo.SubscriptionTableState]int{}
	for _, t := range ts {
		counts[t.State]++
	}
	var parts []string
	for _, st := range []pgmo.SubscriptionTableState{pgmo.SubscriptionTableReady, pgmo.SubscriptionTableSynchronized,
		pgmo.SubscriptionTableFinishedCopy, pgmo.SubscriptionTableDataCopy, pgmo.SubscriptionTableInit} {
		if n := counts[st]; n > 0 {
			parts = append(parts, strconv.Itoa(n)+" "+st.String())
			delete(counts, st)
		}
	}
	// A state a later server adds, by its code.
	other := 0
	for _, n := range counts {
		other += n
	}
	if other > 0 {
		parts = append(parts, strconv.Itoa(other)+" other")
	}
	return strings.Join(parts, ", ")
}

func pageSubscriptionTables(find func(context.Context) (*pgmo.Subscription, error)) propPage {
	return propPage{
		title: "Tables",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			s, err := find(ctx)
			if err != nil {
				return nil, nil, err
			}
			rels, err := s.Tables(ctx)
			if err != nil {
				return nil, nil, err
			}
			return subscriptionTablesForm(rels), nil, nil
		},
	}
}

// subscriptionTablesForm is the Tables page: the tables, and a section for
// the sequences where there are any.
func subscriptionTablesForm(rels []*pgmo.SubscriptionTable) *propsheet.Form {
	tables, sequences := splitSubscriptionRelations(rels)
	height := 14
	if len(sequences) > 0 {
		height = 8
	}
	grid := controls.NewDataGrid()
	grid.SetData(subscriptionTableColumns, subscriptionTableRows(tables))
	f := propsheet.NewForm(
		propsheet.Section("Tables: "+strconv.Itoa(len(tables))),
		propsheet.NewGridRow(grid, height),
	)
	if len(rels) == 0 {
		f.Add(propsheet.Note("No table yet: created with connect = false, or its publications publish none; Refresh Publications, on its menu, reads them."))
		return f
	}
	if len(tables) > 0 {
		f.Add(propsheet.Static("States", subscriptionStateSummary(tables)))
		f.Add(propsheet.Note("A table is ready once its initial copy is done and the apply worker has taken it over; the Replication Dashboard shows the workers."))
	}
	if len(sequences) > 0 {
		grid := controls.NewDataGrid()
		grid.SetData(subscriptionSequenceColumns, subscriptionTableRows(sequences))
		f.Add(propsheet.Section("Sequences: " + strconv.Itoa(len(sequences))))
		f.Add(propsheet.NewGridRow(grid, 6))
		f.Add(propsheet.Static("Sequence states", subscriptionStateSummary(sequences)))
		f.Add(propsheet.Note("A sequence is ready once its value has been copied. Later changes on the publisher are not replicated; Refresh Sequences, on its menu, copies the values again."))
	}
	return f
}

// showSubscriptionPropertiesFor opens Subscription Properties. Its folder is
// relisted after a write: a disabled one is dimmed there.
func (a *App) showSubscriptionPropertiesFor(sc *db.ServerConn, dbName, name string) {
	a.propDialog().showReloading(sc, dbName, "Subscription Properties", "Subscription: "+name, "Database: "+dbName,
		func() []propPage { return subscriptionPropPages(sc, dbName, name) },
		folderOf(dbName, NodeSubscriptions))
}
