# pre-trade-discipline-gate

[English](README.md) · **Français**

Évalue une checklist de discipline hors ligne, sans ordre ni historique, avec les rapports de régime et de coupe-circuit fournis.

Fournir une liste `candidates` non vide et une date `as_of`. Utiliser des chaînes décimales pour les risques. Un candidat exploitable n’obtient `GO` qu’avec les deux rapports : `market_regime`, le résultat de crypto-regime-analyzer avec l’heure RFC 3339 `as_of` de ses données (`RISK_ON` ou `NEUTRAL`, 24 heures au plus), et `circuit_breaker`, le résultat de drawdown-circuit-breaker du même jour UTC (`TRADING_ALLOWED`). Un rapport absent, ancien ou défensif laisse `REVIEW_REQUIRED`. `COOLDOWN` ou `HALTED` donne `NO_GO`. Une entrée sans stop prédéfini reste `NO_GO`, sauf un achat qui referme une vente Spot exécutée et cite l’identifiant OKX de la vente dans `closes`, comme le `place_order` d’okx-mcp l’accepte : `closes` remplace alors `stop_predefined`, les autres contrôles s’appliquent, et un identifiant mal formé donne `NO_GO`. `GO` reste indicatif : les ordres passent toujours les contrôles propres du serveur.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help pre-trade-discipline-gate
okx-mcp plugins test pre-trade-discipline-gate
```

Via MCP local, appeler `run_plugin` avec `id` égal à `pre-trade-discipline-gate` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/pre-trade-discipline-gate && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^pre-trade-discipline-gate$'
scripts/build-plugin.sh pre-trade-discipline-gate "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
