# backtest-expert

Saisir les taux en points de pourcentage et la perte moyenne en valeur positive. Par défaut le modèle suppose par côté 0,10 % de frais Spot ou 0,05 % sur perpétuel, et 0,05 % de glissement. Pour crypto-perp, préciser avg_holding_hours. Le financement modélisé vaut par défaut 0,01 % par huit heures. Avec costs_included à true, les scénarios à 1,5 et 2 fois le coût déduisent seulement le supplément.

Le modèle compte comme test de glissement. Examiner les hypothèses, les alertes et les motifs bloquants. Le verdict Deploy est une étiquette de score sans effet opérationnel.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help backtest-expert
okx-mcp plugins test backtest-expert
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `backtest-expert` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
