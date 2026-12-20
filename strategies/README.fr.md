# Recherche et validation de stratégies

[English](README.md) · **Français**

Ces guides en anglais et leurs références proviennent de [claude-trading-skills](https://github.com/tradermonty/claude-trading-skills), révision `163ceb4`. La [mention MIT d’origine](../THIRD_PARTY_NOTICES.md) est conservée. Voir aussi le [catalogue des analyses](../README.fr.md#modules-locaux-via-mcp).

Chaque calcul utilise un exécutable Go distinct après approbation locale. En [RO et RW](../README.fr.md#modes-ro-et-rw), `list_skills` fournit le contrat d’entrée et un exemple. Vérifier la version activée avec `list_plugins` puis appeler `run_skill` avec `name` et `data`. Les résultats sont consultatifs. Le serveur n’exécute aucun fichier Markdown. Les traitements autonomes hors catalogue, notamment la collecte et la gestion de fichiers, sont archivés.

| Guide pour agents | Calcul hors ligne | Paquet Go |
|---|---|---|
| [backtest-expert](backtest-expert/SKILL.md) | Évaluer un backtest après coûts et signaler les points faibles. | [v1.0.0](../plugins/backtest-expert/README.fr.md) |
| [residual-edge-analyzer](residual-edge-analyzer/SKILL.md) | Estimer les expositions aux facteurs et analyser les résidus de la régression. | [v1.0.0](../plugins/residual-edge-analyzer/README.fr.md) |
| [strategy-pivot-designer](strategy-pivot-designer/SKILL.md) | Repérer la stagnation et proposer une réorientation. | [v1.0.0](../plugins/strategy-pivot-designer/README.fr.md) |
| [trade-hypothesis-ideator](trade-hypothesis-ideator/SKILL.md) | Extraire les éléments factuels et classer les hypothèses fournies. | [v1.0.0](../plugins/trade-hypothesis-ideator/README.fr.md) |

Depuis la racine du dépôt, tester un module et rejouer ses cas JSON.

```sh
(cd plugins/backtest-expert && go test ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^backtest-expert$'
```

[Créer un skill](../README.fr.md#créer-un-skill) · [Développer un plugin Go](../README.fr.md#créer-un-plugin-go)
