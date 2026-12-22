package datastore

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// WatchEntry is one instrument under watch (PL-03). Detectors holds the
// detector specifications as a JSON array; the watch package parses it.
type WatchEntry struct {
	ID         string `json:"id"`
	Instrument string `json:"instrument"`
	Detectors  string `json:"-"`
	Source     string `json:"source"`
	Note       string `json:"note,omitempty"`
	Held       bool   `json:"held"`
	Paused     bool   `json:"paused"`
	AddedMS    int64  `json:"added_ms"`
	ExpiresMS  int64  `json:"expires_ms,omitempty"`
	UpdatedMS  int64  `json:"updated_ms"`
	LastPassMS int64  `json:"last_pass_ms,omitempty"`
	LastError  string `json:"last_error,omitempty"`
}

// WatchAlert is a candidate event. It becomes an event unless the same
// deduplication key fired less than Cooldown ago.
type WatchAlert struct {
	Entry, Instrument, Detector, Kind, Severity, Message, Data, Key string
	Cooldown                                                        time.Duration
}

// WatchEvent is one recorded event; ID is the cursor.
type WatchEvent struct {
	ID         int64  `json:"id"`
	TsMS       int64  `json:"ts_ms"`
	Entry      string `json:"entry"`
	Instrument string `json:"instrument"`
	Detector   string `json:"detector"`
	Kind       string `json:"kind"`
	Severity   string `json:"severity"`
	Message    string `json:"message"`
	Data       string `json:"-"`
	Key        string `json:"dedupe_key"`
}

// WatchFilter selects events after a cursor, oldest first.
type WatchFilter struct {
	After      int64
	Since      int64
	Severity   string
	Instrument string
	Kind       string
	Limit      int
}

// ErrWatchExists refuses to replace an entry implicitly.
var ErrWatchExists = errors.New("a watch entry with this ID exists")

const watchColumns = `id, instrument, detectors, source, note, held, paused, added_ms, expires_ms, updated_ms, last_pass_ms, last_error`

func scanWatch(row interface{ Scan(...any) error }) (WatchEntry, error) {
	var e WatchEntry
	err := row.Scan(&e.ID, &e.Instrument, &e.Detectors, &e.Source, &e.Note, &e.Held, &e.Paused, &e.AddedMS, &e.ExpiresMS, &e.UpdatedMS, &e.LastPassMS, &e.LastError)
	return e, err
}

// AddWatchEntry stores a new entry, or replaces one with the same ID when
// replace is set. The pass state of a replaced entry restarts.
func (s *Store) AddWatchEntry(ctx context.Context, e WatchEntry, replace bool) error {
	verb := "INSERT"
	if replace {
		verb = "INSERT OR REPLACE"
	}
	_, err := s.db.ExecContext(ctx, verb+" INTO watch_entries("+watchColumns+") VALUES(?,?,?,?,?,?,?,?,?,?,0,'')",
		e.ID, e.Instrument, e.Detectors, e.Source, e.Note, e.Held, e.Paused, e.AddedMS, e.ExpiresMS, e.UpdatedMS)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return ErrWatchExists
	}
	return err
}

// WatchEntries lists every entry by ID, expired ones included.
func (s *Store) WatchEntries(ctx context.Context) ([]WatchEntry, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+watchColumns+" FROM watch_entries ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WatchEntry
	for rows.Next() {
		e, err := scanWatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RemoveWatchEntry deletes an entry and reports whether it existed.
func (s *Store) RemoveWatchEntry(ctx context.Context, id string) (bool, error) {
	r, err := s.db.ExecContext(ctx, "DELETE FROM watch_entries WHERE id=?", id)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n > 0, err
}

// PauseWatchEntry pauses or resumes an entry and reports whether it exists.
func (s *Store) PauseWatchEntry(ctx context.Context, id string, paused bool, now time.Time) (bool, error) {
	r, err := s.db.ExecContext(ctx, "UPDATE watch_entries SET paused=?, updated_ms=? WHERE id=?", paused, now.UnixMilli(), id)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n > 0, err
}

// WatchPassed records an entry's last pass and its error, empty when sound.
func (s *Store) WatchPassed(ctx context.Context, id string, at time.Time, failure string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE watch_entries SET last_pass_ms=?, last_error=? WHERE id=?", at.UnixMilli(), failure, id)
	return err
}

// RecordWatch turns the alerts into events in one transaction, skipping a
// key that fired less than its cooldown ago, and returns the new events.
func (s *Store) RecordWatch(ctx context.Context, alerts []WatchAlert, now time.Time) ([]WatchEvent, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	at := now.UnixMilli()
	var out []WatchEvent
	for _, a := range alerts {
		var last int64
		err := tx.QueryRowContext(ctx, "SELECT at_ms FROM watch_fired WHERE key=?", a.Key).Scan(&last)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return nil, err
		case at-last < a.Cooldown.Milliseconds():
			continue
		}
		data := a.Data
		if data == "" {
			data = "{}"
		}
		r, err := tx.ExecContext(ctx, "INSERT INTO watch_events(ts_ms, entry, instrument, detector, kind, severity, message, data, dedupe) VALUES(?,?,?,?,?,?,?,?,?)",
			at, a.Entry, a.Instrument, a.Detector, a.Kind, a.Severity, a.Message, data, a.Key)
		if err != nil {
			return nil, err
		}
		id, err := r.LastInsertId()
		if err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO watch_fired(key, at_ms) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET at_ms=excluded.at_ms", a.Key, at); err != nil {
			return nil, err
		}
		out = append(out, WatchEvent{ID: id, TsMS: at, Entry: a.Entry, Instrument: a.Instrument, Detector: a.Detector, Kind: a.Kind, Severity: a.Severity, Message: a.Message, Data: data, Key: a.Key})
	}
	return out, tx.Commit()
}

// WatchEvents returns the events after f.After, oldest first.
func (s *Store) WatchEvents(ctx context.Context, f WatchFilter) ([]WatchEvent, error) {
	q := "SELECT id, ts_ms, entry, instrument, detector, kind, severity, message, data, dedupe FROM watch_events WHERE id>? AND ts_ms>=?"
	args := []any{f.After, f.Since}
	for _, c := range []struct{ col, v string }{{"severity", f.Severity}, {"instrument", f.Instrument}, {"kind", f.Kind}} {
		if c.v != "" {
			q += " AND " + c.col + "=?"
			args = append(args, c.v)
		}
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	q += " ORDER BY id LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WatchEvent
	for rows.Next() {
		var e WatchEvent
		if err := rows.Scan(&e.ID, &e.TsMS, &e.Entry, &e.Instrument, &e.Detector, &e.Kind, &e.Severity, &e.Message, &e.Data, &e.Key); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// LastWatchEvent is the highest event ID ever given, 0 before the first:
// IDs are never reused, even after pruning, so a cursor stays valid.
func (s *Store) LastWatchEvent(ctx context.Context) (int64, error) {
	var id sql.NullInt64
	err := s.db.QueryRowContext(ctx, "SELECT max(seq) FROM sqlite_sequence WHERE name='watch_events'").Scan(&id)
	return id.Int64, err
}

// WatchState reads a detector state value.
func (s *Store) WatchState(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM watch_state WHERE key=?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// SetWatchState writes detector state values in one transaction.
func (s *Store) SetWatchState(ctx context.Context, values map[string]string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range values {
		if _, err := tx.ExecContext(ctx, "INSERT INTO watch_state(key, value, updated_ms) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_ms=excluded.updated_ms", k, v, now.UnixMilli()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PruneWatch removes expired entries, events older than keepEvents, and
// deduplication keys and detector state older than keepKeys.
func (s *Store) PruneWatch(ctx context.Context, now time.Time, keepEvents, keepKeys time.Duration) (expired []string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	at := now.UnixMilli()
	rows, err := tx.QueryContext(ctx, "SELECT id FROM watch_entries WHERE expires_ms>0 AND expires_ms<=?", at)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		expired = append(expired, id)
	}
	rows.Close()
	for _, st := range []struct {
		q   string
		arg int64
	}{
		{"DELETE FROM watch_entries WHERE expires_ms>0 AND expires_ms<=?", at},
		{"DELETE FROM watch_events WHERE ts_ms<?", at - keepEvents.Milliseconds()},
		{"DELETE FROM watch_fired WHERE at_ms<?", at - keepKeys.Milliseconds()},
		// A pass rewrites the state of every active detector.
		{"DELETE FROM watch_state WHERE updated_ms<?", at - keepKeys.Milliseconds()},
	} {
		if _, err := tx.ExecContext(ctx, st.q, st.arg); err != nil {
			return nil, err
		}
	}
	return expired, tx.Commit()
}

// WatchCounts summarizes the watch tables for data stats.
type WatchCounts struct {
	Entries int `json:"entries"`
	Events  int `json:"events"`
}

// WatchTotals counts entries and events.
func (s *Store) WatchTotals(ctx context.Context) (WatchCounts, error) {
	var c WatchCounts
	err := s.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM watch_entries), (SELECT count(*) FROM watch_events)").Scan(&c.Entries, &c.Events)
	return c, err
}
