// Package datastore is the local SQLite store of one OKX environment: public
// candles and ticker snapshots for now, read and filled by the MCP servers,
// the data commands and the daemon. Live and demo never share a file.
package datastore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Env is the environment variable for the store directory.
const Env = "OKX_DATA_DIR"

// appID marks the file as an okx-mcp data store ("OKXD").
const appID = 0x4f4b5844

// migrations[i] upgrades schema version i to i+1. Never edit a released step:
// append a new one.
var migrations = []string{
	`CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID;
CREATE TABLE candles(
 inst TEXT NOT NULL, tf TEXT NOT NULL, open_ms INTEGER NOT NULL,
 open TEXT NOT NULL, high TEXT NOT NULL, low TEXT NOT NULL, close TEXT NOT NULL,
 volume TEXT NOT NULL, quote_volume TEXT NOT NULL, stored_ms INTEGER NOT NULL,
 PRIMARY KEY(inst, tf, open_ms)) WITHOUT ROWID;
CREATE TABLE candle_conflicts(
 inst TEXT NOT NULL, tf TEXT NOT NULL, open_ms INTEGER NOT NULL,
 stored TEXT NOT NULL, received TEXT NOT NULL, source TEXT NOT NULL, seen_ms INTEGER NOT NULL,
 PRIMARY KEY(inst, tf, open_ms, received)) WITHOUT ROWID;
CREATE TABLE legacy_imports(
 inst TEXT NOT NULL, tf TEXT NOT NULL, files INTEGER NOT NULL, candles INTEGER NOT NULL,
 added INTEGER NOT NULL, skipped TEXT NOT NULL, at_ms INTEGER NOT NULL,
 PRIMARY KEY(inst, tf)) WITHOUT ROWID;
CREATE TABLE tickers(
 inst TEXT NOT NULL, ts_ms INTEGER NOT NULL, last TEXT NOT NULL,
 bid TEXT NOT NULL, bid_size TEXT NOT NULL, ask TEXT NOT NULL, ask_size TEXT NOT NULL,
 open24h TEXT NOT NULL, high24h TEXT NOT NULL, low24h TEXT NOT NULL,
 volume24h TEXT NOT NULL, quote_volume24h TEXT NOT NULL,
 PRIMARY KEY(inst, ts_ms)) WITHOUT ROWID;
CREATE INDEX tickers_by_time ON tickers(ts_ms);`,
	// Order journal (PL-08). Rows are private to the account fingerprint and
	// never pruned. Local fields (tag, closes, reason, plan) come from the
	// order tools and labels; the others are observed on OKX.
	`CREATE TABLE journal_orders(
 id INTEGER PRIMARY KEY, account TEXT NOT NULL, kind TEXT NOT NULL CHECK(kind IN ('order','algo')),
 client_id TEXT NOT NULL DEFAULT '', order_id TEXT NOT NULL DEFAULT '',
 instrument TEXT NOT NULL, inst_type TEXT NOT NULL DEFAULT '', tool TEXT NOT NULL DEFAULT '',
 tag TEXT NOT NULL DEFAULT '', okx_tag TEXT NOT NULL DEFAULT '',
 side TEXT NOT NULL DEFAULT '', pos_side TEXT NOT NULL DEFAULT '', ord_type TEXT NOT NULL DEFAULT '',
 size TEXT NOT NULL DEFAULT '', size_unit TEXT NOT NULL DEFAULT '', price TEXT NOT NULL DEFAULT '',
 trigger_price TEXT NOT NULL DEFAULT '', reduce_only INTEGER NOT NULL DEFAULT 0,
 closes TEXT NOT NULL DEFAULT '', parent_algo_id TEXT NOT NULL DEFAULT '',
 parent_algo_client_id TEXT NOT NULL DEFAULT '', attach_client_id TEXT NOT NULL DEFAULT '',
 reason TEXT NOT NULL DEFAULT '', plan TEXT NOT NULL DEFAULT '', state TEXT NOT NULL,
 filled TEXT NOT NULL DEFAULT '', avg_price TEXT NOT NULL DEFAULT '',
 fee TEXT NOT NULL DEFAULT '', fee_ccy TEXT NOT NULL DEFAULT '',
 created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL);
CREATE UNIQUE INDEX journal_orders_by_order ON journal_orders(account, kind, order_id) WHERE order_id <> '';
CREATE UNIQUE INDEX journal_orders_by_client ON journal_orders(account, kind, client_id) WHERE client_id <> '';
CREATE INDEX journal_orders_by_time ON journal_orders(account, created_ms);
CREATE TABLE journal_events(
 order_row INTEGER NOT NULL REFERENCES journal_orders(id) ON DELETE CASCADE,
 at_ms INTEGER NOT NULL, event TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '');
CREATE INDEX journal_events_by_order ON journal_events(order_row, at_ms);
CREATE TABLE journal_fills(
 account TEXT NOT NULL, bill_id TEXT NOT NULL, inst_type TEXT NOT NULL, instrument TEXT NOT NULL,
 trade_id TEXT NOT NULL, order_id TEXT NOT NULL, client_id TEXT NOT NULL, side TEXT NOT NULL,
 pos_side TEXT NOT NULL, exec_type TEXT NOT NULL, price TEXT NOT NULL, size TEXT NOT NULL,
 fee TEXT NOT NULL, fee_ccy TEXT NOT NULL, pnl TEXT NOT NULL, okx_tag TEXT NOT NULL, ts_ms INTEGER NOT NULL,
 PRIMARY KEY(account, bill_id)) WITHOUT ROWID;
CREATE INDEX journal_fills_by_order ON journal_fills(account, order_id);
CREATE INDEX journal_fills_by_time ON journal_fills(account, ts_ms);
CREATE TABLE journal_labels(
 account TEXT NOT NULL, order_id TEXT NOT NULL, tag TEXT NOT NULL, closes TEXT NOT NULL,
 note TEXT NOT NULL, at_ms INTEGER NOT NULL,
 PRIMARY KEY(account, order_id)) WITHOUT ROWID;`,
	// Account value and money in (PL-10), private to the account fingerprint.
	// Flows keep only currency, quantity, time, state and value on arrival:
	// no address, chain or transaction ID; detected ones are keyed by a hash
	// of OKX's record ID.
	`CREATE TABLE equity_snapshots(
 account TEXT NOT NULL, ts_ms INTEGER NOT NULL, source TEXT NOT NULL CHECK(source IN ('okx','import')),
 value_usdt TEXT NOT NULL, trading_usdt TEXT NOT NULL DEFAULT '', funding_usdt TEXT NOT NULL DEFAULT '',
 earn_usdt TEXT NOT NULL DEFAULT '', holdings TEXT NOT NULL, prices TEXT NOT NULL,
 partial INTEGER NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(account, ts_ms)) WITHOUT ROWID;
CREATE TABLE equity_baselines(
 account TEXT PRIMARY KEY, ts_ms INTEGER NOT NULL, holdings TEXT NOT NULL, prices TEXT NOT NULL,
 note TEXT NOT NULL DEFAULT '', set_ms INTEGER NOT NULL) WITHOUT ROWID;
CREATE TABLE cash_flows(
 account TEXT NOT NULL, key TEXT NOT NULL, source TEXT NOT NULL CHECK(source IN ('declared','detected')),
 ts_ms INTEGER NOT NULL, ccy TEXT NOT NULL, qty TEXT NOT NULL DEFAULT '', value_usdt TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(account, key)) WITHOUT ROWID;
CREATE INDEX cash_flows_by_time ON cash_flows(account, ts_ms);`,
	// Both legs of a TP/SL or OCO algo order and the TP/SL attached to a
	// regular order (B11). Earlier rows keep only trigger_price.
	`ALTER TABLE journal_orders ADD COLUMN tp_trigger_price TEXT NOT NULL DEFAULT '';
ALTER TABLE journal_orders ADD COLUMN tp_order_price TEXT NOT NULL DEFAULT '';
ALTER TABLE journal_orders ADD COLUMN sl_trigger_price TEXT NOT NULL DEFAULT '';
ALTER TABLE journal_orders ADD COLUMN sl_order_price TEXT NOT NULL DEFAULT '';`,
	// Watch service (PL-03): the watch list, its append-only events, the
	// deduplication keys and the detectors' state. No account data.
	`CREATE TABLE watch_entries(
 id TEXT PRIMARY KEY, instrument TEXT NOT NULL, detectors TEXT NOT NULL,
 source TEXT NOT NULL CHECK(source IN ('user','agent','scanner')),
 note TEXT NOT NULL DEFAULT '', held INTEGER NOT NULL DEFAULT 0, paused INTEGER NOT NULL DEFAULT 0,
 added_ms INTEGER NOT NULL, expires_ms INTEGER NOT NULL DEFAULT 0, updated_ms INTEGER NOT NULL,
 last_pass_ms INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT '') WITHOUT ROWID;
CREATE TABLE watch_events(
 id INTEGER PRIMARY KEY AUTOINCREMENT, ts_ms INTEGER NOT NULL, entry TEXT NOT NULL, instrument TEXT NOT NULL,
 detector TEXT NOT NULL, kind TEXT NOT NULL, severity TEXT NOT NULL CHECK(severity IN ('info','action')),
 message TEXT NOT NULL, data TEXT NOT NULL DEFAULT '{}', dedupe TEXT NOT NULL);
CREATE INDEX watch_events_by_time ON watch_events(ts_ms);
CREATE TABLE watch_fired(key TEXT PRIMARY KEY, at_ms INTEGER NOT NULL) WITHOUT ROWID;
CREATE TABLE watch_state(key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_ms INTEGER NOT NULL) WITHOUT ROWID;`,
	// Watch list writes (P6): entry tags, acknowledged events and the log
	// of every change to the list, whoever made it.
	`ALTER TABLE watch_entries ADD COLUMN tags TEXT NOT NULL DEFAULT '[]';
ALTER TABLE watch_events ADD COLUMN acked_ms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE watch_events ADD COLUMN ack_origin TEXT NOT NULL DEFAULT '';
ALTER TABLE watch_events ADD COLUMN ack_note TEXT NOT NULL DEFAULT '';
CREATE TABLE watch_changes(
 id INTEGER PRIMARY KEY AUTOINCREMENT, ts_ms INTEGER NOT NULL,
 origin TEXT NOT NULL CHECK(origin IN ('cli','mcp','scanner','expiry')),
 action TEXT NOT NULL, entry TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '{}');
CREATE INDEX watch_changes_by_time ON watch_changes(ts_ms);`,
	// Indicators of the stored candles (PL-16), computed from them and
	// rebuildable at any time. version names the formulas.
	`CREATE TABLE indicators(
 inst TEXT NOT NULL, tf TEXT NOT NULL, open_ms INTEGER NOT NULL, version INTEGER NOT NULL,
 rsi_14 REAL NOT NULL, atr_14 REAL, ema_20 REAL NOT NULL, ema_50 REAL NOT NULL,
 sma_20 REAL NOT NULL, sma_50 REAL NOT NULL, sma_200 REAL, macd REAL NOT NULL, macd_signal REAL NOT NULL,
 bollinger_upper REAL NOT NULL, bollinger_lower REAL NOT NULL, volume_ratio_20 REAL,
 PRIMARY KEY(inst, tf, open_ms)) WITHOUT ROWID;`,
}

// Version is the schema this binary writes.
func Version() int { return len(migrations) }

// Store is one environment's database.
type Store struct {
	db   *sql.DB
	path string
	demo bool
}

// Dir resolves the store directory: the flag, then OKX_DATA_DIR, then
// okx-mcp/data under XDG_DATA_HOME or ~/.local/share.
func Dir(override string) (string, error) {
	dir := strings.TrimSpace(override)
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv(Env))
	}
	if dir == "" {
		base := os.Getenv("XDG_DATA_HOME")
		if !filepath.IsAbs(base) {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", fmt.Errorf("set -data-dir or %s: %w", Env, err)
			}
			base = filepath.Join(home, ".local", "share")
		}
		dir = filepath.Join(base, "okx-mcp", "data")
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("data directory must be absolute (-data-dir or %s)", Env)
	}
	return filepath.Clean(dir), nil
}

// Path is the database of one environment in dir.
func Path(dir string, demo bool) string {
	if demo {
		return filepath.Join(dir, "demo.db")
	}
	return filepath.Join(dir, "live.db")
}

func environment(demo bool) string {
	if demo {
		return "demo"
	}
	return "live"
}

// Open opens the store of one environment in dir. With create, a missing
// store is created and an older schema upgraded, after a copy of the file;
// without it, a missing or older store is an error and nothing is written.
func Open(ctx context.Context, dir string, demo, create bool) (*Store, error) {
	dir, err := Dir(dir)
	if err != nil {
		return nil, err
	}
	path := Path(dir, demo)
	st, err := os.Lstat(path)
	switch {
	case err == nil && !st.Mode().IsRegular():
		return nil, errors.New("expected a regular data store file")
	case errors.Is(err, os.ErrNotExist) && !create:
		return nil, fmt.Errorf("no %s data store at %s", environment(demo), path)
	case errors.Is(err, os.ErrNotExist):
		if err = os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e == nil {
			f.Close()
		} else if !os.IsExist(e) {
			return nil, e
		}
	case err != nil:
		return nil, err
	}
	q := url.Values{"mode": {"rw"}, "_txlock": {"immediate"}}
	q["_pragma"] = []string{"busy_timeout(10000)", "trusted_schema(OFF)", "foreign_keys(ON)", "synchronous(FULL)"}
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/"), RawQuery: q.Encode()}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path, demo: demo}
	// Switching a new file to WAL and the first schema step need the whole
	// file: a process opening it at the same moment waits and retries.
	began := time.Now()
	for wait := 10 * time.Millisecond; ; wait = min(2*wait, 500*time.Millisecond) {
		err = s.initialize(ctx, create)
		if !busy(err) || ctx.Err() != nil || time.Since(began) > initWait {
			break
		}
		time.Sleep(wait)
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

const initWait = 15 * time.Second

// busy reports SQLITE_BUSY and SQLITE_LOCKED, including extended codes.
func busy(err error) bool {
	var coded interface{ Code() int }
	if !errors.As(err, &coded) {
		return false
	}
	code := coded.Code() & 0xff
	return code == 5 || code == 6
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// Path is the database file.
func (s *Store) Path() string { return s.path }

// Demo reports the environment.
func (s *Store) Demo() bool { return s.demo }

func (s *Store) initialize(ctx context.Context, create bool) error {
	var version, app, tables int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if err := s.db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app); err != nil {
		return err
	}
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&tables); err != nil {
		return err
	}
	// A misconfigured path must never turn another SQLite file into a store.
	if app != appID && (app != 0 || version != 0 || tables != 0) {
		return errors.New("not an okx-mcp data store")
	}
	current := Version()
	if version > current {
		return fmt.Errorf("data store schema %d is newer than this okx-mcp (schema %d): upgrade okx-mcp or restore the copy made before the upgrade", version, current)
	}
	if version > 0 {
		var env string
		if err := s.db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='environment'").Scan(&env); err != nil || env != environment(s.demo) {
			return fmt.Errorf("data store environment is %q, expected %s", env, environment(s.demo))
		}
	}
	if version == current {
		return nil
	}
	if !create {
		return fmt.Errorf("data store schema %d needs an upgrade to %d: start okx-mcp serve or daemon, or run okx-mcp data import, with this version first", version, current)
	}
	if _, err := s.db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		return err
	}
	if version > 0 {
		// Keep the previous schema for a rollback to the older binary.
		backup := fmt.Sprintf("%s.schema-%d.bak", s.path, version)
		if _, err := os.Lstat(backup); err == nil {
			return fmt.Errorf("upgrade backup %s already exists: move it away first", backup)
		}
		if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", backup); err != nil {
			return fmt.Errorf("cannot copy the store before its upgrade: %w", err)
		}
		if err := os.Chmod(backup, 0600); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Another process may have upgraded the file meanwhile.
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	for v := version; v < current; v++ {
		if _, err = tx.ExecContext(ctx, migrations[v]); err != nil {
			return fmt.Errorf("schema step %d: %w", v+1, err)
		}
	}
	if version == 0 {
		now := time.Now().UnixMilli()
		if _, err = tx.ExecContext(ctx, "INSERT INTO meta(key,value) VALUES('environment',?),('created_ms',?)", environment(s.demo), fmt.Sprint(now)); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id=%d; PRAGMA user_version=%d", appID, current)); err != nil {
		return err
	}
	return tx.Commit()
}

// Meta reads a value; ok is false when the key is absent.
func (s *Store) Meta(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// SetMeta writes a value.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value)
	return err
}

// Check runs SQLite's integrity check and returns its messages, empty when sound.
func (s *Store) Check(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var problems []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, err
		}
		if line != "ok" {
			problems = append(problems, line)
		}
	}
	return problems, rows.Err()
}

// Vacuum rebuilds the file and returns its size before and after.
func (s *Store) Vacuum(ctx context.Context) (int64, int64, error) {
	before, err := s.size()
	if err != nil {
		return 0, 0, err
	}
	if _, err = s.db.ExecContext(ctx, "VACUUM"); err != nil {
		return 0, 0, err
	}
	if _, err = s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return 0, 0, err
	}
	after, err := s.size()
	return before, after, err
}

func (s *Store) size() (int64, error) {
	var total int64
	for _, suffix := range []string{"", "-wal"} {
		st, err := os.Stat(s.path + suffix)
		if err == nil {
			total += st.Size()
		} else if !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
	}
	return total, nil
}
