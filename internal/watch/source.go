package watch

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/journal"
	"okx-mcp/internal/marketdata"
	"okx-mcp/internal/news"
	"okx-mcp/internal/okx"
)

// Live is the Source of a real pass. Candles come from the data store,
// completed with OKX's public candles and stored; prices from one public
// tickers request; orders from the local journal; news from the local news
// database. No request is signed.
type Live struct {
	Candles marketdata.Supplier
	Tickers func(ctx context.Context, instType string) ([]okx.Ticker, error)
	Store   *datastore.Store
	// OpenNews opens the news database read-only; nil disables news-risk.
	OpenNews func() (*news.Store, error)
	// Plugins runs an approved detector plugin; nil leaves plugin
	// detectors failing.
	Plugins func(ctx context.Context, id string, input []byte) (json.RawMessage, error)
}

// Detect implements PluginSource.
func (l Live) Detect(ctx context.Context, id string, input []byte) (json.RawMessage, error) {
	if l.Plugins == nil {
		return nil, errors.New("plugin detectors need the plugin directory, unavailable here")
	}
	return l.Plugins(ctx, id, input)
}

// Window implements Source.
func (l Live) Window(ctx context.Context, inst, frame string, count int, asOf time.Time) ([]Bar, error) {
	series, note, err := l.Candles.Window(ctx, inst, frame, count, asOf, false)
	if err != nil {
		return nil, err
	}
	// Without the last candle, the note says why better than its absence.
	if n := len(series.Bars); note != "" && (n == 0 || series.Bars[n-1].OpenMS != series.End.Add(-bars.Steps[frame]).UnixMilli()) {
		return nil, errors.New(note)
	}
	out := make([]Bar, len(series.Bars))
	for i, b := range series.Bars {
		out[i] = Bar{OpenMS: b.OpenMS, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, VolumeQuote: b.VolumeUSDT}
	}
	return out, nil
}

// Last implements Source with every Spot ticker in one request.
func (l Live) Last(ctx context.Context, insts []string) (map[string]float64, error) {
	out := map[string]float64{}
	if l.Tickers == nil {
		return out, nil
	}
	list, err := l.Tickers(ctx, okx.InstSpot)
	if err != nil {
		return out, err
	}
	want := map[string]bool{}
	for _, inst := range insts {
		want[inst] = true
	}
	for _, t := range list {
		if v, err := strconv.ParseFloat(string(t.Last), 64); want[t.InstID] && err == nil && v > 0 {
			out[t.InstID] = v
		}
	}
	return out, nil
}

// Orders implements Source with the open orders of every journal account
// of the store's environment.
func (l Live) Orders(ctx context.Context) ([]datastore.JournalOrder, error) {
	accounts, err := l.Store.JournalAccounts(ctx)
	if err != nil {
		return nil, err
	}
	var out []datastore.JournalOrder
	for _, a := range accounts {
		list, err := l.Store.JournalOrders(ctx, a, 0, 0)
		if err != nil {
			return nil, err
		}
		for _, o := range list {
			if journal.IsOpen(o.State) {
				out = append(out, o)
			}
		}
	}
	return out, nil
}

// News implements Source.
func (l Live) News(ctx context.Context, assets []string, since, asOf int64) (map[string][]news.Item, error) {
	if l.OpenNews == nil {
		return nil, errors.New("no news database")
	}
	db, err := l.OpenNews()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return db.AssetNews(ctx, assets, since, asOf, 10)
}
