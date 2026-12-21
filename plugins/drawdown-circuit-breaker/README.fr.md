# drawdown-circuit-breaker

[English](README.md) · **Français**

Évalue les pertes réalisées et les séries de clôtures perdantes sur un historique fourni, en UTC.

Indiquer `account_size`, la date `as_of` et les `theses` avec identifiants distincts et historique des statuts. Les journées sont en UTC. Deux clôtures au même horodatage n’ont pas d’ordre connu : les pertes sont placées après les gains, si bien que la série perdante penche vers la pause. Une entrée refusée indique son champ, par exemple `theses[1].status_history[0].at`. La recommandation ne suspend pas le serveur.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help drawdown-circuit-breaker
okx-mcp plugins test drawdown-circuit-breaker
```

Via MCP local, appeler `run_plugin` avec `id` égal à `drawdown-circuit-breaker` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/drawdown-circuit-breaker && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^drawdown-circuit-breaker$'
scripts/build-plugin.sh drawdown-circuit-breaker "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
