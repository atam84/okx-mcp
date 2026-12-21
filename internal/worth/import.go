package worth

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"sort"
	"strings"
	"time"

	"okx-mcp/internal/datastore"
)

// ImportFile is a baseline, declared flows and snapshots, in the shape of
// okx-trading's state.json: other keys are ignored. Amounts are USDT
// values on arrival; qty, when given for a coin, keeps it held as that
// coin in the benchmark.
type ImportFile struct {
	Baseline    *importHoldings  `json:"baseline"`
	Deposits    []importFlow     `json:"deposits"`
	Withdrawals []importFlow     `json:"withdrawals"`
	Snapshots   []importHoldings `json:"snapshots"`
}

type importHoldings struct {
	Time     string                 `json:"time"`
	Holdings map[string]json.Number `json:"holdings"`
	Prices   map[string]json.Number `json:"prices"`
	Note     string                 `json:"note"`
}

type importFlow struct {
	Time   string       `json:"time"`
	Amount *json.Number `json:"amount"`
	Asset  string       `json:"asset"`
	Qty    *json.Number `json:"qty"`
	Note   string       `json:"note"`
}

// Imported is what an import file holds once checked.
type Imported struct {
	Baseline  *datastore.EquityBaseline
	Flows     []datastore.CashFlow
	Snapshots []datastore.EquitySnapshot
}

const maxNote = 200

func note(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxNote {
		s = s[:maxNote]
	}
	return s
}

func parseTime(s, what string) (int64, error) {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("%s: time must be RFC 3339, such as 2026-11-01T14:57:00Z", what)
	}
	return t.UnixMilli(), nil
}

func decimalText(n json.Number, what string, positive bool) (string, *big.Rat, error) {
	r, ok := rat(string(n))
	if !ok || r.Sign() < 0 || positive && r.Sign() == 0 {
		return "", nil, fmt.Errorf("%s must be a %s number", what, map[bool]string{true: "positive", false: "non-negative"}[positive])
	}
	return portfolio8(r), r, nil
}

// portfolio8 keeps up to 12 decimals: enough for coin quantities and prices.
func portfolio8(r *big.Rat) string {
	s := r.FloatString(12)
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, ".")
}

func holdings(in importHoldings, what string) (map[string]string, map[string]string, error) {
	h, p := map[string]string{}, map[string]string{}
	for asset, q := range in.Holdings {
		a := strings.ToUpper(strings.TrimSpace(asset))
		text, _, err := decimalText(q, what+" "+asset+" quantity", false)
		if err != nil {
			return nil, nil, err
		}
		h[a] = text
	}
	for asset, v := range in.Prices {
		a := strings.ToUpper(strings.TrimSpace(asset))
		text, _, err := decimalText(v, what+" "+asset+" price", true)
		if err != nil {
			return nil, nil, err
		}
		p[a] = text
	}
	return h, p, nil
}

// ReadImport parses and checks an import file.
func ReadImport(r io.Reader) (Imported, error) {
	data, err := io.ReadAll(io.LimitReader(r, 64<<20))
	if err != nil {
		return Imported{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var f ImportFile
	if err := dec.Decode(&f); err != nil {
		return Imported{}, fmt.Errorf("import: %w", err)
	}
	var out Imported
	if f.Baseline != nil {
		ts, err := parseTime(f.Baseline.Time, "baseline")
		if err != nil {
			return out, err
		}
		h, p, err := holdings(*f.Baseline, "baseline")
		if err != nil {
			return out, err
		}
		if _, missing := value(h, p); len(missing) > 0 {
			return out, fmt.Errorf("baseline lacks %s", strings.Join(missing, ", "))
		}
		if len(h) == 0 {
			return out, errors.New("baseline holds nothing")
		}
		out.Baseline = &datastore.EquityBaseline{TsMS: ts, Holdings: h, Prices: p, Note: note(f.Baseline.Note)}
	}
	seen := map[string]bool{}
	for _, list := range []struct {
		name  string
		flows []importFlow
		sign  int
	}{{"deposit", f.Deposits, 1}, {"withdrawal", f.Withdrawals, -1}} {
		for i, in := range list.flows {
			what := fmt.Sprintf("%s %d", list.name, i+1)
			ts, err := parseTime(in.Time, what)
			if err != nil {
				return out, err
			}
			if in.Amount == nil {
				return out, fmt.Errorf("%s: amount (USDT value on arrival) is required", what)
			}
			amount, amountRat, err := decimalText(*in.Amount, what+" amount", true)
			if err != nil {
				return out, err
			}
			asset := strings.ToUpper(strings.TrimSpace(in.Asset))
			if asset == "" {
				asset = USDT
			}
			qty := ""
			switch {
			case asset == USDT:
				qty = amount
			case in.Qty != nil && string(*in.Qty) != "" && string(*in.Qty) != "0":
				if qty, _, err = decimalText(*in.Qty, what+" qty", true); err != nil {
					return out, err
				}
			}
			value := amountRat
			if list.sign < 0 {
				value = new(big.Rat).Neg(value)
				if qty != "" {
					qty = "-" + qty
				}
			}
			sum := sha256.Sum256([]byte(strings.Join([]string{list.name, in.Time, asset, qty, amount}, "|")))
			key := "declared:" + hex.EncodeToString(sum[:10])
			if seen[key] {
				return out, fmt.Errorf("%s is listed twice", what)
			}
			seen[key] = true
			out.Flows = append(out.Flows, datastore.CashFlow{Key: key, Source: "declared", TsMS: ts, Ccy: asset, Qty: qty,
				Value: portfolio8(value), Note: note(in.Note)})
		}
	}
	for i, in := range f.Snapshots {
		what := fmt.Sprintf("snapshot %d", i+1)
		ts, err := parseTime(in.Time, what)
		if err != nil {
			return out, err
		}
		h, p, err := holdings(in, what)
		if err != nil {
			return out, err
		}
		total, missing := value(h, p)
		s := datastore.EquitySnapshot{TsMS: ts, Source: "import", Value: fmtRat(total), Holdings: h, Prices: p, Note: note(in.Note)}
		if len(missing) > 0 {
			s.Partial = true
			s.Note = note("unpriced: " + strings.Join(missing, ", "))
		}
		out.Snapshots = append(out.Snapshots, s)
	}
	sort.SliceStable(out.Snapshots, func(a, b int) bool { return out.Snapshots[a].TsMS < out.Snapshots[b].TsMS })
	if out.Baseline == nil && len(out.Flows) == 0 && len(out.Snapshots) == 0 {
		return out, errors.New("import: no baseline, deposits, withdrawals or snapshots in the file")
	}
	return out, nil
}
