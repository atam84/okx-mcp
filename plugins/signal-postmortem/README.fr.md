# signal-postmortem

[English](README.md) · **Français**

Regroupe les résultats à cinq jours et la précision des signaux par source.

Chaque élément de `postmortems` exige une source, une catégorie de résultat, une direction et `realized_returns.5d` en fraction. La valeur 0,02 représente 2 %.

`false_positive` compte tous les faux positifs, sévères compris. `false_positive_severe` en est le sous-ensemble classé `FALSE_POSITIVE_SEVERE` : trois stops sévères donnent 3 et 3. `false_positive_rate` et `accuracy` utilisent le compte complet `false_positive`.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help signal-postmortem
okx-mcp plugins test signal-postmortem
```

Via MCP local, appeler `run_plugin` avec `id` égal à `signal-postmortem` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/signal-postmortem && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^signal-postmortem$'
scripts/build-plugin.sh signal-postmortem "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
