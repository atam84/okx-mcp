# technical-analyst

[English](README.md) · **Français**

Analyse les retournements et les pivots des semaines ISO terminées à partir de prix journaliers.

Fournir `daily_bars`, `as_of` et le sens `CROWDED_LONG` ou `CROWDED_SHORT`. Il faut au moins 30 semaines complètes consécutives se terminant le dimanche précédent.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help technical-analyst
okx-mcp plugins test technical-analyst
```

Via MCP local, appeler `run_plugin` avec `id` égal à `technical-analyst` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/technical-analyst && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^technical-analyst$'
scripts/build-plugin.sh technical-analyst "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
