# signal-postmortem

Le tableau `postmortems` contient des signaux déjà classés et dont la période de cinq jours est terminée. Chaque ligne fournit `source_skill`, `outcome_category`, `predicted_direction` (LONG ou SHORT) et `realized_returns.5d`, rendement du prix en fraction. Par exemple −0,02 représente −2 %. Une ligne incomplète invalide le lot. Une liste vide donne `metrics: {}`.

La précision compare les vrais positifs aux vrais et faux positifs. Un faux positif sévère compte une fois. Les observations neutres et les changements de régime participent aux moyennes et à la proportion globale de faux positifs. Sans décision, la précision vaut zéro par convention. Le rendement du signal inverse le signe du rendement de prix pour un SHORT. Aucun coût supplémentaire n’est appliqué.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help signal-postmortem
okx-mcp plugins test signal-postmortem
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `signal-postmortem` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
