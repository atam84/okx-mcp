# count-samples

[English](README.md) · **Français**

Compte les éléments directs d’un tableau JSON, y compris les valeurs nulles, les objets et les sous-tableaux.

`{"samples":[1,null,[2,3]]}` renvoie `{"count":3}`. Un tableau vide donne zéro. Un tableau absent ou nul est refusé.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help count-samples
okx-mcp plugins test count-samples
```

Via MCP local, appeler `run_plugin` avec `id` égal à `count-samples` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/count-samples && go test -race ./... && go vet ./...)
scripts/build-plugin.sh count-samples "$(mktemp -d)"
```

Ce module suit la [licence MIT](LICENSE) de okx-mcp.
