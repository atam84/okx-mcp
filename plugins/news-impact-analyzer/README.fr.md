# News impact analyzer

[English](README.md) · [Guide](../../README.fr.md#analyse-des-actualités)

Classifier un titre daté et mesurer la réaction antérieure en points de base. La tonalité repose sur des mots-clés et ne prédit aucun rendement.

Exemple hors ligne, version 1.0.0-beta. Aucun ordre.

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

Depuis ce dossier, lancer `go test ./...` et `go build -o plugin .`. Voir le [contrat JSON](manifest.template.json) et le [guide de compilation](../../scripts/README.fr.md).
