# Audits des fonctions Python exposées à MCP

Chaque audit porte sur le calcul appelé par [la passerelle](../scripts/mcp_skills.py) avec des données fictives. Les exemples G00 servent de tests de non-régression. Les calculs indépendants utilisent les règles documentées dans le dépôt. Aucun audit ne valide la pertinence prédictive des stratégies sur des marchés réels.

## AUD-01 · crypto-regime-analyzer

**Périmètre** — Agréger des scores fournis. La collecte, les six calculateurs amont et les recommandations d’allocation dépassent le périmètre de `run_skill`. Sources internes utilisées pour le contrôle des [poids](../skills/crypto-regime-analyzer/SKILL.md) et de la [couverture](../skills/crypto-regime-analyzer/references/crypto_regime_methodology.md).

**Référence indépendante** — Les six poids en points de pourcentage sont 25, 20, 15, 15, 15 et 10. Il faut au moins quatre composantes disponibles avec un poids cumulé d’au moins 65. Pour des notes exprimées en centièmes de point, le score en dixièmes vaut la somme des produits note × poids divisée par dix fois le poids disponible, arrondie à l’entier le plus proche. À mi-chemin, choisir l’entier pair. Comparer le résultat à 400 et 800. Vérifier séparément les poids affichés à quatre décimales. Ni coût, ni horloge, ni fenêtre historique dans cette fonction.

**Écarts corrigés** — Avec BTC, largeur du marché, dominance et financement tous à 79,95, le calcul flottant pouvait donner 79,9 et `NEUTRAL`. La moyenne exacte donne 80,0 et `RISK_ON`. Le [calcul Python](../skills/crypto-regime-analyzer/scripts/scorer.py) utilise désormais des fractions des valeurs décimales avant l’arrondi. Un booléen ne peut plus servir de note. La validation précède le contrôle de couverture, même sur des données insuffisantes.

**Validation** — Le [test indépendant en nombres entiers](../skills/crypto-regime-analyzer/scripts/tests/test_composite_audit.py) parcourt les 64 masques de disponibilité et neuf vecteurs, chacun dans les deux ordres. Les 11 cas initiaux restent inchangés. Les [quatre ajouts](../internal/mcpserver/testdata/skills/crypto-regime-analyzer.json) fixent les résultats pour 39,95, 79,95, 80,05 et le refus d’une note booléenne. Ces règles s’appliquent aux valeurs déjà décodées par le transport JSON.

## AUD-02 · drawdown-circuit-breaker

**Périmètre** — [Règles de la fonction](../skills/drawdown-circuit-breaker/SKILL.md) et [calcul](../skills/drawdown-circuit-breaker/scripts/check_circuit_breaker.py) sur écritures de résultat réalisé dans une devise commune. Le capital de référence est fourni. Aucune conversion, estimation de frais, valorisation latente ou mesure du recul depuis un sommet. Les montants fournis doivent déjà intégrer les coûts pertinents. La sortie reste consultative.

**Contrôle indépendant** — Le [test de référence](../skills/drawdown-circuit-breaker/scripts/tests/test_mcp_audit.py) calcule la limite journalière de 2 % en millièmes, soit 20 unités par unité de capital. Six capitaux sont vérifiés juste avant, sur et juste après le seuil. Au 31 décembre 2026 à 23 h 59 min 59 s UTC, le cumul fictif vaut −200 pour la journée, −500 depuis le lundi et −800 depuis le premier du mois. Le résultat du 1er janvier est exclu. Contrôle des changements de mois et d’année, d’un décalage de fuseau, de l’échéance exacte des 24 heures et de la priorité de la suspension sur le délai de récupération.

**Écarts corrigés** — Sur un capital de 35, le seuil flottant pouvait devenir 0,7000000000000001 et laisser passer une perte de 0,70. L’arrondi prématuré pouvait également arrêter le calcul dès 0,699. La somme et le pourcentage utilisent désormais des valeurs décimales converties en fractions avant comparaison. Les champs numériques conservent les fractions de centime. Les détails textuels restent affichés à deux décimales. Le contrôle de cohérence avec un résultat de clôture futur est différé jusqu’à sa date. L’entrée MCP exige une date explicite, un capital et des paramètres positifs, une longueur de série entière, ainsi que des identifiants uniques et des historiques valides. Le contrôle de structure reste applicable à tout le lot, y compris aux enregistrements futurs.

**Validation** — Les trois références G00 initiales restent inchangées. Neuf [cas de régression](../internal/mcpserver/testdata/skills/drawdown-circuit-breaker.json) couvrent les deux côtés du seuil, une incohérence future, les doublons, le cycle de vie et les paramètres invalides.
