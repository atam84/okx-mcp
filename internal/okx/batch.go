package okx

import (
	"context"
	"fmt"
	"net/http"
)

const batchPath = "/api/v5/trade/batch-orders"
const MaxBatchOrders = 20

func (c *Client) PlaceBatchOrders(ctx context.Context, req []OrderRequest) ([]OrderAck, error) {
	if len(req) < 1 || len(req) > MaxBatchOrders {
		return nil, fmt.Errorf("expected 1 to %d orders", MaxBatchOrders)
	}
	seen := map[string]bool{}
	for _, r := range req {
		if r.ClOrdID == "" || seen[r.ClOrdID] {
			return nil, fmt.Errorf("batch requires distinct client order IDs")
		}
		seen[r.ClOrdID] = true
	}
	var rows []OrderAck
	if err := c.call(ctx, http.MethodPost, batchPath, nil, req, &rows); err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].SMsg = cleanMessage(string(rows[i].SCode), rows[i].SMsg)
	}
	return rows, nil
}
