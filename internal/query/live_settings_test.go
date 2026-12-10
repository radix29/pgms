//go:build livedb

package query

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// TestLiveSettings: Open reads the settings, Set applies one through
// set_config and reads them back, a bad value is the server's error and
// changes nothing, a script's own SET shows after the run, and Set is
// refused inside a transaction block.
func TestLiveSettings(t *testing.T) {
	s := liveSession(t)
	ctx := context.Background()
	st, ok := s.Settings()
	if !ok || st.StatementTimeout == "" || !slices.Contains(st.Schemas, "pg_catalog") {
		t.Fatalf("Settings = %+v, %v", st, ok)
	}
	st, err := s.Set(ctx, SettingStatementTimeout, "90s")
	if err != nil || st.StatementTimeout != "90s" {
		t.Fatalf("Set timeout = %+v, %v", st, err)
	}
	if _, err := s.Set(ctx, SettingStatementTimeout, "soon"); err == nil {
		t.Fatal("a bad timeout was accepted")
	}
	if st, _ := s.Settings(); st.StatementTimeout != "90s" {
		t.Errorf("a refused value changed the timeout to %q", st.StatementTimeout)
	}
	st, err = s.Set(ctx, SettingSearchPath, `"Odd Schema", pg_temp`)
	if err != nil || st.SearchPath != `"Odd Schema", pg_temp` {
		t.Fatalf("Set search_path = %+v, %v", st, err)
	}
	res := s.Execute(ctx, "SET search_path = public; SET statement_timeout = 0")
	if !res.SettingsRead || res.Settings.SearchPath != "public" || res.Settings.StatementTimeout != "0" ||
		!slices.Contains(res.Settings.Schemas, "public") || slices.Contains(res.Settings.Schemas, "Odd Schema") {
		t.Errorf("after the script's SET: %+v (read %v)", res.Settings, res.SettingsRead)
	}
	s.Execute(ctx, "BEGIN")
	if _, err := s.Set(ctx, SettingStatementTimeout, "1s"); !errors.Is(err, ErrTransactionOpen) {
		t.Errorf("Set in a transaction = %v", err)
	}
	if res := s.Execute(ctx, "SELECT 1/0"); res.SettingsRead || res.Tx != TxFailed {
		t.Errorf("a failed transaction's settings were read (%v, %v)", res.SettingsRead, res.Tx)
	}
	s.Execute(ctx, "ROLLBACK")
}

// TestLiveAutocommitOff: a statement opens a block that stays open, a
// statement the server refuses in one (VACUUM) is sent without, and
// transaction control is sent as typed.
func TestLiveAutocommitOff(t *testing.T) {
	s := liveSession(t)
	ctx := context.Background()
	off := WithAutocommit(false)
	if res := s.Execute(ctx, "VACUUM pg_catalog.pg_am", off); res.HasErrors() || res.Tx != TxIdle {
		t.Fatalf("VACUUM: %v, %v", texts(res), res.Tx)
	}
	res := s.Execute(ctx, "CREATE TEMP TABLE ac (a int); INSERT INTO ac VALUES (1)", off)
	if res.HasErrors() || res.Tx != TxActive {
		t.Fatalf("autocommit off left %v: %v", res.Tx, texts(res))
	}
	if got := texts(res); !slices.Equal(got, []string{"CREATE TABLE", "INSERT 0 1"}) {
		t.Errorf("messages = %q, want no BEGIN of pgMS's own", got)
	}
	if res := s.Execute(ctx, "ROLLBACK", off); res.Tx != TxIdle {
		t.Fatalf("ROLLBACK left %v", res.Tx)
	}
	if res := s.Execute(ctx, "SELECT count(*) FROM pg_class WHERE relname = 'ac'", off); res.Tx != TxActive ||
		len(res.Sets) != 1 || res.Sets[0].Rows[0][0] != "0" {
		t.Errorf("the rolled-back table survived, or the SELECT opened no block: %v", res.Tx)
	}
	s.Execute(ctx, "COMMIT", off)
	if res := s.Execute(ctx, "SELECT 1"); res.Tx != TxIdle {
		t.Errorf("autocommit on opened a block: %v", res.Tx)
	}
}
