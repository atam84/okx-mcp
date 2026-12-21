# backtest-expert

[English](README.md) · **Français**

Évalue cinq dimensions d’un backtest Spot ou perpétuel et la résistance aux coûts.

Utiliser `crypto-spot` ou `crypto-perp`, des taux en points de pourcentage et des pertes en valeur positive. Préciser `avg_holding_hours` pour les perpétuels et `costs_included` pour les résultats nets. `years_tested` accepte les fractions : 179 jours valent environ `0.49`. Avec `slippage_tested` à false, Execution Realism vaut 0 et la décision ne dépasse pas `VALIDATION_REQUIRED`. Sous 5 ans, la décision est aussi plafonnée à ce niveau. Aucun verdict ne lance le trading.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help backtest-expert
okx-mcp plugins test backtest-expert
```

Via MCP local, appeler `run_plugin` avec `id` égal à `backtest-expert` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/backtest-expert && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^backtest-expert$'
scripts/build-plugin.sh backtest-expert "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
