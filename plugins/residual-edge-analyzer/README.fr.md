# residual-edge-analyzer

[English](README.md) · **Français**

Estime une régression multifactorielle avec constante et erreurs types de Newey-West.

Aligner `strategy_returns` avec une à dix colonnes `factor_columns` et des `factor_names` distincts. Prévoir au moins deux observations de plus que de facteurs. Les facteurs constants ou colinéaires sont refusés.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help residual-edge-analyzer
okx-mcp plugins test residual-edge-analyzer
```

Via MCP local, appeler `run_plugin` avec `id` égal à `residual-edge-analyzer` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/residual-edge-analyzer && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^residual-edge-analyzer$'
scripts/build-plugin.sh residual-edge-analyzer "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
