# News event backtester

[Français](README.fr.md) · [Guide](../../README.md#news-analysis)

Replay one event at the next minute close with a per-side cost in basis points. Compare net return with the gross BTC benchmark.

Offline example for version 1.0.0-beta. No orders.

```json
{
  "available_ms": 90000,
  "as_of_ms": 180000,
  "minutes": 1,
  "cost_bps": 10,
  "points": [
    {
      "ms": 120000,
      "price": 100,
      "volume": 50,
      "benchmark": 200
    },
    {
      "ms": 180000,
      "price": 103,
      "volume": 75,
      "benchmark": 202
    }
  ]
}
```

From this directory run `go test ./...` and `go build -o plugin .`. See the [JSON contract](manifest.template.json) and [build guide](../../scripts/README.md).
