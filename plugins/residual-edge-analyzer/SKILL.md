# residual-edge-analyzer

Aligner les séries chronologiques par date dans la même unité. Fournir une colonne par facteur nommé (1 à 10) et plus d’observations que de coefficients, constante comprise. Exclure les colonnes constantes ou colinéaires.

Les rendements actifs retranchent la partie expliquée par les facteurs, les résidus retranchent aussi la constante. L’ajustement décrit l’échantillon fourni. Contrôler séparément les dates, les coûts et la disponibilité historique des données.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help residual-edge-analyzer
okx-mcp plugins test residual-edge-analyzer
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `residual-edge-analyzer` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
