package mcpserver

import (
	"okx-mcp/internal/marketdata"
	"okx-mcp/internal/news"
)

// marketSupplier feeds plugins that declare data_requests from the same
// data store and public client as the candle tools.
func (s *service) marketSupplier() marketdata.Supplier {
	openNews := func() (*news.Store, error) { return news.Open(s.opts.NewsDB, false) }
	return marketdata.Supplier{
		Exchange: s.ex,
		Store:    s.dataStore,
		News:     openNews,
		Unlocks:  marketdata.NewsUnlocks(openNews),
		Now:      s.opts.Now,
		PageGap:  s.opts.pageDelay,
		Lock:     &s.candleMu,
	}
}
