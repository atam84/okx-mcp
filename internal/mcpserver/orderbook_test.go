package mcpserver

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrderBookOffline(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OKX_BOOKS_DIR", dir)
	path, err := bookPath(false, "BTC-USDT")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const capture = `{"demo":false,"received_at":"2023-11-14T22:13:20.015Z","message":{"arg":{"channel":"books","instId":"BTC-USDT"},"action":"snapshot","data":[{"ts":"1700000000000","prevSeqId":-1,"seqId":1,"asks":[["11","1","0","1"],["12","1","0","1"]],"bids":[["10","1","0","1"],["9","3","0","1"]]}]}}
{"demo":false,"received_at":"2023-11-14T22:13:20.120Z","message":{"arg":{"channel":"books","instId":"BTC-USDT"},"action":"update","data":[{"ts":"1700000000100","prevSeqId":1,"seqId":3,"asks":[["11","0","0","0"]],"bids":[["10","2","0","1"]]}]}}
`
	if err := os.WriteFile(path, []byte(capture), 0600); err != nil {
		t.Fatal(err)
	}
	for _, trading := range []bool{false, true} {
		ex := newFake()
		cs := connect(t, ex, Options{Trading: trading, CredentialsErr: errors.New("no key")})
		result, msg := call[bookOutput](t, cs, "get_order_book", map[string]any{"instrument": " btc-usdt ", "depth": 1, "offline": true})
		book := result.Book
		if msg != "" || !result.Offline || book.Instrument != "BTC-USDT" || book.Updates != 1 || book.Sequence != 3 || book.ObservedAt.UnixMilli() != 1700000000100 || len(book.Bids) != 1 || len(book.Asks) != 1 || book.Asks[0].Price != "12" || book.Bids[0].Quantity != "2" {
			t.Fatalf("replay %+v %s", result, msg)
		}
		report, msg := call[bookAnalysisOutput](t, cs, "analyze_order_book", map[string]any{"instrument": "BTC-USDT", "offline": true, "quantity": "3", "band_bps": "1000"})
		a := report.Analysis
		if msg != "" || !report.Offline || a.Sequence != book.Sequence || a.Instrument != book.Instrument ||
			a.Spread.Observations != 2 || a.Spread.P95Bps != nil || a.Midpoint != "11" ||
			a.Buy.Complete || a.Buy.UnfilledSize != "2" || a.Buy.DepthUSDT != "12" || a.Buy.FilledUSDT != "12" ||
			!a.Sell.Complete || a.Sell.LevelsUsed != 2 || a.Sell.DepthUSDT != "20" || a.Sell.FilledUSDT != "29" {
			t.Fatalf("replay analysis %+v %s", report, msg)
		}
		if len(ex.calls) > 0 || ex.writes() > 0 {
			t.Fatalf("account or REST call during offline replay: %v", ex.calls)
		}
	}
	demo := connect(t, newFake(), Options{Demo: true})
	_, msg := call[bookOutput](t, demo, "get_order_book", map[string]any{"instrument": "BTC-USDT", "offline": true})
	if !strings.Contains(msg, "no local") {
		t.Fatalf("demo should be isolated: %s", msg)
	}
}

func TestOrderBookInvalidInputs(t *testing.T) {
	t.Setenv("OKX_BOOKS_DIR", t.TempDir())
	cs := connect(t, newFake(), Options{})
	for _, args := range []map[string]any{
		{"instrument": "ETH-USDT-SWAP"}, {"instrument": "../../BTC-USDT"}, {"instrument": "USDT-USDT"}, {"instrument": "BTC-USDC"},
		{"depth": 0}, {"depth": 401}, {"updates": -1}, {"updates": 51}, {"offline": true, "updates": 1},
	} {
		if args["instrument"] == nil {
			args["instrument"] = "BTC-USDT"
		}
		_, msg := call[bookOutput](t, cs, "get_order_book", args)
		if msg == "" || !strings.Contains(msg, "depth") && !strings.Contains(msg, "updates") && !strings.Contains(msg, "Spot USDT") {
			t.Errorf("did not reject before accessing a source: %v %q", args, msg)
		}
	}
}

func TestAnalyzeOrderBookRejectsInvalidRequests(t *testing.T) {
	t.Setenv("OKX_BOOKS_DIR", t.TempDir())
	cs := connect(t, newFake(), Options{})
	for _, args := range []map[string]any{
		{}, {"quantity": "3", "size_usdt": "5"}, {"size_usdt": "0"}, {"quantity": "-2"},
		{"size_usdt": "500", "band_bps": "NaN"}, {"size_usdt": "500", "updates": 51},
		{"quantity": "2", "instrument": "BTC-USDT-SWAP"}, {"size_usdt": "500", "offline": true, "updates": 0},
	} {
		if args["instrument"] == nil {
			args["instrument"] = "BTC-USDT"
		}
		if _, msg := call[bookAnalysisOutput](t, cs, "analyze_order_book", args); msg == "" || strings.Contains(msg, "no local") {
			t.Errorf("expected argument error for %+v, got %q", args, msg)
		}
	}
}
