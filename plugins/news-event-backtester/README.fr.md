# News event backtester

[English](README.md) · [Guide](../../README.fr.md#analyse-des-actualités)

Rejouer un événement à la clôture minute suivante avec un coût par côté en points de base. Comparer le rendement net au rendement brut du BTC.

Exemple hors ligne, version 1.0.0-beta. Aucun ordre.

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

Depuis ce dossier, lancer `go test ./...` et `go build -o plugin .`. Voir le [contrat JSON](manifest.template.json) et le [guide de compilation](../../scripts/README.fr.md).
