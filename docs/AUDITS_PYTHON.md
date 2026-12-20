# Audits des fonctions Python exposées à MCP

Chaque audit porte sur le calcul appelé par [la passerelle](../scripts/mcp_skills.py) avec des données fictives. Les exemples G00 servent de tests de non-régression. Les calculs indépendants utilisent les règles documentées dans le dépôt. Aucun audit ne valide la pertinence prédictive des stratégies sur des marchés réels.

## AUD-01 · crypto-regime-analyzer

**Périmètre** — Agréger des scores fournis. La collecte, les six calculateurs amont et les recommandations d’allocation dépassent le périmètre de `run_skill`. Sources internes utilisées pour le contrôle des [poids](../skills/crypto-regime-analyzer/SKILL.md) et de la [couverture](../skills/crypto-regime-analyzer/references/crypto_regime_methodology.md).

**Référence indépendante** — Les six poids en points de pourcentage sont 25, 20, 15, 15, 15 et 10. Il faut au moins quatre composantes disponibles avec un poids cumulé d’au moins 65. Pour des notes exprimées en centièmes de point, le score en dixièmes vaut la somme des produits note × poids divisée par dix fois le poids disponible, arrondie à l’entier le plus proche. À mi-chemin, choisir l’entier pair. Comparer le résultat à 400 et 800. Vérifier séparément les poids affichés à quatre décimales. Ni coût, ni horloge, ni fenêtre historique dans cette fonction.

**Écarts corrigés** — Avec BTC, largeur du marché, dominance et financement tous à 79,95, le calcul flottant pouvait donner 79,9 et `NEUTRAL`. La moyenne exacte donne 80,0 et `RISK_ON`. Le [calcul Python](../skills/crypto-regime-analyzer/scripts/scorer.py) utilise désormais des fractions des valeurs décimales avant l’arrondi. Un booléen ne peut plus servir de note. La validation précède le contrôle de couverture, même sur des données insuffisantes.

**Validation** — Le [test indépendant en nombres entiers](../skills/crypto-regime-analyzer/scripts/tests/test_composite_audit.py) parcourt les 64 masques de disponibilité et neuf vecteurs, chacun dans les deux ordres. Les 11 cas initiaux restent inchangés. Les [quatre ajouts](../internal/mcpserver/testdata/skills/crypto-regime-analyzer.json) fixent les résultats pour 39,95, 79,95, 80,05 et le refus d’une note booléenne. Ces règles s’appliquent aux valeurs déjà décodées par le transport JSON.
