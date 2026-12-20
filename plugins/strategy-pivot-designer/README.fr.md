# strategy-pivot-designer

[English](README.md) · **Français**

Détecte les plateaux, les risques et la sensibilité aux coûts d’une suite de backtests.

Fournir un `history` pour un `strategy_id` avec des `iterations` chronologiques. Placer le résultat de `backtest-expert` dans chaque `eval`. Un facteur de profit manquant peut imposer une revue dès le deuxième essai.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help strategy-pivot-designer
okx-mcp plugins test strategy-pivot-designer
```

Via MCP local, appeler `run_plugin` avec `id` égal à `strategy-pivot-designer` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/strategy-pivot-designer && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^strategy-pivot-designer$'
scripts/build-plugin.sh strategy-pivot-designer "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
