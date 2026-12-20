# technical-analyst

Fournir `direction` (`CROWDED_LONG` ou `CROWDED_SHORT`), `as_of` et `daily_bars`. Employer des dates AAAA-MM-JJ, avec une seule ligne par date passée, des prix numériques cohérents et positifs (`open`, `high`, `low`, `close`) et un volume facultatif non négatif. Assurer la couverture des séances dans le même calendrier. Les semaines commencent le lundi. La semaine de référence et les suivantes sont exclues.

Le calcul nécessite 30 semaines consécutives terminées jusqu’au dimanche précédent. Les quatre dernières sont examinées avec les fenêtres antérieures de 13 et 52 semaines. Seuls les franchissements stricts comptent. Une nouvelle clôture extrême postérieure au dernier retournement empêche la confirmation. Les niveaux de retournement utilisent des pivots de cinq semaines ou, à défaut, les extrêmes des treize dernières semaines.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help technical-analyst
okx-mcp plugins test technical-analyst
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `technical-analyst` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
