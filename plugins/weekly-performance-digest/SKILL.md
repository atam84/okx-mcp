# weekly-performance-digest

Fournir dans `theses` une ligne par clôture, avec le résultat cumulé `outcome.pnl_dollars` incluant les réductions. Le statut facultatif vaut CLOSED. La sélection de la semaine incombe à l’appelant. Les dates ISO sans fuseau sont en UTC. Les pourcentages s’additionnent en points et leur total est nul (JSON null) si une valeur manque.

Avec plusieurs devises, lire `summary.by_currency`. Les montants globaux MIXED, l’espérance et le facteur de profit agrègent les chiffres bruts sans conversion. Préciser `outcome.pnl_currency` pour éviter la devise par défaut USD.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help weekly-performance-digest
okx-mcp plugins test weekly-performance-digest
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `weekly-performance-digest` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
