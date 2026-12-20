# trader-memory-core

Fournir `thesis` au format du schéma du manifeste. Inclure l’identifiant, le symbole, les dates de création et de mise à jour, le type, l’énoncé, l’origine, le statut et l’historique depuis `IDEA`. Les horodatages comprennent le fuseau et les secondes.

L’ouverture passe par `ENTRY_READY`. Les clôtures partielles peuvent se répéter. Une thèse clôturée ou invalidée ne peut plus être rouverte. Les contrats perpétuels acceptent les fractions. La réponse contient `valid` et `thesis_id` si la validation réussit. Aucun chemin référencé ne sera ouvert. L’unicité entre fichiers et le calcul des résultats restent hors périmètre.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help trader-memory-core
okx-mcp plugins test trader-memory-core
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `trader-memory-core` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
