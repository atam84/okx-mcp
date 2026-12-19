package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

var orderIDPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,32}$`)

type instrumentInput struct {
	Instrument string `json:"instrument" jsonschema:"OKX instrument ID such as BTC-USDT (Spot) or BTC-USDT-SWAP (perpetual)"`
}

// InstrumentInfo is what is needed to size and price an order.
type InstrumentInfo struct {
	Instrument         string    `json:"instrument"`
	InstrumentType     string    `json:"instrument_type"`
	State              string    `json:"state" jsonschema:"live when it trades normally"`
	BaseAsset          string    `json:"base_asset,omitempty"`
	QuoteAsset         string    `json:"quote_asset,omitempty"`
	SettleAsset        string    `json:"settle_asset,omitempty" jsonschema:"derivatives: the settlement and margin asset"`
	ContractType       string    `json:"contract_type,omitempty" jsonschema:"linear or inverse"`
	ContractValue      string    `json:"contract_value,omitempty" jsonschema:"derivatives: the size of one contract, in contract_value_asset"`
	ContractValueAsset string    `json:"contract_value_asset,omitempty"`
	SizeUnit           string    `json:"size_unit" jsonschema:"what order sizes count: the base asset for Spot, contracts for derivatives"`
	TickSize           string    `json:"tick_size" jsonschema:"prices must be a multiple of this"`
	LotSize            string    `json:"lot_size" jsonschema:"sizes must be a multiple of this"`
	MinSize            string    `json:"min_size"`
	MaxLimitSize       string    `json:"max_limit_order_size,omitempty"`
	MaxMarketSize      string    `json:"max_market_order_size,omitempty" jsonschema:"Spot: in USDT; derivatives: contracts"`
	MaxLeverage        string    `json:"max_leverage,omitempty"`
	LastPrice          *string   `json:"last_price"`
	BidPrice           *string   `json:"bid_price"`
	AskPrice           *string   `json:"ask_price"`
	Change24hPct       *string   `json:"change_24h_pct"`
	MinOrderValueUSDT  *string   `json:"min_order_value_usdt" jsonschema:"min_size at the last price, in USDT"`
	ExpiresAt          string    `json:"expires_at,omitempty"`
	GeneratedAt        time.Time `json:"generated_at"`
}

type orderInput struct {
	Instrument    string `json:"instrument" jsonschema:"OKX instrument ID of the order, such as BTC-USDT or BTC-USDT-SWAP"`
	OrderID       string `json:"order_id,omitempty" jsonschema:"OKX order ID (ordId)"`
	ClientOrderID string `json:"client_order_id,omitempty" jsonschema:"client order ID, such as the one place_order returns; used when order_id is empty"`
}

func registerLookupTools(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_instrument",
		Description: "Get an OKX instrument's trading rules and market price: tick size, lot size, minimum size, contract value " +
			"(derivatives), maximum leverage, last, bid and ask price and the minimum order value in USDT. Use it to size an order " +
			"correctly. Public market data: does not read the user's account.",
		Annotations: annotations("OKX instrument"),
	}, s.getInstrument)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_order",
		Description: "Get one OKX order, open or recently finished, by order_id or client_order_id: its state (live, partially_filled, " +
			"filled, canceled), filled size, average fill price and fee. Use it to check an order after placing, amending or " +
			"cancelling it, and before retrying a request whose outcome is unknown.",
		Annotations: annotations("OKX order"),
	}, s.getOrder)
}

func parseInstrument(text string) (string, error) {
	instID := strings.ToUpper(strings.TrimSpace(text))
	if !instrumentPattern.MatchString(instID) {
		return "", fmt.Errorf("instrument must be an OKX instrument ID such as BTC-USDT (Spot) or BTC-USDT-SWAP (perpetual)")
	}
	return instID, nil
}

// lookupInstrument finds an instrument in the cached list of its type.
func (s *service) lookupInstrument(ctx context.Context, instID string) (okx.Instrument, error) {
	instType := instTypeOf(instID)
	if instType == okx.InstOption {
		return okx.Instrument{}, fmt.Errorf("options are not supported")
	}
	byID, err := s.instrumentsOf(ctx, instType)
	if err != nil {
		return okx.Instrument{}, err
	}
	inst, ok := byID[instID]
	if !ok {
		return okx.Instrument{}, fmt.Errorf("OKX has no %s instrument %s; Spot IDs look like BTC-USDT and perpetual swaps like BTC-USDT-SWAP",
			strings.ToLower(instType), instID)
	}
	return inst, nil
}

func (s *service) getInstrument(ctx context.Context, _ *mcp.CallToolRequest, in instrumentInput) (*mcp.CallToolResult, InstrumentInfo, error) {
	var zero InstrumentInfo
	instID, err := parseInstrument(in.Instrument)
	if err != nil {
		return nil, zero, err
	}
	inst, err := s.lookupInstrument(ctx, instID)
	if err != nil {
		return nil, zero, err
	}
	info := InstrumentInfo{Instrument: inst.InstID, InstrumentType: inst.InstType, State: inst.State, BaseAsset: inst.BaseCcy,
		QuoteAsset: inst.QuoteCcy, SettleAsset: inst.SettleCcy, ContractType: inst.CtType, ContractValue: positiveText(inst.CtVal),
		ContractValueAsset: inst.CtValCcy, SizeUnit: unitContracts, TickSize: string(inst.TickSz), LotSize: string(inst.LotSz),
		MinSize: string(inst.MinSz), MaxLimitSize: positiveText(inst.MaxLmtSz), MaxMarketSize: positiveText(inst.MaxMktSz),
		MaxLeverage: positiveText(inst.Lever), ExpiresAt: millisToRFC3339(inst.ExpTime), GeneratedAt: s.opts.Now().UTC()}
	if inst.InstType == okx.InstSpot {
		info.SizeUnit = unitBase
	}
	if inst.InstType == okx.InstSwap {
		info.ExpiresAt = ""
	}
	ticker, err := s.ex.Ticker(ctx, instID)
	if err != nil {
		return nil, zero, fmt.Errorf("market price: %w", err)
	}
	last := decimal(ticker.Last)
	if last != nil && last.Sign() > 0 {
		info.LastPrice = rate(last)
		if open := decimal(ticker.Open24h); open != nil && open.Sign() > 0 {
			info.Change24hPct = pctChange(last, open)
		}
		if m, err := s.market(ctx); err == nil {
			if v := notionalUSDT(m.graph, inst, decimal(inst.MinSz), last, unitBase); v != nil {
				info.MinOrderValueUSDT = fixed(v, 4)
			}
		}
	}
	if bid := decimal(ticker.BidPx); bid != nil && bid.Sign() > 0 {
		info.BidPrice = rate(bid)
	}
	if ask := decimal(ticker.AskPx); ask != nil && ask.Sign() > 0 {
		info.AskPrice = rate(ask)
	}
	return nil, info, nil
}

func parseOrderRef(in orderInput) (string, string, string, error) {
	instID, err := parseInstrument(in.Instrument)
	if err != nil {
		return "", "", "", err
	}
	ordID, clOrdID := strings.TrimSpace(in.OrderID), strings.TrimSpace(in.ClientOrderID)
	if ordID == "" && clOrdID == "" {
		return "", "", "", fmt.Errorf("pass order_id or client_order_id")
	}
	for _, id := range []string{ordID, clOrdID} {
		if id != "" && !orderIDPattern.MatchString(id) {
			return "", "", "", fmt.Errorf("order IDs are letters and digits only, at most 32")
		}
	}
	return instID, ordID, clOrdID, nil
}

// OrderStatus is one order as OKX reports it now.
type OrderStatus struct {
	GeneratedAt time.Time `json:"generated_at"`
	Order       OrderView `json:"order"`
	DemoTrading bool      `json:"demo_trading,omitempty"`
}

func (s *service) getOrder(ctx context.Context, _ *mcp.CallToolRequest, in orderInput) (*mcp.CallToolResult, OrderStatus, error) {
	var zero OrderStatus
	instID, ordID, clOrdID, err := parseOrderRef(in)
	if err != nil {
		return nil, zero, err
	}
	if _, err := s.requireKey(ctx); err != nil {
		return nil, zero, err
	}
	o, err := s.ex.OrderDetails(ctx, instID, ordID, clOrdID)
	if err != nil {
		return nil, zero, fmt.Errorf("order: %w", err)
	}
	views := []OrderView{regularOrderView(o)}
	warnings := []string{}
	_, _ = s.addMarketContext(ctx, views, &warnings)
	out := OrderStatus{GeneratedAt: s.opts.Now().UTC(), Order: views[0], DemoTrading: s.opts.Demo}
	if s.opts.HideAmounts {
		out.Order.hideAmounts()
	}
	return nil, out, nil
}

// isMultiple reports whether n is a whole multiple of step.
func isMultiple(n, step *big.Rat) bool {
	if step == nil || step.Sign() <= 0 {
		return true
	}
	return new(big.Rat).Quo(n, step).IsInt()
}

func formatStep(step okx.Text) string {
	if n := decimal(step); n != nil {
		return portfolio.FormatRate(n)
	}
	return string(step)
}
