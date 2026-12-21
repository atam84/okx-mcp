# News scenario comparison

[English](README.md) · [Guide](../../README.fr.md#analyse-des-actualités)

Comparer la conservation et les ventes partielles ou totales pour un prix futur hypothétique fourni. Les résultats sont des scénarios sans valeur prédictive.

Exemple hors ligne, version 1.0.0-beta. Aucun ordre.

```json
{
  "quantity": 10,
  "price": 120,
  "future": 100,
  "cost_bps": 15
}
```

Depuis ce dossier, lancer `go test ./...` et `go build -o plugin .`. Voir le [contrat JSON](manifest.template.json) et le [guide de compilation](../../scripts/README.fr.md).
