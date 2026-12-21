package main

import (
	"context"
	"sync"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/marketdata"
	"okx-mcp/internal/news"
	"okx-mcp/internal/okx"
)

// marketClient is the public OKX client of plugins that declare
// data_requests; tests replace it.
var marketClient = func(demo bool) (marketdata.Exchange, error) {
	return okx.NewProductionClient(okx.Options{Demo: demo})
}

// pluginSupplier opens the data store only when a plugin asks for data.
func pluginSupplier(dataDir, newsDB string, demo bool) (marketdata.Supplier, func(), error) {
	ex, err := marketClient(demo)
	if err != nil {
		return marketdata.Supplier{}, nil, err
	}
	var (
		mu    sync.Mutex
		store *datastore.Store
	)
	open := func(ctx context.Context) (*datastore.Store, error) {
		mu.Lock()
		defer mu.Unlock()
		if store == nil {
			s, err := datastore.Open(ctx, dataDir, demo, true)
			if err != nil {
				return nil, err
			}
			store = s
		}
		return store, nil
	}
	done := func() {
		mu.Lock()
		defer mu.Unlock()
		if store != nil {
			store.Close()
		}
	}
	openNews := func() (*news.Store, error) { return news.Open(newsDB, false) }
	return marketdata.Supplier{
		Exchange: ex,
		Store:    open,
		News:     openNews,
		Unlocks:  marketdata.NewsUnlocks(openNews),
		Now:      dataNow,
		PageGap:  pageGap,
	}, done, nil
}
