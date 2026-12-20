# trade-hypothesis-ideator

Indiquer le marché crypto, l’objectif, le contexte de stratégie et de marché et les deux listes de contraintes. Omettre hypotheses pour extraire uniquement les observations. Les indications de structure du marché sont les hypothèses fixes héritées du module Python et doivent être vérifiées pour l’instrument étudié.

Pour classer une à cinq fiches, fournir les champs du schéma, dont les preuves, les critères d’arrêt et six notes de 1 à 5. Le plugin recalcule priority_score avec les poids 25/20/20/15/10/10 et conserve l’ordre des ex æquo. Aucun appel à un modèle ni génération automatique de fiches.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help trade-hypothesis-ideator
okx-mcp plugins test trade-hypothesis-ideator
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `trade-hypothesis-ideator` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
