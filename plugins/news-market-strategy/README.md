# News scenario comparison

[Français](README.fr.md) · [Guide](../../README.md#news-analysis)

Compare holding and partial or full exits under a user-supplied hypothetical price. Results are scenarios, never predictions.

Offline example for version 1.0.0-beta. No orders.

```json
{
  "quantity": 10,
  "price": 120,
  "future": 100,
  "cost_bps": 15
}
```

From this directory run `go test ./...` and `go build -o plugin .`. See the [JSON contract](manifest.template.json) and [build guide](../../scripts/README.md).
