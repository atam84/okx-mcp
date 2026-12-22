package datastore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/okx"
)

// Import reports the import of one legacy series: a directory of daily JSON
// files under <cache>/<instrument>/<timeframe>/YYYY-MM-DD.json.
type Import struct {
	Instrument string     `json:"instrument"`
	Timeframe  string     `json:"timeframe"`
	Files      int        `json:"files"`
	Candles    int        `json:"candles"`
	Added      int        `json:"added"`
	Conflicts  []Conflict `json:"conflicts,omitempty"`
	Skipped    []string   `json:"skipped_files,omitempty" jsonschema:"unreadable or invalid files, left in place"`
}

const legacySource = "legacy-cache"

// maxLegacyFile bounds one daily file: 1440 one-minute candles are far below.
const maxLegacyFile = 4 << 20

// ImportLegacySeries copies one legacy series into the store and records it,
// so that ImportedLegacy is true afterwards. The files are only read. Invalid
// files are skipped and listed; candles already stored are kept.
func (s *Store) ImportLegacySeries(ctx context.Context, cache, inst, frame string, now time.Time) (Import, error) {
	r := Import{Instrument: inst, Timeframe: frame}
	if err := checkSeries(inst, frame); err != nil {
		return r, err
	}
	dir := filepath.Join(cache, inst, frame)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return r, err
	}
	var list []okx.Candle
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		r.Files++
		day, err := time.Parse(time.DateOnly, strings.TrimSuffix(name, ".json"))
		if err != nil || !e.Type().IsRegular() {
			r.Skipped = append(r.Skipped, name)
			continue
		}
		file, err := readLegacyDay(filepath.Join(dir, name), frame, day.UnixMilli())
		if err != nil {
			r.Skipped = append(r.Skipped, name)
			continue
		}
		r.Candles += len(file)
		list = append(list, file...)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].OpenMS < list[j].OpenMS })
	// Duplicates across files are invalid history: keep the first, like a conflict.
	unique := list[:0]
	for i, c := range list {
		if i > 0 && c.OpenMS == list[i-1].OpenMS {
			r.Skipped = append(r.Skipped, fmt.Sprintf("duplicate %d", c.OpenMS))
			continue
		}
		unique = append(unique, c)
	}
	r.Added, r.Conflicts, err = s.PutCandles(ctx, inst, frame, unique, legacySource, now)
	if err != nil {
		return r, err
	}
	skipped, err := json.Marshal(r.Skipped)
	if err != nil {
		return r, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO legacy_imports(inst,tf,files,candles,added,skipped,at_ms) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(inst,tf) DO UPDATE SET files=excluded.files, candles=excluded.candles, added=excluded.added, skipped=excluded.skipped, at_ms=excluded.at_ms`,
		inst, frame, r.Files, r.Candles, r.Added, string(skipped), now.UnixMilli())
	return r, err
}

func readLegacyDay(path, frame string, day int64) ([]okx.Candle, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxLegacyFile {
		return nil, errors.New("not a regular candle file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var list []okx.Candle
	if err = json.Unmarshal(raw, &list); err != nil || list == nil {
		return nil, errors.New("invalid JSON")
	}
	for _, c := range list {
		if !bars.Valid(c, frame) || c.OpenMS < day || c.OpenMS >= day+24*time.Hour.Milliseconds() {
			return nil, errors.New("invalid candle")
		}
	}
	return list, nil
}

// ImportedLegacy reports whether a legacy series was already imported.
func (s *Store) ImportedLegacy(ctx context.Context, inst, frame string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM legacy_imports WHERE inst=? AND tf=?", inst, frame).Scan(&n)
	return n > 0, err
}

// LegacySeries lists the instrument and timeframe directories of a legacy
// cache. Names that are not a Spot USDT pair and a known timeframe are ignored.
func LegacySeries(cache string) ([][2]string, error) {
	insts, err := os.ReadDir(cache)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out [][2]string
	for _, i := range insts {
		if !i.IsDir() || checkSeries(i.Name(), "1m") != nil {
			continue
		}
		for _, frame := range bars.Order {
			if st, err := os.Lstat(filepath.Join(cache, i.Name(), frame)); err == nil && st.IsDir() {
				out = append(out, [2]string{i.Name(), frame})
			}
		}
	}
	return out, nil
}

// SkippedLegacy lists the legacy files that could not be imported.
func (s *Store) SkippedLegacy(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT inst,tf,skipped FROM legacy_imports WHERE skipped<>'null' AND skipped<>'[]' ORDER BY inst,tf")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var inst, frame, raw string
		var list []string
		if err := rows.Scan(&inst, &frame, &raw); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(raw), &list) != nil {
			return nil, errors.New("invalid import record")
		}
		out[inst+" "+frame] = list
	}
	return out, rows.Err()
}
