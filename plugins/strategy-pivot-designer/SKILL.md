# strategy-pivot-designer

Regrouper les résultats successifs de backtest-expert pour une même stratégie dans history.iterations, sous eval, du plus ancien au plus récent. Renseigner history.strategy_id. Les numéros facultatifs doivent croître strictement et les dates avec fuseau ne peuvent reculer.

La méthode réutilise les coûts de l’évaluation. Un seul essai suffit pour le risque extrême, deux pour les coûts et le surajustement, trois pour le plateau. Une évaluation impossible ou un facteur de profit manquant sans exception NO_LOSSES peut imposer une revue.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help strategy-pivot-designer
okx-mcp plugins test strategy-pivot-designer
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `strategy-pivot-designer` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
