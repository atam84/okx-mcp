package news

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The unlock calendar lives in the news database from schema 3. Nothing
// fetches it: the user imports a file per source, and the calendar reports
// sources that disagree instead of choosing one.

const unlockSchema = `CREATE TABLE unlocks(asset TEXT NOT NULL, time_ms INTEGER NOT NULL, source TEXT NOT NULL,
 quantity TEXT NOT NULL DEFAULT '', pct_circulating TEXT NOT NULL DEFAULT '', category TEXT NOT NULL DEFAULT '',
 imported_ms INTEGER NOT NULL, PRIMARY KEY(asset,time_ms,source));
 CREATE INDEX unlocks_by_time ON unlocks(time_ms);
 CREATE TABLE unlock_sources(source TEXT PRIMARY KEY, imported_ms INTEGER NOT NULL, from_ms INTEGER NOT NULL, until_ms INTEGER NOT NULL);
 PRAGMA user_version=3;`

const (
	maxUnlockFile   = 4 << 20
	maxUnlockEvents = 10000
	// Two reports of one unlock may differ by a day or two of timezone or
	// rounding, and by up to 5 % in size, before they count as a conflict.
	unlockMatchWindow = 2 * 24 * time.Hour
	unlockTolerance   = 0.05
)

var (
	unlockSource = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)
	unlockAsset  = regexp.MustCompile(`^[A-Z0-9]{1,30}$`)
	plainNumber  = regexp.MustCompile(`^[0-9]{1,30}(\.[0-9]{1,18})?$`)
)

// Unlock is one scheduled token unlock as a source reports it.
type Unlock struct {
	Asset    string    `json:"asset"`
	Time     time.Time `json:"time"`
	Quantity string    `json:"quantity,omitempty" jsonschema:"tokens unlocked, when the source gives it"`
	// PctCirculating is in percent of the circulating supply: 1.5 means 1.5 %.
	PctCirculating string `json:"pct_circulating,omitempty" jsonschema:"percent of the circulating supply, 1.5 means 1.5 %"`
	Category       string `json:"category,omitempty"`
	Source         string `json:"source"`
	// Conflict is set when another source reports this unlock with another
	// size, or covers its date and reports nothing although it tracks the
	// asset.
	Conflict     bool     `json:"conflict"`
	ConflictWith []string `json:"conflict_with,omitempty"`
}

// UnlockSource is one imported source and the period it covers.
type UnlockSource struct {
	Source     string    `json:"source"`
	ImportedAt time.Time `json:"imported_at"`
	From       time.Time `json:"covers_from"`
	Until      time.Time `json:"covers_until"`
}

// UnlockCalendar answers a query. Checked is true when at least one
// imported source covers the whole window, so an empty list means no known
// unlock rather than no data.
type UnlockCalendar struct {
	From    time.Time      `json:"from"`
	To      time.Time      `json:"to"`
	Checked bool           `json:"checked"`
	Sources []UnlockSource `json:"sources"`
	Unlocks []Unlock       `json:"unlocks"`
}

// UnlockFile is a parsed import: one source and its events.
type UnlockFile struct {
	Source  string
	From    time.Time
	Until   time.Time
	Unlocks []Unlock
}

type UnlockImport struct {
	Source   string    `json:"source"`
	From     time.Time `json:"covers_from"`
	Until    time.Time `json:"covers_until"`
	Imported int       `json:"imported"`
	Replaced int       `json:"replaced" jsonschema:"events of this source in the covered period removed before the import"`
}

func parseUnlockTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	t, err := time.Parse(time.DateOnly, s)
	return t.UTC(), err
}

func checkUnlock(u *Unlock, row int) error {
	field := func(name string) error { return fmt.Errorf("unlock %d: invalid %s", row, name) }
	u.Asset = strings.ToUpper(strings.TrimSpace(u.Asset))
	if !unlockAsset.MatchString(u.Asset) {
		return field("asset")
	}
	if u.Quantity != "" && (!plainNumber.MatchString(u.Quantity) || number(u.Quantity) <= 0) {
		return field("quantity")
	}
	if u.PctCirculating != "" && (!plainNumber.MatchString(u.PctCirculating) || number(u.PctCirculating) <= 0 || number(u.PctCirculating) > 100) {
		return field("pct_circulating")
	}
	if u.Quantity == "" && u.PctCirculating == "" {
		return fmt.Errorf("unlock %d: give quantity or pct_circulating", row)
	}
	if len(u.Category) > 40 || strings.IndexFunc(u.Category, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return field("category")
	}
	if u.Time.Year() < 2009 || u.Time.Year() > 2100 {
		return field("time")
	}
	return nil
}

func number(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) {
		return 0
	}
	return f
}

// ParseUnlocks reads a JSON or CSV unlock file. source applies when the file
// names none; a file naming another source is refused.
//
// JSON: {"source":"…","covers_from":"…","covers_until":"…","unlocks":[{"asset","time","quantity","pct_circulating","category"}]}
// CSV: a header with asset, time and quantity or pct_circulating, optionally
// category and source.
func ParseUnlocks(r io.Reader, source string) (UnlockFile, error) {
	var f UnlockFile
	raw, err := io.ReadAll(io.LimitReader(r, maxUnlockFile+1))
	if err != nil {
		return f, err
	}
	if len(raw) > maxUnlockFile {
		return f, errors.New("unlock file exceeds 4 MiB")
	}
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))
	var from, until string
	if bytes.HasPrefix(trimmed, []byte("{")) {
		var doc struct {
			Source  string `json:"source"`
			From    string `json:"covers_from"`
			Until   string `json:"covers_until"`
			Unlocks []struct {
				Asset          string      `json:"asset"`
				Time           string      `json:"time"`
				Quantity       json.Number `json:"quantity"`
				PctCirculating json.Number `json:"pct_circulating"`
				Category       string      `json:"category"`
			} `json:"unlocks"`
		}
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		dec.DisallowUnknownFields()
		if err := dec.Decode(&doc); err != nil {
			return f, errors.New("invalid unlock JSON: expected source, covers_from, covers_until and unlocks")
		}
		f.Source, from, until = doc.Source, doc.From, doc.Until
		for i, u := range doc.Unlocks {
			t, err := parseUnlockTime(u.Time)
			if err != nil {
				return f, fmt.Errorf("unlock %d: invalid time", i+1)
			}
			f.Unlocks = append(f.Unlocks, Unlock{Asset: u.Asset, Time: t, Quantity: u.Quantity.String(), PctCirculating: u.PctCirculating.String(), Category: strings.TrimSpace(u.Category)})
		}
	} else {
		rows, err := csv.NewReader(bufio.NewReader(bytes.NewReader(trimmed))).ReadAll()
		if err != nil || len(rows) < 1 {
			return f, errors.New("invalid unlock CSV")
		}
		col := map[string]int{}
		for i, name := range rows[0] {
			col[strings.ToLower(strings.TrimSpace(name))] = i
		}
		_, hasQty := col["quantity"]
		_, hasPct := col["pct_circulating"]
		if _, ok := col["asset"]; !ok || !hasQty && !hasPct {
			return f, errors.New("unlock CSV header needs asset, time and quantity or pct_circulating")
		}
		if _, ok := col["time"]; !ok {
			return f, errors.New("unlock CSV header needs asset, time and quantity or pct_circulating")
		}
		get := func(row []string, name string) string {
			if i, ok := col[name]; ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		for i, row := range rows[1:] {
			t, err := parseUnlockTime(get(row, "time"))
			if err != nil {
				return f, fmt.Errorf("unlock %d: invalid time", i+1)
			}
			if s := get(row, "source"); s != "" {
				if f.Source != "" && s != f.Source {
					return f, errors.New("an unlock file holds one source")
				}
				f.Source = s
			}
			f.Unlocks = append(f.Unlocks, Unlock{Asset: get(row, "asset"), Time: t, Quantity: get(row, "quantity"), PctCirculating: get(row, "pct_circulating"), Category: get(row, "category")})
		}
	}
	switch {
	case f.Source == "":
		f.Source = source
	case source != "" && source != f.Source:
		return f, errors.New("the file names another source than -source")
	}
	if !unlockSource.MatchString(f.Source) {
		return f, errors.New("name the source with lowercase letters, digits, dot, dash or underscore, such as tokenomist-2026-12")
	}
	if len(f.Unlocks) == 0 || len(f.Unlocks) > maxUnlockEvents {
		return f, fmt.Errorf("an unlock file holds 1 to %d events", maxUnlockEvents)
	}
	seen := map[string]bool{}
	for i := range f.Unlocks {
		u := &f.Unlocks[i]
		u.Source = f.Source
		if err := checkUnlock(u, i+1); err != nil {
			return f, err
		}
		key := u.Asset + "|" + u.Time.String()
		if seen[key] {
			return f, fmt.Errorf("unlock %d: duplicate asset and time", i+1)
		}
		seen[key] = true
		if f.From.IsZero() || u.Time.Before(f.From) {
			f.From = u.Time
		}
		if u.Time.After(f.Until) {
			f.Until = u.Time
		}
	}
	for _, bound := range []struct {
		text string
		at   *time.Time
		low  bool
	}{{from, &f.From, true}, {until, &f.Until, false}} {
		if bound.text == "" {
			continue
		}
		t, err := parseUnlockTime(bound.text)
		if err != nil || bound.low && t.After(f.From) || !bound.low && t.Before(f.Until) {
			return f, errors.New("covers_from and covers_until must enclose every event")
		}
		*bound.at = t
	}
	return f, nil
}

// unlocksReady reports whether the database holds the unlock tables.
func (s *Store) unlocksReady(ctx context.Context) (bool, error) {
	var version int
	if err := s.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return false, err
	}
	return version >= 3, nil
}

// ImportUnlocks replaces the events of the file's source within its covered
// period. The first import upgrades the news database to schema 3.
func (s *Store) ImportUnlocks(ctx context.Context, f UnlockFile, now time.Time) (UnlockImport, error) {
	out := UnlockImport{Source: f.Source, From: f.From, Until: f.Until}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return out, err
	}
	if version == 2 {
		if _, err := tx.ExecContext(ctx, unlockSchema); err != nil {
			return out, err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM unlocks WHERE source=? AND time_ms BETWEEN ? AND ?`, f.Source, f.From.UnixMilli(), f.Until.UnixMilli())
	if err != nil {
		return out, err
	}
	n, _ := res.RowsAffected()
	out.Replaced = int(n)
	for _, u := range f.Unlocks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO unlocks(asset,time_ms,source,quantity,pct_circulating,category,imported_ms) VALUES(?,?,?,?,?,?,?)`,
			u.Asset, u.Time.UnixMilli(), f.Source, u.Quantity, u.PctCirculating, u.Category, now.UnixMilli()); err != nil {
			return out, err
		}
		out.Imported++
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO unlock_sources(source,imported_ms,from_ms,until_ms) VALUES(?,?,?,?)
 ON CONFLICT(source) DO UPDATE SET imported_ms=excluded.imported_ms, from_ms=min(from_ms,excluded.from_ms), until_ms=max(until_ms,excluded.until_ms)`,
		f.Source, now.UnixMilli(), f.From.UnixMilli(), f.Until.UnixMilli()); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// Unlocks lists the unlocks in [from, to] for the assets, or all assets when
// none is given, nearest first, and marks conflicting reports.
func (s *Store) Unlocks(ctx context.Context, assets []string, from, to time.Time) (UnlockCalendar, error) {
	cal := UnlockCalendar{From: from.UTC(), To: to.UTC(), Sources: []UnlockSource{}, Unlocks: []Unlock{}}
	if !to.After(from) || len(assets) > 1000 {
		return cal, errors.New("invalid unlock window")
	}
	ready, err := s.unlocksReady(ctx)
	if err != nil || !ready {
		return cal, err
	}
	rows, err := s.QueryContext(ctx, `SELECT source,imported_ms,from_ms,until_ms FROM unlock_sources ORDER BY source`)
	if err != nil {
		return cal, err
	}
	for rows.Next() {
		var src UnlockSource
		var imported, a, b int64
		if err := rows.Scan(&src.Source, &imported, &a, &b); err != nil {
			rows.Close()
			return cal, err
		}
		src.ImportedAt, src.From, src.Until = time.UnixMilli(imported).UTC(), time.UnixMilli(a).UTC(), time.UnixMilli(b).UTC()
		cal.Sources = append(cal.Sources, src)
		if !src.From.After(cal.From) && !src.Until.Before(cal.To) {
			cal.Checked = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return cal, err
	}
	wanted := map[string]bool{}
	for _, a := range assets {
		wanted[strings.ToUpper(strings.TrimSpace(a))] = true
	}
	// Read a margin around the window to compare reports of one unlock.
	all, err := s.unlockRows(ctx, `time_ms BETWEEN ? AND ?`, from.Add(-unlockMatchWindow).UnixMilli(), to.Add(unlockMatchWindow).UnixMilli())
	if err != nil {
		return cal, err
	}
	tracked := map[string][]string{}
	trackRows, err := s.QueryContext(ctx, `SELECT DISTINCT asset,source FROM unlocks`)
	if err != nil {
		return cal, err
	}
	for trackRows.Next() {
		var asset, source string
		if err := trackRows.Scan(&asset, &source); err != nil {
			trackRows.Close()
			return cal, err
		}
		tracked[asset] = append(tracked[asset], source)
	}
	trackRows.Close()
	for _, u := range all {
		if u.Time.Before(cal.From) || u.Time.After(cal.To) || len(wanted) > 0 && !wanted[u.Asset] {
			continue
		}
		for _, src := range cal.Sources {
			if src.Source == u.Source || !slices.Contains(tracked[u.Asset], src.Source) || u.Time.Before(src.From) || u.Time.After(src.Until) {
				continue
			}
			match := slices.IndexFunc(all, func(o Unlock) bool {
				return o.Source == src.Source && o.Asset == u.Asset && o.Time.Sub(u.Time).Abs() <= unlockMatchWindow
			})
			if match < 0 || differ(u.Quantity, all[match].Quantity) || differ(u.PctCirculating, all[match].PctCirculating) {
				u.Conflict = true
				u.ConflictWith = append(u.ConflictWith, src.Source)
			}
		}
		cal.Unlocks = append(cal.Unlocks, u)
	}
	return cal, nil
}

func differ(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	x, y := number(a), number(b)
	return math.Abs(x-y) > unlockTolerance*math.Max(x, y)
}

func (s *Store) unlockRows(ctx context.Context, where string, args ...any) ([]Unlock, error) {
	rows, err := s.QueryContext(ctx, `SELECT asset,time_ms,source,quantity,pct_circulating,category FROM unlocks WHERE `+where+` ORDER BY time_ms,asset,source`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Unlock
	for rows.Next() {
		var u Unlock
		var ms int64
		if err := rows.Scan(&u.Asset, &ms, &u.Source, &u.Quantity, &u.PctCirculating, &u.Category); err != nil {
			return nil, err
		}
		u.Time = time.UnixMilli(ms).UTC()
		out = append(out, u)
	}
	return out, rows.Err()
}
