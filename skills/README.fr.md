# Skills d’analyse, de risque et de journal

[English](README.md) · **Français**

Les neuf guides et modules Python de ce dossier proviennent de [claude-trading-skills](https://github.com/tradermonty/claude-trading-skills), commit `163ceb4` du 8 novembre 2026. La [licence MIT](LICENSE) est conservée. Les quatre modules de recherche sont dans [strategies](../strategies/README.fr.md).

## Choisir une interface

- **MCP** exécute une fonction hors ligne par nom via un [plugin Go](../README.fr.md#plugins-danalyse-go) approuvé séparément. Les analyses fonctionnent en [RO et RW](../README.fr.md#modes-ro-et-rw). Elles ne transmettent aucun ordre et ne modifient pas les contrôles du serveur.
- **La passerelle Python** se sélectionne explicitement avec `serve -skills-dir` et un dépôt de confiance. Le [contrat JSON](../scripts/mcp_skills.py) couvre une partie des fonctions des scripts. Les commandes autonomes peuvent aussi tenir un journal local ou lire des données publiques.
- **Les skills pour agents** décrivent une procédure dans un fichier `SKILL.md`. Le serveur ne charge pas automatiquement les dossiers comme exécutables. Voir comment [créer un skill](../README.fr.md#créer-un-skill) ou [développer un plugin](../README.fr.md#créer-un-plugin-go).

## Dépendances entre modules Python

Le test de `trader-memory-core` utilise le `SKILL.md` local à la place du `CLAUDE.md` du projet d’origine.

Les liens entre skills (par chemins relatifs) fonctionnent parce qu'elles sont copiées ensemble :

```
pre-trade-discipline-gate ──> trader-memory-core <── drawdown-circuit-breaker
weekly-performance-digest ──> trader-memory-core
trade-performance-coach   <── fichiers produits par trader-memory-core et signal-postmortem
```

## Tests

Depuis la racine du dépôt avec Python 3.12, préparer les [dépendances](../requirements-skills.txt) et tester les deux dossiers.

```sh
python3.12 -m venv .venv
source .venv/bin/activate
python -m pip install -r requirements-skills.txt
python -m pytest -q -m 'not network'
```

La [configuration de test](../conftest.py) isole les modules homonymes et bloque le réseau pendant les tests hors ligne. Voir [les audits](../docs/AUDITS_PYTHON.md) et [les références MCP](../README.fr.md#rejouer-les-références-python-des-13-modules).

## Adaptations des commandes Python

### `technical-analyst` (analyse hebdomadaire)

Le plugin MCP utilise des prix journaliers pour vérifier les retournements et les pivots. Prévoir au moins 30 semaines ISO complètes consécutives et une date de référence explicite.

### `trader-memory-core` (journal)

- **Perpétuels crypto** : nouveau type de position `perpetual` qui suit la comptabilité futures
  (LONG/SHORT, `(sortie − entrée) × valeur de contrat × contrats × signe`), avec des contrats
  décimaux (`--perp-contracts`, `--perp-contracts-sold`), la valeur de contrat OKX (`ctVal`)
  comme multiplicateur (`--contract-value`), et un règlement en USDT, USDC ou USD.
  Le P&L reste dans la devise de règlement (`outcome.pnl_currency`), sans conversion.
- **Source d'import `crypto`** : identifiant d'instrument OKX (`BTC-USDT`, `BTC-USDT-SWAP`),
  direction LONG ou SHORT (SHORT réservé aux perpétuels), stop et objectif vérifiés selon la
  direction. L'ouverture est tenue à l'intention enregistrée : une idée de short perpétuel ne
  peut pas être ouverte comme un achat d'actions, ni en LONG.
- **Spot crypto** : passe par le chemin actions (quantités fractionnaires), en long uniquement.
- **Identifiants de thèses** : seuls les lettres et chiffres du ticker sont gardés
  (`BTC-USDT-SWAP` → `th_btcusdtswap_...`) ; l'original rejetait tout ticker avec un tiret ou un point.
- **MAE/MFE** : prix journaliers OKX publics, sans clé (`postmortem --price-source okx`,
  `scripts/okx_price_adapter.py`). Le calcul suit désormais la direction : pour un short, la plus
  haute clôture est l'excursion défavorable (l'original l'inversait, y compris pour les shorts futures).
- Le comportement des actions et des futures est inchangé : les 515 tests d'origine passent,
  plus 44 tests crypto (`scripts/tests/test_crypto.py`).

Vérifié de bout en bout via la CLI : un short perpétuel importé, ouvert, réduit puis clôturé
donne le P&L attendu, et `drawdown-circuit-breaker` compte bien une perte sur perpétuel.

Reste ouvert : aucun import automatique depuis `okx-mcp`. Le modèle reporte les champs de
`get_positions`, `get_instrument` et `get_trade_history` dans les commandes ; la correspondance
est décrite dans le `SKILL.md`. Les frais et le funding ne sont pas dans le P&L du journal.

### `drawdown-circuit-breaker` (coupe-circuit)

- **Calendrier `crypto` par défaut** : jours UTC, semaines du lundi 00:00 UTC au dimanche
  (comme les bougies OKX et les buckets d'`okx-mcp`), mois au 1er à 00:00 UTC. Un blocage se
  lève à la limite suivante, week-ends compris : une perte du vendredi bloque jusqu'au samedi
  00:00 UTC, et non jusqu'au lundi.
- **Calendrier d'origine conservé** : `--calendar xnys` (jours à New York, séances NYSE).
  Les 90 tests d'origine l'utilisent et passent à l'identique ; 10 tests couvrent le calendrier
  crypto (`scripts/tests/test_crypto_calendar.py`).
- Le calendrier NYSE (`pandas-market-calendars`) n'est plus chargé en mode crypto.
- La décision indique son `calendar` (JSON et rapport Markdown).
- **Seuils inchangés** (2 % par jour, 5 % par semaine, 8 % par mois, pause après 2 pertes) :
  ce sont des pourcentages du compte, pas des mouvements de prix. À abaisser en levier, avec
  `--max-daily-loss-pct` ou un fichier `--config`.

Le montant du compte se donne dans la devise du P&L du journal : en USDT pour la crypto
(`total_estimated_usdt` de `get_portfolio`).

### `crypto-regime-analyzer` (régime de marché)

- **Funding lu chez OKX** au lieu de Binance : `GET /api/v5/public/funding-rate?instId=ANY`,
  perpétuels `{SYMBOLE}-USDT-SWAP` des 10 premières cryptos. Chaque taux est ramené à 8 h selon
  son intervalle réel (`nextFundingTime − fundingTime`) : environ 40 % des perpétuels OKX règlent
  toutes les 4 h, et un taux de 4 h compte double face aux seuils calibrés sur 8 h.
- **Liste fermée d'adresses publiques** (`PUBLIC_ENDPOINTS`) : CoinGecko `/global`,
  `/coins/markets`, `/coins/{id}/market_chart` et le funding OKX, en `GET`, sans clé ni en-tête
  d'authentification. Toute autre URL (dont les endpoints OKX de trading et de compte) est refusée
  avant le moindre appel réseau, ce qu'un test vérifie.
- 84 tests d'origine (3 adaptés à la liste fermée, 1 au format OKX) et 20 nouveaux
  (`scripts/tests/test_okx_funding.py`). Vérifié en réel sur données publiques.

### `pre-trade-discipline-gate` (checklist avant ordre)

- **Contexte de marché crypto** : `--market-regime-decision` accepte maintenant un rapport
  `crypto_regime.json` de `crypto-regime-analyzer`, reconnu à son `composite.zone` ; le format
  `exposure-coach` (actions) est inchangé. `RISK_ON` et `NEUTRAL` passent ; `RISK_OFF`, `UNKNOWN`,
  un rapport sans date, daté après l'évaluation ou plus vieux que 24 h (`--max-regime-age-hours`)
  demandent une revue (`REVIEW_REQUIRED`). Pas de `NO_GO` direct : les zones de l'analyseur sont
  descriptives, et sa doc interdit qu'elles bloquent seules un trade.
- **Calendrier `crypto` par défaut** (dates nues et `--as-of` en jours UTC), `--calendar xnys`
  conservé ; la fenêtre anti-revenge reste en heures écoulées (24 h par défaut).
- La décision indique son `calendar` et un résumé `market_context` (zone, date, âge du rapport).
- Flux documenté avant un `place_order` d'`okx-mcp` : régime crypto, puis circuit breaker, puis
  cette checklist ; `place_order` seulement sur `GO`. Le serveur `okx-mcp` ne vérifie pas ce
  portail : il reste consultatif.
- 59 tests d'origine (calendrier `xnys`) et 11 nouveaux (`scripts/tests/test_crypto_gate.py`),
  dont un qui vérifie que le portail n'a aucun accès réseau ni appel d'ordre.

### `position-sizer` (taille de position)

- **Nouveau calculateur crypto** `scripts/crypto_position_sizer.py`, à côté du calcul actions
  (inchangé : `trader-memory-core` lit son format `shares`). Il vise un risque fixe en % du
  compte au stop, frais aller-retour inclus.
  - **Perpétuels** : long ou short, en contrats × `ctVal`, avec la marge selon le levier, une
    liquidation estimée (marge isolée) et le levier au-delà duquel elle passerait avant le stop.
    Passé ce levier, le trade est `NO_TRADE`.
  - **Spot** : long seulement, en actif de base.
  - Taille arrondie au lot inférieur, minimum d'ordre, limites de position et de marge disponible
    (valeurs de `get_instrument` et des soldes `okx-mcp`).
- **Sortie** : un `order_template` de paramètres `place_order`, jamais envoyé. Le script n'a
  aucun accès réseau ; l'ordre ne se place qu'après un `GO` du portail pré-trade.
- 154 tests d'origine intacts et 24 nouveaux (`scripts/tests/test_crypto_position_sizer.py`).

### `weekly-performance-digest` (bilan hebdomadaire)

- **R-multiple selon le sens et la taille du contrat** : risque initial
  `(entrée − stop) × signe × contrats × multiplicateur` pour les futures et perpétuels ; un short
  arrêté au-dessus de son entrée vaut −1R (le calcul d'origine ne traitait que des actions longues).
  R vaut `null` quand le stop a été remonté du côté gagnant de l'entrée.
- **Devise du P&L** : `outcome.pnl_currency` (USDT/USDC des perpétuels), sinon la devise de cotation
  d'une paire Spot, sinon USD. Le rapport affiche `-5.00 USDT` au lieu de `$`. Une semaine qui
  mélange les devises est marquée `MIXED`, avec un total par devise, sans conversion.
- **Ventilations ajoutées** : `by_market` (equity / futures / spot / perpetual) et `by_direction`
  (LONG / SHORT) ; une note de processus si les shorts perdent deux fois ou plus.
- **Durées en heures** à côté des jours (un trade intrajournalier vaut 0 jour).
- **`--week last | current | 2026-W45`** : une semaine complète du lundi au dimanche UTC, la même
  que celle du coupe-circuit en calendrier crypto. La fenêtre de dates inclut désormais toute la
  dernière seconde du dernier jour.
- Les sorties partielles d'un perpétuel donnent `quantity_sold` (contrats) et leur devise. Le
  funding et les frais restent hors P&L, comme dans `trader-memory-core`.
- 31 tests d'origine (un seul ajusté : la liste exacte des ventilations) et 15 nouveaux
  (`scripts/tests/test_crypto_digest.py`), écrits avec le vrai `thesis_store`.

### `trade-performance-coach` (revue de processus)

Champs optionnels ajoutés à l'enregistrement ; sans eux, la revue est identique.

- **Régime crypto** : `planned.market_regime` accepte les zones de `crypto-regime-analyzer`.
  `RISK_OFF` est une violation pour un long, pas pour un short ; `restrictive` et `cash_priority`
  restent des consignes qui valent dans les deux sens.
- **Flux d'ordre okx-mcp** : `planned.pre_trade_gate` (ordre passé sur `NO_GO` : critique ; sur
  `REVIEW_REQUIRED` : avertissement) et `planned.circuit_breaker` (position ouverte en `COOLDOWN`
  ou `HALTED` : critique).
- **Levier des perpétuels** : levier au-dessus de `risk_plan.max_leverage`, ou prix de liquidation
  au niveau du stop ou avant lui : critique, avec le tag `overleverage` et la règle de dimensionner
  les deux prochains trades avec le calculateur crypto.
- **Vocabulaire crypto** dans le journal (« aped in », « rekt », « 50x », « all-in »).
- Valeurs illisibles (sens, décision du portail ou du coupe-circuit, levier < 1) refusées, code 2.
- Schéma de sortie : sujet `leverage` et tag `overleverage` ajoutés.
- 80 tests d'origine intacts et 27 nouveaux (`scripts/tests/test_crypto_coach.py`).

### `signal-postmortem` (bilan des signaux)

- **Prix OKX** pour les instruments OKX : clôtures journalières UTC publiques
  (`scripts/okx_prices.py`, sans clé, un seul endpoint en GET), bougies clôturées seulement. Un
  ticker crypto n'est jamais envoyé à FMP, ni un ticker action à OKX.
- **Seuils adaptés à la volatilité** : neutre sous 1,5 %, échec sévère au-delà de 5 % sur 5 jours
  (actions : 0,5 % et 2 %), modifiables par `--neutral-threshold` / `--severe-threshold`.
- **Régime à la sortie** : `--regime-report` lit la zone d'un rapport `crypto-regime-analyzer`
  pour les signaux sortis à moins de deux jours de sa date. Le recorder d'origine ne renseignait
  jamais ce régime en lot ; un `REGIME_MISMATCH` exige désormais les deux régimes connus.
- **Dates avec heure** acceptées (jour UTC) ; `--list-ready` ne plante plus sur une date invalide.
- **Shorts dans l'analyse** : `avg_signal_return_5d` (rendement dans le sens du signal) à côté de
  `avg_return_5d`, et `--group-by direction,market`.
- Correction : l'enregistrement garde le prix d'entrée récupéré (il notait 0).
- 40 tests d'origine intacts et 33 nouveaux (`scripts/tests/test_crypto_postmortem.py`), sans
  aucun accès réseau.

## Plan d'adaptation crypto

| Priorité | Skill | Hypothèses « actions » relevées dans le code | Adaptation crypto |
|---|---|---|---|
| ✓ | `crypto-regime-analyzer` | — | Fait : voir ci-dessus |
| ✓ | `trader-memory-core` | — | Fait : voir ci-dessus |
| ✓ | `drawdown-circuit-breaker` | — | Fait : voir ci-dessus |
| ✓ | `pre-trade-discipline-gate` | — | Fait : voir ci-dessus |
| ✓ | `position-sizer` | — | Fait : voir ci-dessus |
| ✓ | `weekly-performance-digest` | — | Fait : voir ci-dessus |
| ✓ | `trade-performance-coach` | — | Fait : voir ci-dessus |
| ✓ | `signal-postmortem` | — | Fait : voir ci-dessus |
| — | `technical-analyst` | Analyse de graphiques ; la crypto est déjà prise en charge | Utilisable telle quelle |

Toutes les skills sélectionnées sont adaptées, ainsi que les stratégies (`../strategies/`).

Aucune de ces skills ne passe d'ordre : le code de `skills/` et `strategies/` ne contient aucune
requête d'écriture HTTP ni aucun endpoint d'ordre. Les seuls appels réseau sont des lectures de
données publiques (CoinGecko, OKX, et FMP pour quelques skills actions).

## Utiliser une skill dans Claude Code

Claude Code charge les skills depuis `.claude/skills/` (projet) ou `~/.claude/skills/`
(personnel). Pour rendre un guide accessible au projet, créer un lien depuis la racine du dépôt.

```bash
mkdir -p .claude/skills && ln -s ../../skills/crypto-regime-analyzer .claude/skills/
```
