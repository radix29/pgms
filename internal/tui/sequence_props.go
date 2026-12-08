package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/widgets"
)

// sequence_props.go is Sequence Properties (P8.5a), after gossms 765e0891e2a3
// (sequence_props.go): General (the owner and every ALTER SEQUENCE option —
// AS, START, INCREMENT, MINVALUE, MAXVALUE, CACHE, CYCLE — and Restart with),
// Privileges and Comment. The name and schema are not edited here: Rename and
// Move to Schema are the tree's (P8.7).
//
// A sequence a column owns (serial, identity) keeps its table's owner — the
// server refuses another (55000) — so its Owner is static; its options are
// alterable (an identity column's too, probed on pg15 and pg18).

// sequenceTypes are the data types a sequence takes (AS), in size order.
var sequenceTypes = []string{"smallint", "integer", "bigint"}

// sequenceRange is the range a sequence of type dt holds; ok is false for a
// type pgMS does not know, whose range the server judges.
func sequenceRange(dt string) (lo, hi int64, ok bool) {
	switch dt {
	case "smallint":
		return math.MinInt16, math.MaxInt16, true
	case "integer":
		return math.MinInt32, math.MaxInt32, true
	case "bigint":
		return math.MinInt64, math.MaxInt64, true
	}
	return 0, 0, false
}

// sequenceValue validates one value row: a whole number within the range of the
// data type typeOf names (the page's Data type row, read at validation). blank
// allows an empty row (Restart with); nonZero refuses 0 (Increment by).
func sequenceValue(r *propsheet.TextRow, blank, nonZero bool, typeOf func() string) {
	// Signed: a sequence can go negative. The kind filters keys to digits and a
	// leading minus, and right-aligns the row as Int rows are.
	r.SetInputKind(widgets.InputInteger)
	r.SetValidate(func(v string) error {
		v = strings.TrimSpace(v)
		if v == "" && blank {
			return nil
		}
		what := strings.ToLower(r.Label())
		n, err := strconv.ParseInt(v, 10, 64)
		lo, hi, known := sequenceRange(typeOf())
		switch {
		case known && (err != nil || n < lo || n > hi):
			return fmt.Errorf("%s must be a whole number from %d to %d (%s)", what, lo, hi, typeOf())
		case err != nil:
			return fmt.Errorf("%s must be a whole number", what)
		case nonZero && n == 0:
			return fmt.Errorf("%s cannot be zero", what)
		}
		return nil
	})
}

// sequenceLastValue is the Last value row's text: the value last handed out,
// or why there is none to show.
func sequenceLastValue(ctx context.Context, s *pgmo.Sequence) (string, error) {
	v, called, err := s.LastValue(ctx)
	switch {
	case errors.Is(err, pgmo.ErrDefinitionHidden):
		return "(not readable: needs SELECT or USAGE on the sequence)", nil
	case errors.Is(err, pgmo.ErrUnsupported):
		return "(not readable from this session)", nil
	case err != nil:
		return "", err
	case !called:
		return "(none since created or restarted)", nil
	}
	return strconv.FormatInt(v, 10), nil
}

// sequenceOwnedBy is the Owned by row's text.
func sequenceOwnedBy(s *pgmo.Sequence) string {
	if !s.IsOwned() {
		return "(none)"
	}
	return s.OwnedBy.QualifiedName() + "." + pgsql.QuoteIdent(s.OwnedByColumn)
}

func sequencePropPages(sc *db.ServerConn, dbName, schema, name string) []propPage {
	return []propPage{
		pageSequenceGeneral(sc, dbName, schema, name),
		pageSequencePrivileges(sc, dbName, schema, name),
		pageSequenceComment(sc, dbName, schema, name),
	}
}

func findSequence(ctx context.Context, sc *db.ServerConn, dbName, schema, name string) (*pgmo.Sequence, error) {
	return sc.Server.DatabaseRef(dbName).SequenceByName(ctx, schema, name)
}

// sequenceRows are the General page's editable rows.
type sequenceRows struct {
	owner                                       *propsheet.PreservingSelectRow
	dataType                                    *propsheet.SelectRow
	start, increment, minValue, maxValue, cache *propsheet.TextRow
	restart                                     *propsheet.TextRow
	cycle                                       *propsheet.CheckRow
}

func pageSequenceGeneral(sc *db.ServerConn, dbName, schema, name string) propPage {
	return propPage{
		title: "General",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			s, err := findSequence(ctx, sc, dbName, schema, name)
			if err != nil {
				return nil, nil, err
			}
			roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
			if err != nil {
				return nil, nil, err
			}
			last, err := sequenceLastValue(ctx, s)
			if err != nil {
				return nil, nil, err
			}

			var r sequenceRows
			owner, picker := ownerRow(s.Owner, roles, !s.IsSystem && !s.IsOwned())
			r.owner = picker
			types := sequenceTypes
			if !slices.Contains(types, s.DataType) {
				types = append(slices.Clone(types), s.DataType)
			}
			r.dataType = propsheet.Select("Data type", types, slices.Index(types, s.DataType))
			typeOf := r.dataType.Value
			num := func(label string, v int64, blank, nonZero bool) *propsheet.TextRow {
				text := ""
				if !blank {
					text = strconv.FormatInt(v, 10)
				}
				row := propsheet.Text(label, text, 22)
				sequenceValue(row, blank, nonZero, typeOf)
				return row
			}
			r.start = num("Start value", s.Start, false, false)
			r.increment = num("Increment by", s.Increment, false, true)
			r.minValue = num("Minimum value", s.MinValue, false, false)
			r.maxValue = num("Maximum value", s.MaxValue, false, false)
			r.cache = propsheet.Int("Cache", s.Cache, 1, math.MaxInt64, "values")
			r.cycle = propsheet.Check("Cycle", s.Cycle)
			r.restart = num("Restart with", 0, true, false)
			followTypeBounds(&r)

			rows := []propsheet.Row{
				propsheet.Section("Sequence"),
				propsheet.Static("Name", s.Name),
				propsheet.Static("Schema", s.Schema),
				propsheet.Static("OID", strconv.FormatUint(uint64(s.OID), 10)),
				owner,
				propsheet.Static("Persistence", s.Persistence.String()),
				propsheet.Static("Owned by", sequenceOwnedBy(s)),
				propsheet.Static("Identity", boolStr(s.Identity)),
			}
			rows = append(rows, extensionRows(s.Origin)...)
			if s.IsOwned() {
				rows = append(rows, propsheet.Note("A sequence a column owns has its table's owner."))
			}
			rows = append(rows,
				propsheet.Section("Values"),
				r.dataType,
				r.start,
				r.increment,
				r.minValue,
				r.maxValue,
				r.cache,
				r.cycle,
				propsheet.Static("Last value", last),
				r.restart,
				propsheet.Note("Restart with sets the value the next nextval returns; it does not change the start value. Leave it blank to keep the sequence where it is."),
			)
			f := propsheet.NewForm(rows...)

			apply := func(ctx context.Context) error {
				q := sc.Server.DatabaseRef(dbName).SequenceRef(schema, name)
				ch, err := sequenceChangesFrom(r)
				if err != nil {
					return err
				}
				if err := q.Alter(ctx, ch); err != nil {
					return err
				}
				if r.owner != nil {
					if to, ok := r.owner.ChangedTo(); ok {
						return q.SetOwner(ctx, to)
					}
				}
				return nil
			}
			return ownerGated(sc, f, apply, s.Owner)
		},
	}
}

// followTypeBounds makes the Minimum and Maximum rows follow a Data type
// change where they sit on the old type's bound, as ALTER SEQUENCE … AS does
// for a bound left at its type's default: without it a bigint sequence moved
// to integer keeps a maximum integer cannot hold, and the page refuses it. A
// bound set to anything else is left for the user (and the validator).
func followTypeBounds(r *sequenceRows) {
	prev := r.dataType.Value()
	r.dataType.SetOnChange(func(to string) {
		oldLo, oldHi, okOld := sequenceRange(prev)
		newLo, newHi, okNew := sequenceRange(to)
		prev = to
		if !okOld || !okNew {
			return
		}
		follow := func(row *propsheet.TextRow, old, now int64) {
			if n, err := row.IntValue(); err == nil && n == old {
				row.Edit(strconv.FormatInt(now, 10))
			}
		}
		follow(r.minValue, oldLo, newLo)
		follow(r.maxValue, oldHi, newHi)
	})
}

// sequenceChangesFrom reads the General page's edited rows into one ALTER
// SEQUENCE. A row left as loaded stays nil, so the statement names only what
// changed. The rows' validators have run (Form.Validate).
func sequenceChangesFrom(r sequenceRows) (pgmo.SequenceChanges, error) {
	var ch pgmo.SequenceChanges
	var firstErr error
	num := func(row *propsheet.TextRow) *int64 {
		if !row.Dirty() || strings.TrimSpace(row.Value()) == "" {
			return nil
		}
		n, err := row.IntValue()
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", strings.ToLower(row.Label()), err)
		}
		return &n
	}
	if r.dataType.Dirty() {
		ch.DataType = r.dataType.Value()
	}
	ch.Start = num(r.start)
	ch.Increment = num(r.increment)
	ch.MinValue = num(r.minValue)
	ch.MaxValue = num(r.maxValue)
	ch.Cache = num(r.cache)
	ch.Restart = num(r.restart)
	if r.cycle.Dirty() {
		ch.Cycle = new(r.cycle.Checked())
	}
	return ch, firstErr
}

func pageSequencePrivileges(sc *db.ServerConn, dbName, schema, name string) propPage {
	return propPage{
		title: "Privileges",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			s, err := findSequence(ctx, sc, dbName, schema, name)
			if err != nil {
				return nil, nil, err
			}
			roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
			if err != nil {
				return nil, nil, err
			}
			d := sc.Server.DatabaseRef(dbName)
			sec := d.SequenceRef(schema, name).Securable()
			f, apply := buildPrivilegesForm(roles, pgmo.SecurableSequence.Privileges(), s.Privileges, s.PrivilegesDefault,
				func(ctx context.Context, c pgmo.PrivilegeChange) error { return d.ApplyPrivileges(ctx, sec, c) })
			return privilegesGated(sc, f, apply, s.Owner, s.Privileges)
		},
	}
}

func pageSequenceComment(sc *db.ServerConn, dbName, schema, name string) propPage {
	return propPage{
		title: "Comment",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			s, err := findSequence(ctx, sc, dbName, schema, name)
			if err != nil {
				return nil, nil, err
			}
			f, apply := commentForm(s.Comment, func(ctx context.Context, text string) error {
				return sc.Server.DatabaseRef(dbName).SequenceRef(schema, name).SetComment(ctx, text)
			})
			return ownerGated(sc, f, apply, s.Owner)
		},
	}
}

// showSequencePropertiesFor opens Sequence Properties.
func (a *App) showSequencePropertiesFor(sc *db.ServerConn, dbName, schema, name string) {
	a.propDialog().show(sc, dbName, "Sequence Properties", "Sequence: "+pgsql.QualifiedName(schema, name), "Database: "+dbName,
		func() []propPage { return sequencePropPages(sc, dbName, schema, name) })
}
