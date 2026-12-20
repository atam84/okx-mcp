# drawdown-circuit-breaker

Fournir `account_size` positif, `as_of` (jour AAAA-MM-JJ inclus ou horodatage ISO) et `theses`. Chaque thèse requiert un `thesis_id` unique, un `ticker`, un `status` et un `status_history` avec les événements datés `at`. Les résultats `realized_pnl` et le capital doivent partager la même devise. Les écritures futures sont exclues. Sans écriture et avec un historique valide, le résultat de clôture peut être déduit de `outcome.pnl_dollars`.

Dans `config`, les limites inclusives par défaut sont de 2 % par jour (`max_daily_loss_pct`), 5 % depuis le lundi (`weekly_drawdown_pct`) et 8 % depuis le premier du mois (`monthly_drawdown_pct`). Deux clôtures perdantes (`losing_streak_n`) déclenchent 24 heures de pause (`cooldown_hours`). Une incohérence bloquante ou un seuil de pertes atteint a priorité sur cette pause. Les libellés de sortie ne changent aucun réglage de trading.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help drawdown-circuit-breaker
okx-mcp plugins test drawdown-circuit-breaker
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `drawdown-circuit-breaker` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
