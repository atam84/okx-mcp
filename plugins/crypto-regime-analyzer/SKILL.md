# crypto-regime-analyzer

Dans `components`, donner pour chaque composante présente un booléen `data_available` et, si vrai, un nombre `score` de 0 à 100. Les poids en pourcentage sont 25 pour `btc_trend`, 20 pour `alt_breadth`, 15 pour chacun de `dominance`, `funding`, `drawdown_vol` et 10 pour `momentum_thrust`.

En dessous de quatre composantes disponibles ou de 65 % du poids initial, la zone vaut `UNKNOWN` et le score vaut `null`. Sinon la moyenne pondérée est normalisée puis arrondie au dixième, avec égalités au pair. Dès 80 la zone vaut `RISK_ON`, dès 40 elle vaut `NEUTRAL`, en dessous elle vaut `RISK_OFF`. Les poids affichés sont arrondis à quatre décimales.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help crypto-regime-analyzer
okx-mcp plugins test crypto-regime-analyzer
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `crypto-regime-analyzer` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
