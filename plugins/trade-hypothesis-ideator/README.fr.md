# trade-hypothesis-ideator

[English](README.md) · **Français**

Extrait les observations d’un contexte crypto et classe les fiches fournies.

Fournir l’objectif, le contexte de la stratégie et du marché et les contraintes. Omettre `hypotheses` pour l’extraction seule ou fournir une à cinq fiches avec six notes de 1 à 5. Les ex æquo conservent leur ordre. `help` liste chaque champ de fiche avec son type. `priority_score` est facultatif : le plugin le recalcule. Une erreur indique le premier champ manquant, par exemple `hypotheses[0].title`.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help trade-hypothesis-ideator
okx-mcp plugins test trade-hypothesis-ideator
```

Via MCP local, appeler `run_plugin` avec `id` égal à `trade-hypothesis-ideator` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/trade-hypothesis-ideator && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^trade-hypothesis-ideator$'
scripts/build-plugin.sh trade-hypothesis-ideator "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
