package datastore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Origins of a watch list change.
const (
	OriginCLI     = "cli"
	OriginMCP     = "mcp"
	OriginScanner = "scanner"
	OriginExpiry  = "expiry"
)

// WatchEntry is one instrument under watch (PL-03). Detectors holds the
// detector specifications as a JSON array; the watch package parses it.
type WatchEntry struct {
	ID         string   `json:"id"`
	Instrument string   `json:"instrument"`
	Detectors  string   `json:"-"`
	Source     string   `json:"source"`
	Note       string   `json:"note,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Held       bool     `json:"held"`
	Paused     bool     `json:"paused"`
	AddedMS    int64    `json:"added_ms"`
	ExpiresMS  int64    `json:"expires_ms,omitempty"`
	UpdatedMS  int64    `json:"updated_ms"`
	LastPassMS int64    `json:"last_pass_ms,omitempty"`
	LastError  string   `json:"last_error,omitempty"`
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
	AckedMS    int64  `json:"acked_ms,omitempty"`
	AckOrigin  string `json:"ack_origin,omitempty"`
	AckNote    string `json:"ack_note,omitempty"`
}

// WatchChange is one logged change to the watch list or its events.
type WatchChange struct {
	ID     int64           `json:"id"`
	TsMS   int64           `json:"ts_ms"`
	Origin string          `json:"origin"`
	Action string          `json:"action"`
	Entry  string          `json:"entry"`
	Detail json.RawMessage `json:"detail"`
}

// WatchFilter selects events after a cursor, oldest first.
type WatchFilter struct {
	After      int64
	Since      int64
	Severity   string
	Instrument string
	Kind       string
	Unacked    bool
	Limit      int
}

// ErrWatchExists refuses to replace an entry implicitly.
var ErrWatchExists = errors.New("a watch entry with this ID exists")

const watchColumns = `id, instrument, detectors, source, note, tags, held, paused, added_ms, expires_ms, updated_ms, last_pass_ms, last_error`

func scanWatch(row interface{ Scan(...any) error }) (WatchEntry, error) {
	var e WatchEntry
	var tags string
	err := row.Scan(&e.ID, &e.Instrument, &e.Detectors, &e.Source, &e.Note, &tags, &e.Held, &e.Paused, &e.AddedMS, &e.ExpiresMS, &e.UpdatedMS, &e.LastPassMS, &e.LastError)
	if err == nil && tags != "" && tags != "[]" {
		if json.Unmarshal([]byte(tags), &e.Tags) != nil {
			e.Tags = nil
		}
	}
	return e, err
}

// logChange appends to the change log.
func logChange(ctx context.Context, x execer, at int64, origin, action, entry string, detail any) error {
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = x.ExecContext(ctx, "INSERT INTO watch_changes(ts_ms, origin, action, entry, detail) VALUES(?,?,?,?,?)", at, origin, action, entry, string(raw))
	return err
}

func validOrigin(origin string) error {
	switch origin {
	case OriginCLI, OriginMCP, OriginScanner, OriginExpiry:
		return nil
	}
	return fmt.Errorf("unknown change origin %q", origin)
}

// AddWatchEntry stores a new entry, or replaces one with the same ID when
// replace is set, and logs the change. The detectors' states are kept by
// entry ID, so an unchanged detector goes on. It reports whether an entry
// was replaced.
func (s *Store) AddWatchEntry(ctx context.Context, e WatchEntry, replace bool, origin string) (bool, error) {
	if err := validOrigin(origin); err != nil {
		return false, err
	}
	tags, err := json.Marshal(e.Tags)
	if err != nil || e.Tags == nil {
		tags = []byte("[]")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var previous string
	err = tx.QueryRowContext(ctx, "SELECT source FROM watch_entries WHERE id=?", e.ID).Scan(&previous)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return false, err
	case !replace:
		return false, ErrWatchExists
	}
	if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO watch_entries("+watchColumns+") VALUES(?,?,?,?,?,?,?,?,?,?,?,0,'')",
		e.ID, e.Instrument, e.Detectors, e.Source, e.Note, string(tags), e.Held, e.Paused, e.AddedMS, e.ExpiresMS, e.UpdatedMS); err != nil {
		return false, err
	}
	action := "add"
	if previous != "" {
		action = "replace"
	}
	detail := map[string]any{"instrument": e.Instrument, "detectors": json.RawMessage(e.Detectors), "source": e.Source, "held": e.Held}
	if e.ExpiresMS > 0 {
		detail["expires_ms"] = e.ExpiresMS
	}
	if e.Note != "" {
		detail["note"] = e.Note
	}
	if len(e.Tags) > 0 {
		detail["tags"] = e.Tags
	}
	if previous != "" {
		detail["replaced_source"] = previous
	}
	if err = logChange(ctx, tx, e.UpdatedMS, origin, action, e.ID, detail); err != nil {
		return false, err
	}
	return previous != "", tx.Commit()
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

// WatchEntryByID reads one entry.
func (s *Store) WatchEntryByID(ctx context.Context, id string) (WatchEntry, bool, error) {
	e, err := scanWatch(s.db.QueryRowContext(ctx, "SELECT "+watchColumns+" FROM watch_entries WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return e, false, nil
	}
	return e, err == nil, err
}

// RemoveWatchEntry deletes an entry, logs it and reports whether it existed.
func (s *Store) RemoveWatchEntry(ctx context.Context, id, origin string, now time.Time) (bool, error) {
	if err := validOrigin(origin); err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	e, err := scanWatch(tx.QueryRowContext(ctx, "SELECT "+watchColumns+" FROM watch_entries WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM watch_entries WHERE id=?", id); err != nil {
		return false, err
	}
	if err = logChange(ctx, tx, now.UnixMilli(), origin, "remove", id, map[string]any{"instrument": e.Instrument, "detectors": json.RawMessage(e.Detectors), "source": e.Source}); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// PauseWatchEntry pauses or resumes an entry, logs it and reports whether
// it exists.
func (s *Store) PauseWatchEntry(ctx context.Context, id string, paused bool, origin string, now time.Time) (bool, error) {
	if err := validOrigin(origin); err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, "UPDATE watch_entries SET paused=?, updated_ms=? WHERE id=?", paused, now.UnixMilli(), id)
	if err != nil {
		return false, err
	}
	if n, err := r.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	action := "resume"
	if paused {
		action = "pause"
	}
	if err = logChange(ctx, tx, now.UnixMilli(), origin, action, id, map[string]any{}); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// AckWatchEvents marks events as handled, with a note, and logs it. Events
// already acknowledged keep their first acknowledgment. It returns the IDs
// acknowledged now.
func (s *Store) AckWatchEvents(ctx context.Context, ids []int64, note, origin string, now time.Time) ([]int64, error) {
	if err := validOrigin(origin); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	at := now.UnixMilli()
	done := []int64{}
	for _, id := range ids {
		r, err := tx.ExecContext(ctx, "UPDATE watch_events SET acked_ms=?, ack_origin=?, ack_note=? WHERE id=? AND acked_ms=0", at, origin, note, id)
		if err != nil {
			return nil, err
		}
		if n, err := r.RowsAffected(); err != nil {
			return nil, err
		} else if n > 0 {
			done = append(done, id)
		}
	}
	if len(done) > 0 {
		detail := map[string]any{"events": done}
		if note != "" {
			detail["note"] = note
		}
		if err = logChange(ctx, tx, at, origin, "ack", "", detail); err != nil {
			return nil, err
		}
	}
	return done, tx.Commit()
}

// WatchChanges returns the logged changes from since, newest first.
func (s *Store) WatchChanges(ctx context.Context, since int64, limit int) ([]WatchChange, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, ts_ms, origin, action, entry, detail FROM watch_changes WHERE ts_ms>=? ORDER BY id DESC LIMIT ?", since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WatchChange{}
	for rows.Next() {
		var c WatchChange
		var detail string
		if err := rows.Scan(&c.ID, &c.TsMS, &c.Origin, &c.Action, &c.Entry, &detail); err != nil {
			return nil, err
		}
		c.Detail = json.RawMessage(detail)
		if !json.Valid(c.Detail) {
			c.Detail = json.RawMessage("{}")
		}
		out = append(out, c)
	}
	return out, rows.Err()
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
	q := "SELECT id, ts_ms, entry, instrument, detector, kind, severity, message, data, dedupe, acked_ms, ack_origin, ack_note FROM watch_events WHERE id>? AND ts_ms>=?"
	args := []any{f.After, f.Since}
	if f.Unacked {
		q += " AND acked_ms=0"
	}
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
		if err := rows.Scan(&e.ID, &e.TsMS, &e.Entry, &e.Instrument, &e.Detector, &e.Kind, &e.Severity, &e.Message, &e.Data, &e.Key, &e.AckedMS, &e.AckOrigin, &e.AckNote); err != nil {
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
	rows, err := tx.QueryContext(ctx, "SELECT id, instrument, expires_ms FROM watch_entries WHERE expires_ms>0 AND expires_ms<=?", at)
	if err != nil {
		return nil, err
	}
	type gone struct {
		id, inst string
		at       int64
	}
	var removed []gone
	for rows.Next() {
		var g gone
		if err := rows.Scan(&g.id, &g.inst, &g.at); err != nil {
			rows.Close()
			return nil, err
		}
		removed = append(removed, g)
		expired = append(expired, g.id)
	}
	rows.Close()
	for _, g := range removed {
		if err := logChange(ctx, tx, at, OriginExpiry, "expire", g.id, map[string]any{"instrument": g.inst, "expires_ms": g.at}); err != nil {
			return nil, err
		}
	}
	for _, st := range []struct {
		q   string
		arg int64
	}{
		{"DELETE FROM watch_entries WHERE expires_ms>0 AND expires_ms<=?", at},
		{"DELETE FROM watch_events WHERE ts_ms<?", at - keepEvents.Milliseconds()},
		{"DELETE FROM watch_changes WHERE ts_ms<?", at - keepEvents.Milliseconds()},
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
