package news

// Point represents a confirmed minute close and the simultaneous BTC-USDT benchmark.
type Point struct {
	MS        int64   `json:"ms"`
	Price     float64 `json:"price"`
	Volume    float64 `json:"volume"`
	Benchmark float64 `json:"benchmark"`
}
