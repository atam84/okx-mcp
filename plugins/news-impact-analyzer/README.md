# News impact analyzer

[Français](README.fr.md) · [Guide](../../README.md#news-analysis)

Classify a dated headline and report prior price reaction in basis points. Tone is a lexical heuristic, not a forecast.

Offline example for version 1.0.1-beta. No orders.

```json
{
  "article": {
    "title": "Cardano announces partnership",
    "source": "example",
    "url": "https://example.org/ada",
    "published_ms": 1000,
    "received_ms": 1500,
    "available_ms": 1600
  },
  "as_of_ms": 2000,
  "before": 1,
  "current": 1.02
}
```

From this directory run `go test ./...` and `go build -o plugin .`. See the [JSON contract](manifest.template.json) and [build guide](../../scripts/README.md).
