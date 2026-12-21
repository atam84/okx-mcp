# trade-performance-coach

[English](README.md) · **Français**

Analyse le respect du plan, les risques et l’exécution d’une opération déjà enregistrée.

Inclure `trade_id` ou `review_id` dans `record`. Les objets facultatifs `planned`, `actual` et `risk_plan` précisent le contexte. Exprimer `risk_r` en unités de risque. La règle de maintien du processus n’apparaît qu’avec `overall_verdict` à `OK`. Un autre verdict sans règle correspondante demande de consigner comment chaque constat sera évité.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help trade-performance-coach
okx-mcp plugins test trade-performance-coach
```

Via MCP local, appeler `run_plugin` avec `id` égal à `trade-performance-coach` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/trade-performance-coach && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^trade-performance-coach$'
scripts/build-plugin.sh trade-performance-coach "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
