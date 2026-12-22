package plugin

// Indicators are the technical indicators of one candle, computed on closes
// unless said otherwise. An absent value could not be computed.
type Indicators struct {
	// RSI14 is Wilder's RSI, 50 when the price never moved.
	RSI14 float64 `json:"rsi_14"`
	// ATR14 is Wilder's average true range, in price units.
	ATR14 *float64 `json:"atr_14,omitempty"`
	EMA20 float64  `json:"ema_20"`
	EMA50 float64  `json:"ema_50"`
	// SMA20 is also the middle Bollinger band.
	SMA20  float64  `json:"sma_20"`
	SMA50  float64  `json:"sma_50"`
	SMA200 *float64 `json:"sma_200,omitempty"`
	// MACD is EMA12 minus EMA26, MACDSignal its 9-period EMA and
	// MACDHistogram their difference.
	MACD          float64 `json:"macd"`
	MACDSignal    float64 `json:"macd_signal"`
	MACDHistogram float64 `json:"macd_histogram"`
	// The Bollinger bands are two population standard deviations from SMA20.
	BollingerUpper float64 `json:"bollinger_upper"`
	BollingerLower float64 `json:"bollinger_lower"`
	// VolumeRatio20 is the candle's USDT volume over the mean of the 20
	// candles before it.
	VolumeRatio20 *float64 `json:"volume_ratio_20,omitempty"`
}
