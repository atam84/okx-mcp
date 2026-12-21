# range-scanner

[English](README.md) · **Français**

Classe les paires Spot USDT pour le trading en range. Il s’appuie sur les données de marché publiques fournies par le cœur via [`data_requests`](../../README.fr.md#données-de-marché-pour-les-plugins). Pour chaque paire, il indique :

- l’amplitude de ses mouvements ;
- sa tendance ;
- deux backtests sur la période, l’un en partant d’USDT, l’autre en partant des coins ;
- la liquidité à la taille d’ordre visée ;
- les annonces de risque et les déblocages de tokens.

Il donne ensuite un score, puis `passed` ou les motifs de rejet.

## Ce qu’il mesure

- **Mouvement et tendance :** amplitude quotidienne moyenne, volatilité sur 30 jours, variation sur la période, ratio d’efficacité (bas = va-et-vient), prix par rapport aux moyennes 7 et 50 jours, et allers-retours de grille par jour pour chaque pas.
- **En partant d’USDT (`usdt_start`) :** la grille de `grid_scan.py` (okx-trading), reproduite opération par opération.
  - Grille géométrique de ±35 % autour de la première ouverture. Le capital est réparti entre les cases, et les cases au-dessus du départ sont achetées tout de suite.
  - Réarmement immédiat, avec le parcours bas→haut→clôture pour une bougie verte et haut→bas→clôture pour une rouge.
  - Sur les mêmes bougies, les chiffres sont ceux de `grid_scan.py`, aux arrondis près.
- **En partant des coins (`sell_first`) :** la stratégie T, sur des paliers de coins achetés à la première ouverture.
  - Chaque palier non vendu a une vente posée à ref×(1+pas)^k.
  - Une vente fixe la ref et pose un rachat de la même quantité un pas plus bas : le gain reste en USDT.
  - Tant qu’aucun palier n’est vendu, la ref suit la baisse.
- Les deux modes donnent :
  - les allers-retours ;
  - le gain capté ;
  - la valeur finale pour 100 USDT ;
  - l’écart avec la simple détention ;
  - la part du temps passé dans la fourchette.
- **Liquidité :** volume sur 24 h, écart acheteur-vendeur, et le plus petit côté du meilleur prix rapporté à `size_usdt`. C’est la même mesure que `scan_spot_liquidity`.
- **Drapeaux :**
  - catégories exclues : memecoins, actions tokenisées, stablecoins, actifs emballés et matières premières ;
  - annonces de piratage, de retrait de cote ou de panne dans la base d’actualités locale ;
  - déblocages de tokens tirés du [calendrier importé](../../README.fr.md#calendrier-des-déblocages-de-tokens).

## Motifs de rejet

| Motif | Règle par défaut |
|---|---|
| `excluded_category` | La catégorie figure dans `exclude` (les cinq par défaut) |
| `not_live` | L’instrument n’est pas en cotation |
| `downtrend` | Variation sur la période sous −20 % (`max_decline_pct`) |
| `trending` | Ratio d’efficacité au-dessus de 0,05 (`max_efficiency_ratio`) |
| `few_round_trips` | Moins d’un aller-retour de grille par jour au premier pas (`min_round_trips_per_day`) |
| `no_ticker`, `invalid_book` | Pas de ticker actuel, ou pas de meilleur prix valide |
| `low_volume` | Volume sur 24 h sous 3 000 000 USDT (`min_volume_usdt`) |
| `wide_spread` | Écart au-dessus de 20 points de base (`max_spread_bps`) |
| `insufficient_depth` | Profondeur au meilleur prix sous 1× `size_usdt` de 50 (`min_level_ratio`) |
| `risk_news` | Annonce de piratage, de retrait de cote ou de panne sur les 14 derniers jours (`risk_news_days`) |
| `token_unlock` | Déblocage d’au moins 1 % de l’offre en circulation dans les 14 jours (`max_unlock_pct`, `unlock_days`) |
| `token_unlock_conflict`, `token_unlock_unknown_size` | Les sources se contredisent sur un déblocage, ou sa taille est inconnue |

Les paires avec moins de 30 jours de bougies horaires, ou que le cœur n’a pas pu fournir, sont listées dans `skipped`.

## Utilisation

Ce plugin Go autonome utilise le protocole 1.0 et prend en charge okx-mcp de `1.1.0-beta` inclus à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md) pour tous les réglages.

Il ne lit lui-même ni clé, ni compte, ni réseau. Le cœur rassemble les bougies 1h et 1d, les tickers, les actualités et les déblocages, puis les écrit dans le répertoire privé du plugin. Son délai est de 60 secondes.

```sh
okx-mcp plugins help range-scanner
okx-mcp plugins test range-scanner
echo '{"top":40,"days":60}' | okx-mcp plugins run range-scanner -input -
echo '{"instruments":["STRK-USDT","HYPE-USDT"],"mode":"sell_first","size_usdt":50}' | okx-mcp plugins run range-scanner -input -
```

En MCP local, appeler `run_plugin` avec `id` à `range-scanner` et les réglages dans `data`.

La sortie reste bien en dessous de 1 Mio pour 100 instruments. Ce sont des backtests sur des bougies passées. Une paire retenue est une piste à examiner, pas un signal.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester et construire dans un répertoire temporaire sans installer le paquet.

```sh
(cd plugins/range-scanner && go test -race ./... && go vet ./...)
scripts/build-plugin.sh range-scanner "$(mktemp -d)"
```

`testdata/grid_scan_reference.json` contient la sortie de `analyze()` de `grid_scan.py` sur les bougies synthétiques de `synthetic_test.go`. Pour le régénérer :

1. Écrire les bougies avec `RANGE_SCANNER_DUMP=FICHIER go test -run TestDumpSynthetic`.
2. Lancer les fonctions du script dessus depuis une copie, avec `python3 -I -B`.

Ce module utilise la [licence MIT](LICENSE) d’okx-mcp.
