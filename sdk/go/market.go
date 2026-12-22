package plugin

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"time"
)

// MarketFile is the name of the public market data the core writes in the
// plugin's private working directory when the manifest declares
// data_requests. The request names it in Request.Market.
const MarketFile = "market.json"

// MaxMarket bounds the supplied market data.
const MaxMarket = 64 << 20

// Market is the public data the core collected for one request. Nothing in it
// is private: no key, balance or order.
type Market struct {
	// AsOf is the decision time. Candle windows end at the last close at or
	// before it. Tickers and instrument states are always current.
	AsOf        time.Time `json:"as_of"`
	GeneratedAt time.Time `json:"generated_at"`
	Days        int       `json:"days"`
	// Offline means only the local data store was read.
	Offline     bool               `json:"offline"`
	Instruments []MarketInstrument `json:"instruments"`
	Unavailable []Unavailable      `json:"unavailable"`
	// NewsChecked and UnlocksChecked tell an empty list from a source that
	// was not read.
	NewsChecked    bool     `json:"news_checked"`
	UnlocksChecked bool     `json:"unlocks_checked"`
	Notes          []string `json:"notes"`
}

type MarketInstrument struct {
	Instrument string `json:"instrument"`
	Base       string `json:"base"`
	// Category is OKX's asset category of the base: crypto, stocks,
	// commodities, forex, bonds, or empty when unknown.
	Category string            `json:"category"`
	State    string            `json:"state"`
	Ticker   *Ticker           `json:"ticker,omitempty"`
	Candles  map[string]Series `json:"candles,omitempty"`
	News     []NewsItem        `json:"news,omitempty"`
	Unlocks  []Unlock          `json:"unlocks,omitempty"`
}

type Ticker struct {
	Time          time.Time `json:"time"`
	Last          float64   `json:"last"`
	Bid           float64   `json:"bid"`
	BidSize       float64   `json:"bid_size"`
	Ask           float64   `json:"ask"`
	AskSize       float64   `json:"ask_size"`
	Volume24hUSDT float64   `json:"volume_24h_usdt"`
}

// Series holds the confirmed candles of one timeframe in [Start, End),
// ascending. Missing counts the slots without a confirmed candle.
type Series struct {
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Missing int       `json:"missing"`
	Fetched int       `json:"fetched"`
	Bars    []Bar     `json:"bars"`
}

// Bar travels as [open_ms, open, high, low, close, volume_usdt].
type Bar struct {
	OpenMS                             int64
	Open, High, Low, Close, VolumeUSDT float64
}

func (b Bar) MarshalJSON() ([]byte, error) {
	out := strconv.AppendInt([]byte{'['}, b.OpenMS, 10)
	for _, v := range []float64{b.Open, b.High, b.Low, b.Close, b.VolumeUSDT} {
		out = strconv.AppendFloat(append(out, ','), v, 'g', -1, 64)
	}
	return append(out, ']'), nil
}

func (b *Bar) UnmarshalJSON(raw []byte) error {
	var row [6]json.Number
	if err := json.Unmarshal(raw, &row); err != nil {
		return err
	}
	ts, err := row[0].Int64()
	if err != nil {
		return err
	}
	var v [5]float64
	for i := range v {
		if v[i], err = row[i+1].Float64(); err != nil {
			return err
		}
	}
	*b = Bar{ts, v[0], v[1], v[2], v[3], v[4]}
	return nil
}

// NewsItem is a locally stored headline about the base asset. Titles are
// untrusted third-party text.
type NewsItem struct {
	Published time.Time `json:"published"`
	Category  string    `json:"category"`
	Tone      string    `json:"tone"`
	Uncertain bool      `json:"uncertain"`
	Source    string    `json:"source"`
	Title     string    `json:"title"`
}

// Unlock is a scheduled token unlock from the local calendar. Conflict marks
// an event that another source reports differently.
type Unlock struct {
	Time           time.Time `json:"time"`
	Quantity       *float64  `json:"quantity,omitempty"`
	PctCirculating *float64  `json:"pct_circulating,omitempty"`
	Category       string    `json:"category,omitempty"`
	Source         string    `json:"source"`
	Conflict       bool      `json:"conflict"`
}

type Unavailable struct {
	Instrument string `json:"instrument"`
	Reason     string `json:"reason"`
}

// ReadMarket reads the supplied market data from the working directory.
func ReadMarket(name string) (Market, error) {
	var m Market
	if name != MarketFile {
		return m, errors.New("no market data supplied")
	}
	f, err := os.Open(name)
	if err != nil {
		return m, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxMarket+1))
	if err != nil {
		return m, err
	}
	if len(raw) > MaxMarket {
		return m, errors.New("market data too large")
	}
	// Unknown fields are accepted so that a newer core can add data.
	if err := json.Unmarshal(raw, &m); err != nil {
		return Market{}, errors.New("invalid market data")
	}
	return m, nil
}

// HandleMarket is Handle for a plugin whose manifest declares data_requests:
// analyze also receives the market data the core supplied.
func HandleMarket[I, O any](r io.Reader, w io.Writer, id string, analyze func(I, Market) (O, error)) error {
	return handle(r, w, id, true, func(req Request, data I) (O, error) {
		m, err := ReadMarket(req.Market)
		if err != nil {
			var zero O
			return zero, err
		}
		return analyze(data, m)
	})
}

// MainMarket is Main for a plugin that receives market data.
func MainMarket[I, O any](id string, analyze func(I, Market) (O, error)) {
	if HandleMarket(os.Stdin, os.Stdout, id, analyze) != nil {
		os.Exit(1)
	}
}
