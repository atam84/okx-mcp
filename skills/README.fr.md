# Guides d’analyse, de risque et de journal

[English](README.md) · **Français**

Ces guides en anglais et leurs références proviennent de [claude-trading-skills](https://github.com/tradermonty/claude-trading-skills), révision `163ceb4`. La [mention MIT d’origine](../THIRD_PARTY_NOTICES.md) est conservée. Voir aussi le [catalogue des analyses](../README.fr.md#modules-locaux-via-mcp).

Chaque calcul utilise un exécutable Go distinct après approbation locale. En [RO et RW](../README.fr.md#modes-ro-et-rw), `list_skills` fournit le contrat d’entrée et un exemple. Vérifier la version activée avec `list_plugins` puis appeler `run_skill` avec `name` et `data`. Les résultats sont consultatifs. Le serveur n’exécute aucun fichier Markdown. Les traitements autonomes hors catalogue, notamment la collecte et la gestion de fichiers, sont archivés.

| Guide pour agents | Calcul hors ligne | Paquet Go |
|---|---|---|
| [crypto-regime-analyzer](crypto-regime-analyzer/SKILL.md) | Combiner les scores fournis pour mesurer le régime de marché et la couverture. | [v1.0.0](../plugins/crypto-regime-analyzer/README.fr.md) |
| [drawdown-circuit-breaker](drawdown-circuit-breaker/SKILL.md) | Évaluer les pertes et séries de pertes, avec un avis de suspension. | [v1.0.0](../plugins/drawdown-circuit-breaker/README.fr.md) |
| [position-sizer](position-sizer/SKILL.md) | Estimer la taille arrondie et le risque par position. | [v1.0.0](../plugins/position-sizer/README.fr.md) |
| [pre-trade-discipline-gate](pre-trade-discipline-gate/SKILL.md) | Vérifier les justificatifs de chaque candidat et agréger les décisions. | [v1.0.0](../plugins/pre-trade-discipline-gate/README.fr.md) |
| [signal-postmortem](signal-postmortem/SKILL.md) | Calculer la précision et les rendements par source de signaux. | [v1.0.0](../plugins/signal-postmortem/README.fr.md) |
| [technical-analyst](technical-analyst/SKILL.md) | Analyser les pivots et retournements hebdomadaires à partir des bougies journalières. | [v1.0.0](../plugins/technical-analyst/README.fr.md) |
| [trade-performance-coach](trade-performance-coach/SKILL.md) | Examiner le processus de décision et proposer des règles de suivi. | [v1.0.0](../plugins/trade-performance-coach/README.fr.md) |
| [trader-memory-core](trader-memory-core/SKILL.md) | Valider en mémoire une thèse et son historique, sans stockage. | [v1.0.0](../plugins/trader-memory-core/README.fr.md) |
| [weekly-performance-digest](weekly-performance-digest/SKILL.md) | Agréger les résultats réalisés des opérations clôturées. | [v1.0.0](../plugins/weekly-performance-digest/README.fr.md) |

Depuis la racine du dépôt, tester un module et rejouer ses cas JSON.

```sh
(cd plugins/crypto-regime-analyzer && go test ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^crypto-regime-analyzer$'
```

[Créer un skill](../README.fr.md#créer-un-skill) · [Développer un plugin Go](../README.fr.md#créer-un-plugin-go)
