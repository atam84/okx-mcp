package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
)

// fakeExchange serves a small account and records every request, so tests
// can check both what was read and what would have been sent to OKX.
type fakeExchange struct {
	batches    [][]okx.OrderRequest
	batchReply func([]okx.OrderRequest) []okx.OrderAck

	leverage        []okx.Leverage
	leverageChanges []okx.Leverage

	fees     map[string]okx.FeeRates // by instType/instId/family
	feeQuery []string

	forecast    okx.FundingRate
	settlements []okx.FundingRate

	mu    sync.Mutex
	calls map[string]int

	config          okx.AccountConfig
	balance         okx.AccountBalance
	funding         []okx.FundingBalance
	savings         []okx.SavingsBalance
	savingsErr      error
	positions       []okx.Position
	orders          []okx.Order
	algo            map[string][]okx.AlgoOrder
	algoErr         error
	instruments     map[string][]okx.Instrument
	tickers         map[string][]okx.Ticker
	interest        okx.OpenInterest
	interestHistory []okx.OpenInterest
	candles         func(string, string, int64, int) ([]okx.Candle, error)
	fills           func(q okx.FillQuery) []okx.Fill
	fillQueries     []okx.FillQuery
	details         map[string]okx.Order // by ordId or clOrdId
	history         []okx.Order          // completed orders
	deposits        []okx.Deposit
	withdrawals     []okx.Withdrawal

	placed       []okx.OrderRequest
	amended      []okx.AmendRequest
	canceled     []okx.CancelRequest
	algoPlaced   []okx.AlgoOrderRequest
	algoCanceled []okx.CancelAlgoRequest
	closed       []okx.ClosePositionRequest
	writeErr     error
}

func inst(instType, id string, mutate ...func(*okx.Instrument)) okx.Instrument {
	i := okx.Instrument{InstType: instType, InstID: id, State: "live", TickSz: "0.1", LotSz: "0.00000001", MinSz: "0.00001"}
	if instType == okx.InstSpot {
		i.BaseCcy, i.QuoteCcy = baseQuote(id)
	}
	for _, m := range mutate {
		m(&i)
	}
	return i
}

func linearSwap(id, ctVal, ctValCcy, settle, lot, tick string) okx.Instrument {
	return inst(okx.InstSwap, id, func(i *okx.Instrument) {
		i.CtType, i.CtVal, i.CtValCcy, i.SettleCcy, i.LotSz, i.MinSz, i.TickSz = "linear", okx.Text(ctVal), ctValCcy, settle,
			okx.Text(lot), okx.Text(lot), okx.Text(tick)
	})
}

func newFake() *fakeExchange {
	return &fakeExchange{
		calls:  map[string]int{},
		config: okx.AccountConfig{UID: "1", AcctLv: okx.AcctFutures, PosMode: "net_mode", Perm: "read_only", IP: "203.0.113.9"},
		balance: okx.AccountBalance{UTime: ms(testNow), TotalEq: "25000", Details: []okx.CurrencyBalance{
			{Ccy: "BTC", Eq: "0.15", AvailBal: "0.1", FrozenBal: "0.05", OpenAvgPx: "80000", SpotUpl: "3000"},
			{Ccy: "USDT", Eq: "500", AvailBal: "450", FrozenBal: "50"},
		}},
		funding: []okx.FundingBalance{{Ccy: "ETH", Bal: "2", AvailBal: "2", FrozenBal: "0"}},
		savings: []okx.SavingsBalance{{Ccy: "USDT", Amt: "100", LoanAmt: "100"}},
		instruments: map[string][]okx.Instrument{
			okx.InstSpot: {inst(okx.InstSpot, "BTC-USDT"), inst(okx.InstSpot, "ETH-BTC", func(i *okx.Instrument) { i.TickSz = "0.00001" })},
			okx.InstSwap: {
				linearSwap("BTC-USDT-SWAP", "0.01", "BTC", "USDT", "0.01", "0.1"),
				linearSwap("ETH-USDT-SWAP", "0.1", "ETH", "USDT", "0.01", "0.01"),
				inst(okx.InstSwap, "BTC-USD-SWAP", func(i *okx.Instrument) {
					i.CtType, i.CtVal, i.CtValCcy, i.SettleCcy, i.LotSz, i.MinSz = "inverse", "100", "USD", "BTC", "1", "1"
				}),
			},
		},
		tickers: map[string][]okx.Ticker{
			okx.InstSpot: {{InstID: "BTC-USDT", Last: "100000", BidPx: "99999.9", AskPx: "100000.1", Open24h: "96000"}, {InstID: "ETH-BTC", Last: "0.05"}},
			okx.InstSwap: {{InstID: "BTC-USDT-SWAP", Last: "100000"}, {InstID: "ETH-USDT-SWAP", Last: "2300"}},
		},
		algo:    map[string][]okx.AlgoOrder{},
		details: map[string]okx.Order{},
	}
}

// tradeKey gives the fake key Trade permission.
func (f *fakeExchange) tradeKey() *fakeExchange {
	f.config.Perm = "read_only,trade"
	return f
}

func (f *fakeExchange) count(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[name]++
}

func (f *fakeExchange) callCount(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[name]
}

func (f *fakeExchange) writes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.batches) + len(f.leverageChanges) + len(f.placed) + len(f.amended) + len(f.canceled) + len(f.algoPlaced) + len(f.algoCanceled) + len(f.closed)
}

func (f *fakeExchange) AccountConfig(context.Context) (okx.AccountConfig, error) {
	f.count("AccountConfig")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.config, nil
}

func (f *fakeExchange) Balance(context.Context) (okx.AccountBalance, error) {
	f.count("Balance")
	return f.balance, nil
}

func (f *fakeExchange) FundingBalances(context.Context) ([]okx.FundingBalance, error) {
	f.count("FundingBalances")
	return f.funding, nil
}

func (f *fakeExchange) SavingsBalances(context.Context) ([]okx.SavingsBalance, error) {
	f.count("SavingsBalances")
	return f.savings, f.savingsErr
}

func (f *fakeExchange) Positions(context.Context) ([]okx.Position, error) {
	f.count("Positions")
	return f.positions, nil
}

func (f *fakeExchange) PendingOrders(_ context.Context, after string) ([]okx.Order, error) {
	f.count("PendingOrders")
	start := 0
	for i, o := range f.orders {
		if after != "" && o.OrdID == after {
			start = i + 1
		}
	}
	end := min(start+okx.PageSize, len(f.orders))
	return f.orders[start:end], nil
}

func (f *fakeExchange) PendingAlgoOrders(_ context.Context, ordType, _ string) ([]okx.AlgoOrder, error) {
	f.count("PendingAlgoOrders")
	if f.algoErr != nil && ordType == "conditional,oco" {
		return nil, f.algoErr
	}
	return f.algo[ordType], nil
}

func (f *fakeExchange) OrderDetails(_ context.Context, instID, ordID, clOrdID string) (okx.Order, error) {
	f.count("OrderDetails")
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range []string{ordID, clOrdID} {
		if o, ok := f.details[id]; ok && id != "" && o.InstID == instID {
			return o, nil
		}
	}
	for _, o := range f.details {
		if ordID == "" && clOrdID != "" && o.ClOrdID == clOrdID && o.InstID == instID {
			return o, nil
		}
	}
	return okx.Order{}, &okx.APIError{Path: "/api/v5/trade/order", Status: 200, Code: "51603", Message: "Order does not exist"}
}

func (f *fakeExchange) OrderHistory(_ context.Context, q okx.OrderHistoryQuery) ([]okx.Order, error) {
	f.count("OrderHistory")
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []okx.Order
	for _, o := range f.history {
		if o.InstType == q.InstType {
			out = append(out, o)
		}
	}
	return out, nil
}

func (f *fakeExchange) DepositHistory(_ context.Context, before int64) ([]okx.Deposit, error) {
	f.count("DepositHistory")
	if before != 0 {
		return nil, nil
	}
	return f.deposits, nil
}

func (f *fakeExchange) WithdrawalHistory(_ context.Context, before int64) ([]okx.Withdrawal, error) {
	f.count("WithdrawalHistory")
	if before != 0 {
		return nil, nil
	}
	return f.withdrawals, nil
}

func (f *fakeExchange) Fills(_ context.Context, q okx.FillQuery) ([]okx.Fill, error) {
	f.count("Fills")
	f.mu.Lock()
	f.fillQueries = append(f.fillQueries, q)
	f.mu.Unlock()
	if f.fills == nil {
		return nil, nil
	}
	return f.fills(q), nil
}

func (f *fakeExchange) Instruments(_ context.Context, instType string) ([]okx.Instrument, error) {
	f.count("Instruments " + instType)
	return f.instruments[instType], nil
}

func (f *fakeExchange) HistoryCandles(_ context.Context, instID, bar string, after int64, limit int) ([]okx.Candle, error) {
	f.count("HistoryCandles " + bar)
	if f.candles == nil {
		return nil, nil
	}
	return f.candles(instID, bar, after, limit)
}

func (f *fakeExchange) Tickers(_ context.Context, instType string) ([]okx.Ticker, error) {
	f.count("Tickers " + instType)
	return f.tickers[instType], nil
}

func (f *fakeExchange) Ticker(_ context.Context, instID string) (okx.Ticker, error) {
	f.count("Ticker")
	for _, list := range f.tickers {
		for _, t := range list {
			if t.InstID == instID {
				return t, nil
			}
		}
	}
	return okx.Ticker{}, &okx.APIError{Path: "/api/v5/market/ticker", Status: 200, Code: "51001"}
}

func (f *fakeExchange) PlaceOrder(_ context.Context, r okx.OrderRequest) (okx.OrderAck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.placed = append(f.placed, r)
	if f.writeErr != nil {
		return okx.OrderAck{}, f.writeErr
	}
	id := "9" + strconv.Itoa(len(f.placed))
	f.details[id] = okx.Order{InstType: instTypeOf(r.InstID), InstID: r.InstID, OrdID: id, ClOrdID: r.ClOrdID, Side: r.Side,
		PosSide: r.PosSide, OrdType: r.OrdType, State: "live", TdMode: r.TdMode, TgtCcy: r.TgtCcy, Px: okx.Text(r.Px), Sz: okx.Text(r.Sz),
		AccFillSz: "0", CTime: "1793500000000"}
	return okx.OrderAck{OrdID: id, ClOrdID: r.ClOrdID, SCode: "0"}, nil
}

func (f *fakeExchange) AmendOrder(_ context.Context, r okx.AmendRequest) (okx.OrderAck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.amended = append(f.amended, r)
	return okx.OrderAck{OrdID: r.OrdID, SCode: "0"}, f.writeErr
}

func (f *fakeExchange) CancelOrder(_ context.Context, r okx.CancelRequest) (okx.OrderAck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, r)
	return okx.OrderAck{OrdID: r.OrdID, ClOrdID: r.ClOrdID, SCode: "0"}, f.writeErr
}

func (f *fakeExchange) PlaceAlgoOrder(_ context.Context, r okx.AlgoOrderRequest) (okx.AlgoAck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.algoPlaced = append(f.algoPlaced, r)
	return okx.AlgoAck{AlgoID: "77", AlgoClOrdID: r.AlgoClOrdID, SCode: "0"}, f.writeErr
}

func (f *fakeExchange) CancelAlgoOrder(_ context.Context, r okx.CancelAlgoRequest) (okx.AlgoAck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.algoCanceled = append(f.algoCanceled, r)
	return okx.AlgoAck{AlgoID: r.AlgoID, SCode: "0"}, f.writeErr
}

func (f *fakeExchange) ClosePosition(_ context.Context, r okx.ClosePositionRequest) (okx.ClosePositionAck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = append(f.closed, r)
	return okx.ClosePositionAck{InstID: r.InstID, PosSide: r.PosSide, ClOrdID: r.ClOrdID}, f.writeErr
}

var testNow = time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)

func ms(t time.Time) okx.Text { return okx.Text(strconv.FormatInt(t.UnixMilli(), 10)) }

func connect(t *testing.T, ex Exchange, opts Options) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	if opts.Now == nil {
		opts.Now = func() time.Time { return testNow }
	}
	if opts.RiskDir == "" {
		opts.RiskDir = t.TempDir()
	}
	opts.pageDelay = time.Nanosecond
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	ss, err := New(ex, opts).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// call returns the decoded structured output, or the tool error text.
func call[T any](t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (T, string) {
	t.Helper()
	var out T
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error %v", name, err)
	}
	if res.IsError {
		var texts []string
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				texts = append(texts, tc.Text)
			}
		}
		return out, strings.Join(texts, "\n")
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: decode structured content: %v", name, err)
	}
	return out, ""
}

// raw returns a tool's whole result as JSON, for checking what is hidden.
func raw(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || res.IsError {
		t.Fatalf("%s failed: %v %+v", name, err, res)
	}
	out, _ := json.Marshal(res)
	return string(out)
}

func (f *fakeExchange) OpenInterest(_ context.Context, kind, id string) (okx.OpenInterest, error) {
	f.count("OpenInterest " + kind + " " + id)
	return f.interest, nil
}
func (f *fakeExchange) OpenInterestHistory(_ context.Context, id, period string, limit int) ([]okx.OpenInterest, error) {
	f.count("OpenInterestHistory " + id + " " + period + " " + strconv.Itoa(limit))
	return f.interestHistory, nil
}

func (f *fakeExchange) FundingRate(_ context.Context, id string) (okx.FundingRate, error) {
	f.count("FundingRate " + id)
	return f.forecast, nil
}
func (f *fakeExchange) FundingRateHistory(_ context.Context, id string, limit int) ([]okx.FundingRate, error) {
	f.count("FundingRateHistory " + id + " " + strconv.Itoa(limit))
	return f.settlements, nil
}

func (f *fakeExchange) FeeRates(_ context.Context, instType, instID, family string) (okx.FeeRates, error) {
	f.count("FeeRates")
	key := instType + "/" + instID + "/" + family
	f.mu.Lock()
	f.feeQuery = append(f.feeQuery, key)
	f.mu.Unlock()
	r, ok := f.fees[key]
	if !ok {
		return okx.FeeRates{}, errors.New("no fee fixture " + key)
	}
	return r, nil
}

func (f *fakeExchange) Leverage(ctx context.Context, id string) ([]okx.Leverage, error) {
	f.count("Leverage")
	return f.leverage, nil
}
func (f *fakeExchange) SetLeverage(ctx context.Context, id, side string, value int) (okx.Leverage, error) {
	f.count("SetLeverage")
	r := okx.Leverage{InstID: id, Side: side, Mode: "isolated", Value: strconv.Itoa(value)}
	f.leverageChanges = append(f.leverageChanges, r)
	if f.writeErr == nil {
		f.leverage = []okx.Leverage{r}
	}
	return r, f.writeErr
}

func (f *fakeExchange) PlaceBatchOrders(_ context.Context, req []okx.OrderRequest) ([]okx.OrderAck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batches = append(f.batches, req)
	if f.batchReply == nil {
		return nil, f.writeErr
	}
	return f.batchReply(req), f.writeErr
}
