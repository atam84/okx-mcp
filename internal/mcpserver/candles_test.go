package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func candleAt(ms int64) okx.Candle {
	return okx.Candle{OpenMS: ms, Open: "10", High: "11", Low: "9", Close: "10.5", Volume: "1.234567890123", QuoteVolume: "12.8", Confirmed: true}
}

func TestCandlesAlignedAndOffline(t *testing.T) {
	for _, trading := range []bool{false, true} {
		isolateData(t)
		ex := newFake()
		ex.candles = func(id, frame string, after int64, limit int) ([]okx.Candle, error) {
			step := candleSteps[strings.ToLower(frame)].Milliseconds()
			if id != "BTC-USDT" || limit != 2 || step == 0 {
				return nil, errors.New("unexpected query")
			}
			// The row opening at the cutoff must never leak into the result,
			// even if today's history labels it as confirmed.
			return []okx.Candle{candleAt(after), candleAt(after - step), candleAt(after - 2*step), candleAt(after - step)}, nil
		}
		cs := connect(t, ex, Options{Trading: trading, CredentialsErr: errors.New("no credentials")})
		args := map[string]any{"instrument": " btc-usdt ", "limit": 2, "as_of": "2026-10-31T12:37:42+01:00"}
		h, msg := call[CandleHistory](t, cs, "get_candles", args)
		if msg != "" || !h.Complete || len(h.Series) != 3 || h.AsOf.Format(time.RFC3339) != "2026-10-31T11:37:42Z" {
			t.Fatalf("%+v %s", h, msg)
		}
		for i, want := range []string{"11:37", "11:35", "11:00"} {
			s := h.Series[i]
			if s.Fetched != 2 {
				t.Fatalf("fetched %d", s.Fetched)
			}
			if len(s.Candles) != 2 || len(s.Missing) != 0 || s.End.Format("15:04") != want || !s.Candles[0].OpenTime.Equal(s.Start) || !s.Candles[1].CloseTime.Equal(s.End) || !s.Candles[0].CloseTime.Equal(s.Candles[1].OpenTime) {
				t.Fatalf("incorrect window %+v", s)
			}
			for _, bar := range s.Candles {
				if !bar.Confirmed || bar.CloseTime.After(h.AsOf) || bar.Volume != "1.234567890123" || bar.VolumeUSDT != "12.8" {
					t.Errorf("bad candle: %+v", bar)
				}
			}
		}
		if !maps.Equal(ex.calls, map[string]int{"HistoryCandles 1m": 1, "HistoryCandles 5m": 1, "HistoryCandles 1H": 1}) || ex.writes() != 0 {
			t.Fatalf("unexpected exchange calls: %v", ex.calls)
		}
		// A new server must be able to replay from disk without a network call,
		// and a second identical query makes no request at all.
		replayEx := newFake()
		replay := connect(t, replayEx, Options{})
		for _, offline := range []bool{true, false} {
			args["offline"] = offline
			got, msg := call[CandleHistory](t, replay, "get_candles", args)
			if msg != "" || got.Offline != offline || !reflect.DeepEqual(got.Series, withoutFetched(h.Series)) || len(replayEx.calls) != 0 {
				t.Fatalf("cache mismatch %+v %s", got, msg)
			}
		}
		// Older decisions cannot see later bars already in the same daily file.
		args["offline"] = true
		args["as_of"] = "2026-10-31T11:36:00Z"
		args["timeframes"] = []string{"1m"}
		older, msg := call[CandleHistory](t, replay, "get_candles", args)
		if msg != "" || older.Complete || len(older.Series[0].Candles) != 1 || !older.Series[0].Candles[0].CloseTime.Equal(older.AsOf) || len(older.Series[0].Missing) != 1 || len(replayEx.calls) != 0 {
			t.Fatalf("offline lookahead: %+v %s", older, msg)
		}
		demo := connect(t, replayEx, Options{Demo: true})
		empty, msg := call[CandleHistory](t, demo, "get_candles", args)
		if msg != "" || empty.Complete || len(empty.Series[0].Missing) != 2 || len(replayEx.calls) != 0 {
			t.Fatalf("demo mixed with live %+v %s", empty, msg)
		}
	}
}

func TestCandlesPaginationAcrossMidnight(t *testing.T) {
	isolateData(t)
	ex := newFake()
	const step = int64(60000)
	end := testNow.Truncate(24 * time.Hour).Add(time.Minute).UnixMilli()
	ex.candles = func(id, frame string, after int64, limit int) ([]okx.Candle, error) {
		if !(after == end && limit == 300 || after == end-300*step && limit == 2) {
			return nil, errors.New("wrong page cursor or limit")
		}
		rows := make([]okx.Candle, limit)
		for i := range rows {
			rows[i] = candleAt(after - int64(i+1)*step)
		}
		return rows, nil
	}
	cs := connect(t, ex, Options{})
	args := map[string]any{"instrument": "SOL-USDT", "limit": 302, "timeframes": []string{"1m"}, "as_of": time.UnixMilli(end).UTC().Format(time.RFC3339)}
	h, msg := call[CandleHistory](t, cs, "get_candles", args)
	if msg != "" || !h.Complete || len(h.Series[0].Candles) != 302 || ex.callCount("HistoryCandles 1m") != 2 {
		t.Fatalf("pagination %s %v", msg, ex.calls)
	}
	for i, c := range h.Series[0].Candles {
		if c.OpenTime.UnixMilli() != end-int64(302-i)*step {
			t.Fatalf("out of order %+v", c)
		}
	}
	stored, err := openStore(t, false).Candles(context.Background(), "SOL-USDT", "1m", 0, end)
	if err != nil || len(stored) != 302 || h.Series[0].Fetched != 302 {
		t.Fatalf("stored %d %v", len(stored), err)
	}
}

func withoutFetched(series []CandleSeries) []CandleSeries {
	out := slices.Clone(series)
	for i := range out {
		out[i].Fetched = 0
	}
	return out
}

// Candles cached as JSON files by earlier versions are imported once per
// series and served offline. Invalid files are skipped, never trusted.
func TestCandlesLegacyCache(t *testing.T) {
	cache, _ := isolateData(t)
	day := testNow.Truncate(24 * time.Hour)
	dir := filepath.Join(cache, "live", "BTC-USDT", "1h")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var rows []okx.Candle
	for ms := day.Add(-24 * time.Hour).UnixMilli(); ms < day.UnixMilli(); ms += 3600000 {
		rows = append(rows, candleAt(ms))
	}
	raw, _ := json.Marshal(rows)
	files := map[string]string{day.Add(-24*time.Hour).Format(time.DateOnly) + ".json": string(raw), day.Format(time.DateOnly) + ".json": "not JSON"}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ex := newFake()
	cs := connect(t, ex, Options{})
	args := map[string]any{"instrument": "BTC-USDT", "timeframes": []string{"1h"}, "limit": 30, "offline": true}
	h, msg := call[CandleHistory](t, cs, "get_candles", args)
	hours := int(testNow.Sub(day) / time.Hour)
	if msg != "" || len(h.Series[0].Candles) != 30-hours || len(h.Series[0].Missing) != hours || len(ex.calls) != 0 {
		t.Fatalf("legacy replay %d candles, %d missing, %s", len(h.Series[0].Candles), len(h.Series[0].Missing), msg)
	}
	for name, body := range files {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != body {
			t.Fatal("legacy file changed", name)
		}
	}
	skipped, err := openStore(t, false).SkippedLegacy(context.Background())
	if err != nil || len(skipped["BTC-USDT 1h"]) != 1 {
		t.Fatal(skipped, err)
	}
	// A damaged store is reported, not replaced.
	_, data := isolateData(t)
	if err := os.WriteFile(filepath.Join(data, "live.db"), []byte("not a database, but private notes"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, msg := call[CandleHistory](t, connect(t, ex, Options{}), "get_candles", args); !strings.Contains(msg, "local data store unavailable") {
		t.Fatalf("damaged store: %s", msg)
	}
	if got, _ := os.ReadFile(filepath.Join(data, "live.db")); string(got) != "not a database, but private notes" {
		t.Fatal("damaged store overwritten")
	}
}

func TestCandlesGapsAndBackfill(t *testing.T) {
	isolateData(t)
	ex := newFake()
	end := testNow.UnixMilli()
	const step = int64(60000)
	ex.candles = func(_, _ string, after int64, limit int) ([]okx.Candle, error) {
		if after == end && limit == 4 {
			pending := candleAt(end - 2*step)
			pending.Confirmed = false
			return []okx.Candle{candleAt(end - 4*step), pending, candleAt(end - step)}, nil
		}
		if after != end-step || limit != 2 {
			return nil, errors.New("expected only missing window")
		}
		return []okx.Candle{candleAt(end - 2*step), candleAt(end - 3*step)}, nil
	}
	cs := connect(t, ex, Options{})
	args := map[string]any{"instrument": "BTC-USDT", "limit": 4, "timeframes": []string{"1m"}}
	h, msg := call[CandleHistory](t, cs, "get_candles", args)
	if msg != "" || h.Complete || len(h.Series[0].Candles) != 2 || !slices.Equal(h.Series[0].Missing, []time.Time{testNow.Add(-3 * time.Minute), testNow.Add(-2 * time.Minute)}) {
		t.Fatalf("missing slots: %+v %s", h, msg)
	}
	h, msg = call[CandleHistory](t, cs, "get_candles", args)
	if msg != "" || !h.Complete || len(h.Series[0].Candles) != 4 {
		t.Fatalf("backfill failed: %+v %s", h, msg)
	}
	args["offline"] = true
	h, msg = call[CandleHistory](t, cs, "get_candles", args)
	if msg != "" || !h.Complete || len(h.Series[0].Candles) != 4 {
		t.Fatalf("merge failed: %+v %s", h, msg)
	}
}

func TestCandlesBadData(t *testing.T) {
	for _, reason := range []string{"conflicting", "invalid OHLCV", "unaligned", "feed error", "stalled"} {
		t.Run(reason, func(t *testing.T) {
			isolateData(t)
			ex := newFake()
			ex.candles = func(_, _ string, after int64, _ int) ([]okx.Candle, error) {
				c := candleAt(after - 60000)
				switch reason {
				case "conflicting":
					other := c
					other.Close = "10.2"
					return []okx.Candle{c, other}, nil
				case "invalid OHLCV":
					c.High = "8"
				case "unaligned":
					c.OpenMS++
				case "feed error":
					return nil, errors.New(reason)
				case "stalled":
					c.OpenMS = after
				}
				return []okx.Candle{c}, nil
			}
			cs := connect(t, ex, Options{})
			got, msg := call[CandleHistory](t, cs, "get_candles", map[string]any{"instrument": "BTC-USDT", "timeframes": []string{"1m"}})
			if reason == "stalled" {
				if msg != "" || got.Complete || len(got.Series[0].Missing) != 20 || ex.callCount("HistoryCandles 1m") != 1 {
					t.Fatalf("stalled pagination: %+v %s", got, msg)
				}
			} else if !strings.Contains(msg, reason) {
				t.Errorf("expected %s, got %s", reason, msg)
			}
			if got, _ := openStore(t, false).Candles(context.Background(), "BTC-USDT", "1m", 0, testNow.UnixMilli()); len(got) != 0 {
				t.Errorf("%s: stored %d candles", reason, len(got))
			}
		})
	}
}

func TestCandleInputValidation(t *testing.T) {
	isolateData(t)
	ex := newFake()
	cs := connect(t, ex, Options{})
	for _, bad := range []map[string]any{
		{"instrument": "BTC-USDT-SWAP"}, {"instrument": "../ETH-USDT"}, {"instrument": "USDT-USDT"},
		{"timeframes": []string{}}, {"timeframes": []string{"5m", "1w"}}, {"timeframes": []string{"1h", "1H"}},
		{"timeframes": []string{"1m", "5m", "1h", "4h", "1d", "1m"}},
		{"limit": -1}, {"limit": 0}, {"limit": 601}, {"as_of": "2026-10-31"}, {"as_of": "2026-10-31T12:00:01Z"},
	} {
		args := map[string]any{"instrument": "ETH-USDT"}
		maps.Copy(args, bad)
		if _, msg := call[CandleHistory](t, cs, "get_candles", args); msg == "" {
			t.Errorf("accepted %v", bad)
		}
	}
	if len(ex.calls) != 0 {
		t.Errorf("reached exchange: %v", ex.calls)
	}
}

// Four-hour and UTC daily bars are aligned, cached and replayed like the
// intraday ones. The daily bar uses OKX 1Dutc, not the Hong Kong 1D.
func TestCandlesFourHourAndDaily(t *testing.T) {
	isolateData(t)
	steps := map[string]int64{"4H": 4 * 3600000, "1Dutc": 86400000, "1D": 86400000}
	ex := newFake()
	ex.candles = func(id, frame string, after int64, limit int) ([]okx.Candle, error) {
		step := steps[frame]
		if id != "BTC-USDT" || step == 0 || limit > 300 {
			return nil, errors.New("unexpected query " + frame)
		}
		var rows []okx.Candle
		for i := int64(0); i <= int64(limit); i++ {
			rows = append(rows, candleAt(after-i*step))
		}
		rows[0].Confirmed = false
		return rows, nil
	}
	cs := connect(t, ex, Options{})
	args := map[string]any{"instrument": "BTC-USDT", "timeframes": []string{"4h", "1d", "1d_okx"}, "limit": 60, "as_of": "2026-10-31T11:37:42Z"}
	h, msg := call[CandleHistory](t, cs, "get_candles", args)
	if msg != "" || !h.Complete || len(h.Series) != 3 {
		t.Fatalf("%+v %s", h, msg)
	}
	four, day, okxDay := h.Series[0], h.Series[1], h.Series[2]
	// Before 16:00 UTC the last closed OKX day ended yesterday at 16:00.
	if okxDay.End.Format(time.RFC3339) != "2026-10-30T16:00:00Z" || okxDay.DailyClose != "16:00" || day.DailyClose != "00:00" || four.DailyClose != "" ||
		len(okxDay.Candles) != 60 || okxDay.Candles[0].OpenTime.Hour() != 16 || !okxDay.Candles[59].CloseTime.Equal(okxDay.End) {
		t.Fatalf("1d_okx window %+v", okxDay.End)
	}
	store := openStore(t, false)
	for frame, hour := range map[string]int{"1d": 0, "1d_okx": 16} {
		stored, err := store.Candles(context.Background(), "BTC-USDT", frame, 0, testNow.UnixMilli())
		if err != nil || len(stored) != 60 {
			t.Fatalf("%s stored candles: %d %v", frame, len(stored), err)
		}
		for ms := range stored {
			if time.UnixMilli(ms).UTC().Hour() != hour {
				t.Fatalf("%s mixed with another daily close", frame)
			}
		}
	}
	if four.End.Format(time.RFC3339) != "2026-10-31T08:00:00Z" || four.Start.Format(time.RFC3339) != "2026-10-21T08:00:00Z" || len(four.Candles) != 60 {
		t.Fatalf("4h window %v %v %d", four.Start, four.End, len(four.Candles))
	}
	if day.End.Format(time.RFC3339) != "2026-10-31T00:00:00Z" || day.Start.Format(time.RFC3339) != "2026-09-01T00:00:00Z" || len(day.Candles) != 60 ||
		!day.Candles[59].CloseTime.Equal(day.End) || day.Candles[0].OpenTime.Hour() != 0 {
		t.Fatalf("1d window %v %v %d", day.Start, day.End, len(day.Candles))
	}
	if !maps.Equal(ex.calls, map[string]int{"HistoryCandles 4H": 1, "HistoryCandles 1Dutc": 1, "HistoryCandles 1D": 1}) {
		t.Fatalf("unexpected calls %v", ex.calls)
	}
	replayEx := newFake()
	args["offline"] = true
	got, msg := call[CandleHistory](t, connect(t, replayEx, Options{}), "get_candles", args)
	if msg != "" || !reflect.DeepEqual(got.Series, withoutFetched(h.Series)) || len(replayEx.calls) != 0 {
		t.Fatalf("cache mismatch %+v %s", got, msg)
	}
	// SMA-style analysis on daily closes reuses the same window.
	ind, msg := call[SpotIndicators](t, connect(t, replayEx, Options{}), "get_spot_indicators", map[string]any{"instrument": "BTC-USDT", "timeframe": "1d", "limit": 60, "as_of": "2026-10-31T11:37:42Z", "offline": true})
	if msg != "" || ind.Window.Timeframe != "1d" || ind.Window.Count != 60 || ind.Window.DailyClose != "00:00" {
		t.Fatalf("daily indicators %+v %s", ind, msg)
	}
}

// The OKX day closes at 16:00 UTC: a cutoff at or after it includes that day.
func TestOKXDayCutoff(t *testing.T) {
	limit := 2
	for asOf, want := range map[string]string{
		"2026-10-31T15:59:59Z":      "2026-10-30T16:00:00Z",
		"2026-10-31T16:00:00Z":      "2026-10-31T16:00:00Z",
		"2026-11-01T01:00:00+09:00": "2026-10-31T16:00:00Z",
	} {
		h, err := candleRequest(candlesInput{Instrument: "BTC-USDT", Timeframes: []string{"1d_okx"}, Limit: &limit, AsOf: asOf}, testNow.Add(10000*time.Hour))
		if err != nil || h.Series[0].End.Format(time.RFC3339) != want || h.Series[0].Start.Format(time.RFC3339) != h.Series[0].End.Add(-48*time.Hour).Format(time.RFC3339) {
			t.Fatal(asOf, h.Series, err)
		}
	}
}

// A confirmed candle that OKX later reports differently keeps its stored
// value; the call fails and data verify lists the conflict.
func TestCandlesConflictKeepsStored(t *testing.T) {
	isolateData(t)
	end := testNow.Truncate(time.Minute).UnixMilli()
	ex := newFake()
	ex.candles = func(_, _ string, after int64, limit int) ([]okx.Candle, error) {
		return []okx.Candle{candleAt(end - 60000), candleAt(end - 120000)}, nil
	}
	args := map[string]any{"instrument": "BTC-USDT", "timeframes": []string{"1m"}, "limit": 2}
	if h, msg := call[CandleHistory](t, connect(t, ex, Options{}), "get_candles", args); msg != "" || !h.Complete {
		t.Fatal(msg)
	}
	ex.candles = func(_, _ string, after int64, limit int) ([]okx.Candle, error) {
		other := candleAt(end - 120000)
		other.Close = "10.1"
		return []okx.Candle{other, candleAt(end - 180000)}, nil
	}
	args["limit"] = 3
	if _, msg := call[CandleHistory](t, connect(t, ex, Options{}), "get_candles", args); !strings.Contains(msg, "conflicting") {
		t.Fatal(msg)
	}
	store := openStore(t, false)
	if conflicts, total, _ := store.Conflicts(context.Background(), 5); total != 1 || conflicts[0].Received.Close != "10.1" || conflicts[0].Source != "okx" {
		t.Fatal("conflict not recorded", conflicts)
	}
	if got, _ := store.Candles(context.Background(), "BTC-USDT", "1m", 0, end); len(got) != 2 || got[end-120000].Close != "10.5" {
		t.Fatal("stored candles changed", got)
	}
}
