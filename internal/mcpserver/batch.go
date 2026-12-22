package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
)

type batchInput struct {
	Orders []placeOrderInput `json:"orders" jsonschema:"1 to 20 regular place_order requests. Confirm each with the user before submission"`
}
type BatchItem struct {
	Instrument string  `json:"instrument"`
	ClientID   string  `json:"client_order_id"`
	OrderID    string  `json:"order_id,omitempty"`
	Status     string  `json:"status" jsonschema:"accepted, rejected or unknown. Check unknown by client ID before doing anything else"`
	Code       string  `json:"code,omitempty"`
	Message    string  `json:"message,omitempty"`
	Estimate   *string `json:"estimated_value_usdt"`
	Tag        string  `json:"tag,omitempty"`
}
type BatchResult struct {
	Demo     bool        `json:"demo_trading"`
	Results  []BatchItem `json:"results" jsonschema:"one result per input in the original order, acceptance is not a fill"`
	Accepted int         `json:"accepted"`
	Rejected int         `json:"rejected"`
	Unknown  int         `json:"unknown"`
	Notes    []string    `json:"notes,omitempty"`
}

func (s *service) placeBatchOrders(ctx context.Context, _ *mcp.CallToolRequest, in batchInput) (_ *mcp.CallToolResult, _ BatchResult, failure error) {
	sent := false
	defer s.auditRefusal("place_batch_orders", &sent, &failure)
	var zero BatchResult
	if len(in.Orders) < 1 || len(in.Orders) > okx.MaxBatchOrders {
		return nil, zero, fmt.Errorf("expected 1 to %d orders", okx.MaxBatchOrders)
	}
	cfg, err := s.requireTradeKey(ctx)
	if err != nil {
		return nil, zero, err
	}
	req := make([]okx.OrderRequest, len(in.Orders))
	out := BatchResult{Demo: s.opts.Demo, Results: make([]BatchItem, len(req))}
	risk := new(big.Rat)
	increasing := false
	totals := map[string]*big.Rat{}
	rows := make([]datastore.JournalOrder, len(in.Orders))
	var buys []budgetBuy
	at := s.opts.Now().UnixMilli()
	for i, item := range in.Orders {
		if strings.TrimSpace(item.Closes) != "" {
			return nil, zero, fmt.Errorf("orders[%d], batch not submitted: closes is not accepted in a batch; place each closing buy with place_order", i)
		}
		order, err := s.prepareOrder(ctx, item, &cfg)
		if err != nil {
			return nil, zero, fmt.Errorf("orders[%d], batch not submitted: %w", i, err)
		}
		increasing = increasing || order.increasesRisk()
		if order.spotBuy() {
			buys = append(buys, budgetBuy{tag: order.tag, value: order.value})
		}
		req[i] = order.request
		rows[i] = order.journalRow("place_batch_orders", item.Plan, "", at)
		id := order.request.InstID
		if order.result.LimitApplies {
			if totals[id] == nil {
				totals[id] = new(big.Rat)
			}
			if totals[id].Add(totals[id], order.value).Cmp(s.maxOrder()) > 0 {
				return nil, zero, fmt.Errorf("combined value of orders for %s exceeds the per-order limit, batch not submitted", id)
			}
		}
		loss, err := s.orderRisk(order, item.Plan)
		if err != nil {
			return nil, zero, fmt.Errorf("orders[%d]: %w", i, err)
		}
		if risk.Add(risk, loss).Cmp(s.riskCap()) > 0 {
			return nil, zero, fmt.Errorf("combined risk exceeds batch limit")
		}
		out.Results[i] = BatchItem{Instrument: id, ClientID: req[i].ClOrdID, Estimate: order.result.EstimatedValueUSDT}
	}
	release, err := s.checkBudgets(ctx, cfg.UID, buys)
	if err != nil {
		return nil, zero, err
	}
	defer release()
	if err := s.checkDrawdown(ctx, cfg.UID, increasing); err != nil {
		return nil, zero, err
	}
	jt, err := s.journalIntent(ctx, "place_batch_orders", cfg.UID, increasing, rows...)
	if err != nil {
		return nil, zero, err
	}
	sent = true
	acks, err := s.ex.PlaceBatchOrders(ctx, req)
	if err != nil {
		var api *okx.APIError
		if !okx.OutcomeUnknown(err) && !(errors.As(err, &api) && api.Status >= 500) {
			return nil, zero, err
		}
		acks = nil
	}
	// Correlate by client ID. A missing or repeated ID cannot safely be
	// attributed by its index after a partial response.
	byID := map[string][]okx.OrderAck{}
	for _, a := range acks {
		byID[a.ClOrdID] = append(byID[a.ClOrdID], a)
	}
	for i := range out.Results {
		r := &out.Results[i]
		r.Status = "unknown"
		if matches := byID[r.ClientID]; len(matches) == 1 {
			a := matches[0]
			r.Code = string(a.SCode)
			if r.Code == "0" && a.OrdID != "" {
				r.OrderID, r.Status = a.OrdID, "accepted"
			} else if r.Code != "" && r.Code != "0" && !okx.OutcomeUnknown(&okx.APIError{Code: r.Code}) {
				r.Status, r.Message = "rejected", a.SMsg
			}
		}
		switch r.Status {
		case "accepted":
			out.Accepted++
			jt.accepted(ctx, i, r.OrderID, "live")
		case "rejected":
			out.Rejected++
			jt.update(ctx, i, datastore.OrderChange{State: "rejected"}, "rejected", r.Code+" "+r.Message)
		default:
			out.Unknown++
			r.Message = "Do not resubmit. Check get_order with this instrument and client_order_id."
			jt.update(ctx, i, datastore.OrderChange{State: "unknown"}, "unknown", "no clear acknowledgement")
		}
		r.Tag = rows[i].Tag
	}
	if jt.err != nil {
		out.Notes = append(out.Notes, "the order journal could not record this batch ("+jt.err.Error()+"); the next journal sync reads it from OKX")
	}
	return nil, out, nil
}
