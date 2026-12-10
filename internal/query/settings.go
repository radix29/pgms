package query

import (
	"context"
	"errors"
	"time"
)

// settings.go is the session settings a query window's toolbar shows and
// sets (P9.8): search_path and statement_timeout, read back from the server
// after every run, since a script's own SET changes them too.

// Settings is what the query window's toolbar shows of its session's
// configuration, as the server reports it.
type Settings struct {
	// SearchPath is current_setting('search_path'), as written ("$user",
	// public).
	SearchPath string

	// StatementTimeout is current_setting('statement_timeout'): "0" for
	// none, otherwise the server's rendering ("30s", "1min").
	StatementTimeout string

	// Schemas is current_schemas(true): the path names resolve through,
	// $user expanded, schemas that do not exist dropped and the implicit
	// pg_catalog (and pg_temp, once the session has one) where the server
	// puts them. IntelliSense resolves the window's bare names through it.
	Schemas []string
}

// Setting names Set accepts.
const (
	SettingSearchPath       = "search_path"
	SettingStatementTimeout = "statement_timeout"
)

// settingsQuery reads Settings. Schema-qualified, so a search_path the user
// set cannot redirect it (docs/db-rules.md).
const settingsQuery = "SELECT pg_catalog.current_setting('search_path'), " +
	"pg_catalog.current_setting('statement_timeout'), pg_catalog.current_schemas(true)"

// settingsTimeout bounds a settings read or write: they touch no table.
const settingsTimeout = 10 * time.Second

// ErrTransactionOpen is Set's refusal inside a transaction block: a failed
// value would fail the user's transaction, and a ROLLBACK would quietly undo
// the setting the toolbar shows.
var ErrTransactionOpen = errors.New("a transaction is open: commit or roll it back first")

// readSettings reads Settings on the session's connection; the caller holds
// busy. A session in a failed transaction answers nothing but ROLLBACK, so
// it is not asked (ok false), nor is a lost one.
func (s *Session) readSettings() (st Settings, ok bool) {
	if s.lost.Load() || TxStatus(s.conn.PgConn().TxStatus()) == TxFailed {
		return Settings{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsTimeout)
	defer cancel()
	if err := s.conn.QueryRow(ctx, settingsQuery).Scan(&st.SearchPath, &st.StatementTimeout, &st.Schemas); err != nil {
		if s.conn.PgConn().IsClosed() {
			s.lost.Store(true)
		}
		return Settings{}, false
	}
	return st, true
}

// Set changes the session-level setting name (SettingSearchPath or
// SettingStatementTimeout) to value, as SET does, through
// set_config($1, $2, false) — a bound value, no quoting — and returns the
// settings as they then are. The server validates value: a bad one is its
// error, and changes nothing. Refused with ErrTransactionOpen inside a
// transaction block.
func (s *Session) Set(ctx context.Context, name, value string) (Settings, error) {
	s.busy.Lock()
	defer s.busy.Unlock()
	if s.lost.Load() {
		return Settings{}, ErrSessionLost
	}
	if TxStatus(s.conn.PgConn().TxStatus()).Open() {
		return Settings{}, ErrTransactionOpen
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, settingsTimeout)
		defer cancel()
	}
	var applied string
	err := s.conn.QueryRow(ctx, "SELECT pg_catalog.set_config($1, $2, false)", name, value).Scan(&applied)
	if s.conn.PgConn().IsClosed() {
		s.lost.Store(true)
	}
	if err != nil {
		return Settings{}, err
	}
	st, ok := s.readSettings()
	if !ok {
		return Settings{}, ErrSessionLost
	}
	return st, nil
}

// Settings reads the session's settings now; ok false when the session is
// lost or its transaction failed. Not while a run is in flight.
func (s *Session) Settings() (Settings, bool) {
	s.busy.Lock()
	defer s.busy.Unlock()
	return s.readSettings()
}
