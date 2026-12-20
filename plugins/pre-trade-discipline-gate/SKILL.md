# pre-trade-discipline-gate

Fournir une date ou un horodatage ISO `as_of` et une liste non vide `candidates`. Une date seule désigne la fin de la journée UTC. Chaque candidat doit fournir `symbol`. Pour une intention `order_intent` telle que `ENTRY_READY`, confirmer explicitement `entry_in_written_plan`, `stop_predefined` et `size_within_plan`. Fournir `planned_risk_dollars` et `actual_risk_dollars` dans la même devise, en chaînes décimales pour conserver la précision.

Une confirmation manquante ou un dépassement entraîne `NO_GO`. En l’absence des rapports externes, une intention conforme reste en `REVIEW_REQUIRED`. Une liste de surveillance seule produit `NO_ACTIONABLE_ORDERS`. La sortie ne peut jamais autoriser un ordre.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help pre-trade-discipline-gate
okx-mcp plugins test pre-trade-discipline-gate
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `pre-trade-discipline-gate` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
