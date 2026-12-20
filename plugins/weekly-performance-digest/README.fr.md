# weekly-performance-digest

[English](README.md) · **Français**

Calcule les statistiques des clôtures sélectionnées pour une semaine.

Sélectionner la semaine avant l’appel. Fournir une ligne par clôture avec `outcome.pnl_dollars` cumulé. En cas de devises `MIXED`, consulter `by_currency` car les totaux sont sans conversion.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help weekly-performance-digest
okx-mcp plugins test weekly-performance-digest
```

Via MCP local, appeler `run_plugin` avec `id` égal à `weekly-performance-digest` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/weekly-performance-digest && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^weekly-performance-digest$'
scripts/build-plugin.sh weekly-performance-digest "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
