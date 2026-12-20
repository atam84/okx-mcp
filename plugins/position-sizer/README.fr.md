# position-sizer

[English](README.md) · **Français**

Estime une taille et un risque au stop, en lots de base au comptant ou en contrats perpétuels linéaires.

Renseigner l’entrée, le stop ou l’ATR, le capital, le sens et le lot. Le Spot accepte les achats. Pour un swap linéaire USDT ou USDC, préciser aussi la valeur du contrat en unités de base.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.0.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Le plugin traite une requête JSON hors ligne, sans clé, accès au compte ni ordre. Il fonctionne en RO et en RW.

Après installation, consulter le schéma et l’exemple avec `help`. La commande `test` exécute l’exemple et exige une approbation locale préalable.

```sh
okx-mcp plugins help position-sizer
okx-mcp plugins test position-sizer
```

Via MCP local, appeler `run_plugin` avec `id` égal à `position-sizer` et les entrées dans `data`. Traiter le résultat comme une information.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/position-sizer && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^position-sizer$'
scripts/build-plugin.sh position-sizer "$(mktemp -d)"
```

Ce plugin suit la [licence MIT du projet](LICENSE). Le fichier `THIRD_PARTY_NOTICES.md` du paquet conserve la mention et les conditions d’origine.
