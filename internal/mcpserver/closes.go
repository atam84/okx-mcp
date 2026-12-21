package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"okx-mcp/internal/okx"
	"okx-mcp/internal/riskstate"
)

// A Spot buy may reference the executed sale it closes instead of an entry
// plan. The server reads the sale on OKX and bounds the buys that reference
// it by its net proceeds. The per-order cap and the drawdown guard still apply.
const (
	closesWindow   = 90 * 24 * time.Hour // depth of the OKX order history
	closesInFlight = 2 * time.Minute     // a reserved buy OKX does not list yet
)

// OKX order IDs are numeric.
var saleIDPattern = regexp.MustCompile(`^[0-9]{1,32}$`)

// closeRecord is one closing buy, appended before it is sent. It links the
// buy to its sale for later accounting by strategy.
type closeRecord struct {
	AtMS       int64  `json:"at_ms"`
	Instrument string `json:"instrument"`
	Sale       string `json:"sale_order_id"`
	Kind       string `json:"kind"` // order or trigger
	ClientID   string `json:"client_order_id"`
	Value      string `json:"value_quote"`
}

type closeTicket struct {
	path   string
	rec    closeRecord
	unlock func()
}

func (t *closeTicket) release() {
	if t != nil && t.unlock != nil {
		t.unlock()
		t.unlock = nil
	}
}

// record appends the reservation while the lock is held, before sending.
func (t *closeTicket) record() error {
	f, err := os.OpenFile(t.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return fmt.Errorf("closes: ledger unavailable: %w", err)
	}
	err = json.NewEncoder(f).Encode(t.rec)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("closes: ledger unavailable: %w", err)
	}
	return nil
}

// quoteValue is the buy's value in the pair's quote currency.
func quoteValue(o preparedOrder) *big.Rat {
	size := decimal(okx.Text(o.request.Sz))
	if size == nil {
		return nil
	}
	if o.request.TgtCcy == "quote_ccy" {
		return size
	}
	if o.ref == nil {
		return nil
	}
	return new(big.Rat).Mul(size, o.ref)
}

// checkClose validates the referenced sale and the remaining capacity under
// a per-account lock. The caller records the ticket before sending and
// releases it afterwards, so concurrent closing buys cannot both pass.
func (s *service) checkClose(ctx context.Context, o preparedOrder, saleID, kind, clientID string, plan *entryPlan) (*closeTicket, error) {
	saleID = strings.TrimSpace(saleID)
	switch {
	case plan != nil:
		return nil, errors.New("closes: give either plan or closes, not both")
	case o.inst.InstType != okx.InstSpot || o.request.Side != "buy":
		return nil, errors.New("closes applies only to Spot buys")
	case !saleIDPattern.MatchString(saleID):
		return nil, errors.New("closes must be the OKX order ID of the sale")
	case o.request.OrdType == "market" && o.request.TgtCcy != "quote_ccy":
		return nil, errors.New("closes: size a market closing buy in the quote currency (size_unit quote) so its cost is known")
	}
	value := quoteValue(o)
	if value == nil || value.Sign() <= 0 {
		return nil, errors.New("closes: could not estimate the buy's value")
	}
	sale, err := s.ex.OrderDetails(ctx, o.inst.InstID, saleID, "")
	if err != nil {
		return nil, fmt.Errorf("closes: sale %s not found on %s: %w", saleID, o.inst.InstID, err)
	}
	filled, price := decimal(sale.AccFillSz), decimal(sale.AvgPx)
	at, _ := strconv.ParseInt(string(sale.UTime), 10, 64)
	now := s.opts.Now()
	switch {
	case sale.InstID != o.inst.InstID || sale.InstType != okx.InstSpot || sale.Side != "sell":
		return nil, fmt.Errorf("closes: order %s is not a Spot sell of %s", saleID, o.inst.InstID)
	case filled == nil || filled.Sign() <= 0 || price == nil || price.Sign() <= 0:
		return nil, fmt.Errorf("closes: sale %s has no execution", saleID)
	case at <= 0 || now.Sub(time.UnixMilli(at)) > closesWindow:
		return nil, fmt.Errorf("closes: sale %s is older than 90 days", saleID)
	}
	proceeds := new(big.Rat).Mul(filled, price)
	if fee := strings.TrimSpace(string(sale.Fee)); fee != "" && fee != "0" {
		n, ok := new(big.Rat).SetString(fee)
		if !ok || sale.FeeCcy != o.inst.QuoteCcy {
			return nil, fmt.Errorf("closes: sale %s paid its fee in another currency; use a plan", saleID)
		}
		proceeds.Add(proceeds, n) // OKX writes a charged fee as a negative amount
	}
	// One ledger per account, outside the account directories that hold peaks.
	root, err := s.riskDir()
	if err == nil {
		root = filepath.Join(root, "closes")
		err = os.MkdirAll(root, 0700)
	}
	if err != nil {
		return nil, fmt.Errorf("closes: ledger unavailable: %w", err)
	}
	account := riskstate.Dir(root, s.opts.Demo, o.cfg.UID)
	unlock, err := riskstate.Lock(account)
	if err != nil {
		return nil, fmt.Errorf("closes: ledger busy, retry shortly: %w", err)
	}
	ticket := &closeTicket{path: account + ".jsonl", unlock: unlock,
		rec: closeRecord{AtMS: now.UnixMilli(), Instrument: o.inst.InstID, Sale: saleID, Kind: kind, ClientID: clientID, Value: preciseDecimal(value)}}
	used, err := s.closingUse(ctx, ticket.path, o.inst.InstID, saleID, now)
	if err != nil {
		ticket.release()
		return nil, err
	}
	if total := new(big.Rat).Add(used, value); total.Cmp(proceeds) > 0 {
		ticket.release()
		return nil, fmt.Errorf("closes: buys closing sale %s would total %s %s, above its net proceeds of %s",
			saleID, preciseDecimal(total), o.inst.QuoteCcy, preciseDecimal(proceeds))
	}
	return ticket, nil
}

// closingUse sums what earlier buys closing the sale have spent or still
// hold in open orders, read from OKX. A stop-buy keeps its full value.
func (s *service) closingUse(ctx context.Context, path, instID, saleID string, now time.Time) (*big.Rat, error) {
	used := new(big.Rat)
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return used, nil
	}
	if err != nil {
		return nil, fmt.Errorf("closes: ledger unreadable: %w", err)
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var r closeRecord
		if err := json.Unmarshal(lines.Bytes(), &r); err != nil {
			return nil, errors.New("closes: ledger unreadable")
		}
		if r.Sale != saleID || r.Instrument != instID {
			continue
		}
		reserved := decimal(okx.Text(r.Value))
		if reserved == nil {
			return nil, errors.New("closes: ledger unreadable")
		}
		if r.Kind != "order" {
			used.Add(used, reserved)
			continue
		}
		o, err := s.ex.OrderDetails(ctx, instID, "", r.ClientID)
		var apiErr *okx.APIError
		if errors.As(err, &apiErr) && apiErr.Code == "51603" {
			// Never accepted, or canceled without a fill.
			if now.Sub(time.UnixMilli(r.AtMS)) < closesInFlight {
				used.Add(used, reserved)
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("closes: cannot read an earlier closing buy: %w", err)
		}
		spent := new(big.Rat)
		if n, p := decimal(o.AccFillSz), decimal(o.AvgPx); n != nil && p != nil {
			spent.Mul(n, p)
		}
		if o.State == "live" || o.State == "partially_filled" {
			// An open limit buy holds its remaining size at its current price.
			sz, px, n := decimal(o.Sz), decimal(o.Px), decimal(o.AccFillSz)
			if o.TgtCcy != "quote_ccy" && sz != nil && px != nil && n != nil {
				spent.Add(spent, new(big.Rat).Mul(new(big.Rat).Sub(sz, n), px))
			} else if spent.Cmp(reserved) < 0 {
				spent = reserved
			}
		}
		used.Add(used, spent)
	}
	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("closes: ledger unreadable: %w", err)
	}
	return used, nil
}
