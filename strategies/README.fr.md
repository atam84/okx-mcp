# Recherche et validation de stratégies

[English](README.md) · **Français**

Chaque module expose une fonction auditée via un [plugin Go indépendant](../README.fr.md#plugins-danalyse-go) utilisable en [RO ou RW](../README.fr.md#modes-ro-et-rw). Les commandes Python autonomes couvrent aussi la préparation des données et les rapports. Aucun score, diagnostic ou verdict ne transmet d’ordre. Voir comment [créer un skill](../README.fr.md#créer-un-skill) ou [développer un plugin](../README.fr.md#créer-un-plugin-go).

Quatre skills Claude copiées de [claude-trading-skills](https://github.com/tradermonty/claude-trading-skills)
(commit `163ceb4`, 8 novembre 2026, licence MIT : voir [`LICENSE`](LICENSE)). Elles aident à
formuler, tester et critiquer des stratégies ; elles ne passent aucun ordre.

Les skills d'analyse, de risque et de journal sont dans [`../skills/`](../skills/README.fr.md).

## Modifications faites à l'isolation

- Les chemins des `SKILL.md` et des scripts pointent vers `strategies/<skill>/` au lieu de `skills/<skill>/`.
- `trade-hypothesis-ideator` chargeait `candidate_contract.py` depuis la skill `edge-candidate-agent`,
  non copiée : le module est embarqué dans `scripts/pipeline/candidate_contract.py`.
- `strategy-pivot-designer` : son test de cohérence avec ce contrat lit la copie embarquée.
  Le test échoue désormais si elle manque, au lieu d'être ignoré.

Liens entre skills : `strategy-pivot-designer` exploite les résultats de `backtest-expert`,
et ses tickets suivent le même contrat que `trade-hypothesis-ideator`.

## Tests

Voir [`../skills/README.fr.md`](../skills/README.fr.md#tests) : une seule commande teste les deux dossiers.

## Fonctions disponibles via MCP

1. `trade-hypothesis-ideator` extrait les observations et classe une à cinq fiches facultatives fournies par l’appelant, sans appel à un modèle.
2. `backtest-expert` évalue le bilan d’un [rejeu](../README.fr.md#rejeu-des-stratégies-spot) déjà réalisé. Ses coûts par défaut sont des hypothèses.
3. `residual-edge-analyzer` estime une régression à un à dix facteurs sur des séries alignées et les erreurs types de Newey-West.
4. `strategy-pivot-designer` analyse des évaluations chronologiques de la même stratégie. Un essai suffit pour le risque extrême, deux pour les coûts et trois pour le plateau.

## Adaptations des commandes Python

### `backtest-expert` (évaluation de backtest)

- **`--market crypto-spot | crypto-perp`** : l'évaluateur modélise lui-même la friction d'un
  aller-retour (frais OKX taker 0,10 % Spot / 0,05 % perpétuel par côté, glissement 0,05 % par
  côté, funding 0,01 %/8 h pendant `--avg-holding-hours`). Il la retire des résultats bruts
  (exact pour l'espérance), sauf `--costs-included`. Le modèle tient lieu de test de glissement.
- **Stress de friction** à 1,5x et 2x, comme le demande la méthode : un avantage nul ou négatif à 1,5x
  est rejeté (`friction_sensitive`, décision `REJECT`), un avantage nul ou négatif à 2x seulement est
  signalé (`thin_friction_margin`).
- Exemple : un scalper à +0,10 % brut par trade tenu 2 h finit à −0,10 % net, rejeté ; une
  stratégie tenue 36 h passe de 0,60 % à 0,355 % et reste positive à 2x.
- `references/methodology.md`, section 8 : pièges propres à la crypto (liquidation, actifs
  radiés, bougies `1D` en heure de Hong Kong contre `1Dutc`, prix mark/index/last, dépeg).
- 88 tests d'origine intacts et 19 nouveaux (`scripts/tests/test_crypto_friction.py`).

### `residual-edge-analyzer` (avantage au-delà du bêta)

- **`"market": "crypto"`** : annualisation sur 365 jours et fenêtre glissante de 91 jours
  (actions : 252 et 63). Une série crypto quotidienne à jours manquants est bloquée
  (`CRYPTO_CALENDAR_GAPS`) ; une série actions qui contient des week-ends reçoit un indice
  (`WEEKEND_OBSERVATIONS`).
- **`scripts/build_crypto_baselines.py`** : ajoute à la série de la stratégie les rendements
  quotidiens UTC de BTC et ETH tirés des clôtures publiques OKX (GET seulement, sans clé), et
  écrit une configuration de départ (BTC en modèle principal, BTC+ETH en sensibilité,
  déclarations à remplir). L'analyseur lui-même reste hors réseau.
- Une stratégie qui n'est que du BTC à levier ressort `BASELINE_EXPLAINED`.
- 26 tests d'origine intacts et 15 nouveaux (`scripts/tests/test_crypto_residual_edge.py`).

### `trade-hypothesis-ideator` (hypothèses de trading)

- **`"market": "crypto"`** dans le bundle d'entrée : la passe 1 ajoute au texte du prompt une
  section « Market structure (crypto) » (24/7 sans gap d'ouverture, funding, open interest et
  liquidations, bêta BTC, coûts OKX, pas de short Spot, liquidité du week-end).
- **Pas d'export vers le pipeline actions** : `edge-finder-candidate/v1` décrit le pipeline
  actions US (S&P 500, coûts par action, plafonds sectoriels, gaps d'ouverture) ; le manifeste
  dit pourquoi (`skipped_reason`). Les prochaines actions renvoient vers `backtest-expert
  --market crypto-perp` et `residual-edge-analyzer` contre BTC.
- Avertissement sur les cartes dont l'entrée dépend d'un gap d'ouverture.
- Familles d'hypothèses crypto dans `references/hypothesis_types.md` ; exemple complet dans
  `examples/crypto_example_input.json` et `examples/crypto_raw_hypotheses.json`.
- 78 tests d'origine intacts et 11 nouveaux (`scripts/tests/test_crypto_ideator.py`).

### `strategy-pivot-designer` (pivots de stratégie)

- **Catalogue d'archétypes crypto** (cassure de tendance, retour à la moyenne en range, fade des
  extrêmes de funding, retournement après cascade de liquidations, rotation relative à BTC,
  portage de base, régime crypto), utilisé quand le brouillon dit `market: crypto`, quand la
  dernière évaluation vient de `backtest-expert --market crypto-*`, ou avec `--market crypto`.
- Pivots crypto toujours `research_only`, sans ticket pour le pipeline actions ; coûts OKX, pas
  de plafond sectoriel, critères de validation « positif à 1,5x la friction » et « alpha
  résiduel au-delà de BTC ».
- **`cost_defeat`** lit l'évaluation crypto : le modèle de friction compte comme test de
  glissement, et `friction_sensitive` déclenche `cost_defeat` (sévérité haute).
- 76 tests d'origine intacts et 14 nouveaux (`scripts/tests/test_crypto_pivots.py`), dont un
  de bout en bout : évaluation crypto réelle → diagnostic → pivots crypto.

## Plan d'adaptation crypto

| Skill | État |
|---|---|
| `backtest-expert` | ✓ voir ci-dessus |
| `residual-edge-analyzer` | ✓ voir ci-dessus |
| `trade-hypothesis-ideator` | ✓ voir ci-dessus |
| `strategy-pivot-designer` | ✓ voir ci-dessus |

Chaîne de validation d'une idée crypto : `trade-hypothesis-ideator` (hypothèses) →
backtest → `backtest-expert --market crypto-perp` (friction) → `residual-edge-analyzer` contre
BTC → `strategy-pivot-designer` si l'itération stagne. Aucune de ces skills ne passe d'ordre.
