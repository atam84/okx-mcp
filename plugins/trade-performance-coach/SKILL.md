# trade-performance-coach

Fournir un objet `record` avec `trade_id` ou `review_id`. Les sections `planned`, `actual`, `risk_plan`, `monthly`, `journal`, `postmortem` et `summary` sont facultatives. Les indicateurs de suivi sont booléens, les risques en R, les prix dans la même devise et les directions LONG ou SHORT cohérentes. Les chaînes décimales sont acceptées.

Chaque avertissement coûte 15 points et chaque constat critique 30 dans sa catégorie. Les verdicts vont de `OK` à `COOL_DOWN` selon la gravité et les pertes consécutives. Les motifs détectés dans le journal sont des hypothèses. Les propositions restent à examiner par l’utilisateur. Le plugin ne modifie ni journal, ni règles, ni compte.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help trade-performance-coach
okx-mcp plugins test trade-performance-coach
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `trade-performance-coach` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
