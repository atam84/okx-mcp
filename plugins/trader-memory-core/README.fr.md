# trader-memory-core

[English](README.md) · **Français**

Valide une thèse et son historique complet en mémoire, sans accéder aux fichiers de l’utilisateur.

Fournir `thesis` avec un historique `status_history` complet depuis `IDEA`. Étapes permises : `IDEA` vers `ENTRY_READY` ou `INVALIDATED`, `ENTRY_READY` vers `ACTIVE` ou `INVALIDATED`, puis `PARTIALLY_CLOSED`, `CLOSED` ou `INVALIDATED`. La dernière étape est égale à `status`. `thesis_id` suit le format `th_{ticker}_{type}_{AAAAMMJJ}_{4 caractères hexadécimaux minuscules}`, par exemple `th_BTC_mean_20261201_a3f9`. Les horodatages doivent comporter un fuseau. Une erreur indique le premier champ invalide, par exemple `thesis.status_history[0].status`. Le paquet contient le schéma de validation.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help trader-memory-core
okx-mcp plugins test trader-memory-core
```

Via MCP local, appeler `run_plugin` avec `id` égal à `trader-memory-core` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/trader-memory-core && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^trader-memory-core$'
scripts/build-plugin.sh trader-memory-core "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
