# strategies/ — recherche et validation de stratégies (à adapter pour la crypto)

Quatre skills Claude copiées de [claude-trading-skills](https://github.com/tradermonty/claude-trading-skills)
(commit `163ceb4`, 8 novembre 2026, licence MIT : voir [`LICENSE`](LICENSE)). Elles aident à
formuler, tester et critiquer des stratégies ; elles ne passent aucun ordre.

Les skills d'analyse, de risque et de journal sont dans [`../skills/`](../skills/).

## Modifications faites à l'isolation

- Les chemins des `SKILL.md` et des scripts pointent vers `strategies/<skill>/` au lieu de `skills/<skill>/`.
- `trade-hypothesis-ideator` chargeait `candidate_contract.py` depuis la skill `edge-candidate-agent`,
  non copiée : le module est embarqué dans `scripts/pipeline/candidate_contract.py`.
- `strategy-pivot-designer` : son test de cohérence avec ce contrat lit la copie embarquée.
  Le test échoue désormais si elle manque, au lieu d'être ignoré.

Liens entre skills : `strategy-pivot-designer` exploite les résultats de `backtest-expert`,
et ses tickets suivent le même contrat que `trade-hypothesis-ideator`.

## Tests

Voir [`../skills/README.md`](../skills/README.md#tests) : une seule commande teste les deux dossiers.

## Plan d'adaptation crypto

| Priorité | Skill | Hypothèses « actions » relevées dans le code | Adaptation crypto |
|---|---|---|---|
| 1 | `backtest-expert` | Aucune dans le code : méthode et notation génériques | Ajouter à la méthode les frais OKX et le coût du funding des perpétuels dans les tests de slippage |
| 2 | `residual-edge-analyzer` | Annualisation sur 252 jours de bourse (`ANNUALIZATION_FACTORS`) ; références SPY / équipondéré | 365 jours ; BTC (ou BTC + ETH) comme référence, pour séparer le vrai avantage du simple bêta BTC |
| 3 | `trade-hypothesis-ideator` | Univers par défaut `us_equities` / S&P 500 ; familles d'entrée « breakout » et « gap-up » | Univers crypto (spot et perpétuels OKX). Remplacer les gaps, qui n'existent pas en 24/7, par des signaux crypto (funding, open interest, liquidations) |
| 3 | `strategy-pivot-designer` | Tickets au format du pipeline actions (contrat `edge-finder-candidate/v1`), dimension « secteur » | Même contrat que `trade-hypothesis-ideator` une fois celui-ci adapté |

`backtest-expert` est utilisable dès maintenant, à condition de lui fournir des résultats de
backtest qui comptent les frais et le funding.
