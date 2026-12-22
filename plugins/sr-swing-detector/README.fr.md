# sr-swing-detector

[English](README.md) · **Français**

Plugin détecteur pour la [liste de surveillance](../../README.fr.md#détecteurs-en-plugin). Il déclare les capacités `watch-detector` et `watch-indicators`. La veille le lance à chaque passage d’une entrée qui le nomme, `plugin:sr-swing-detector`, et lui donne les bougies de la paire, leurs [indicateurs](../../README.fr.md#indicateurs-conservés), les paramètres de l’entrée et l’état qu’il a rendu la fois précédente.

Il suit une position à la fois, avec les niveaux de la stratégie F d’okx-trading (`sr_levels` dans `watch.py`) :

- **Mode.** UP quand le prix est au-dessus de la moyenne des 168 dernières heures clôturées, DOWN en dessous. Il ne change que si le prix franchit cette moyenne de 0,3 %.
- **Entrée.** UP achète un quart de la fourchette au-dessus du support, DOWN vend un quart sous la résistance. La fourchette est celle des 24 dernières heures, heure en cours comprise, ou d’une autre fenêtre.
- **Sorties.** La prise de profit est à 2 % de l’entrée. Le stop est 3 % au-delà du support (UP) ou de la résistance (DOWN) de la semaine, ou de l’entrée si elle est plus loin. Les deux sont figés une fois l’entrée touchée.
- **Entrée en attente.** Après une heure, une entrée dont le niveau a bougé de plus de 0,3 % doit être déplacée, et une entrée du mauvais côté de la tendance remplacée.

Il lit les bougies 5 minutes clôturées qu’il n’a pas encore lues : un événement arrive au plus cinq minutes plus l’intervalle de passage après le contact. Laisser les vrais stops sur OKX.

| Paramètre | Défaut | Sens |
|---|---|---|
| `window_h` | 24 | fenêtre de la fourchette en heures : de 24 à 168 sur les bougies horaires, de 1 à 12 sur celles de 5 minutes |
| `target_pct` ou `target` | 2 % | prise de profit, en pourcentage de l’entrée ou en unités de prix |
| `entry_zone_pct` | 25 | place de l’entrée dans la fourchette |
| `trend_days` | 7 | jours de la moyenne et des niveaux de la semaine, de 1 à 10 |
| `stop_buffer_pct` | 3 | stop au-delà du niveau de la semaine |
| `mode_band_pct` | 0,3 | bande autour de la moyenne |
| `reprice_pct`, `reprice_min_h` | 0,3 et 1 | quand une entrée en attente doit bouger |
| `direction` | `both` | `down` garde les seules entrées qui vendent d’abord, comme en marché baissier ; `up` celles qui achètent d’abord |
| `trade` | aucun | un ordre ou une position existante à suivre : `mode`, `status` (`pending` ou `open`), `entry`, et au besoin `take_profit` et `stop` |

| Événement | Gravité | Quand |
|---|---|---|
| `swing-entry-due` | action | aucune position : l’entrée à placer, avec sa prise de profit et son stop |
| `swing-reprice` | action | l’entrée en attente doit bouger, changer de côté ou être annulée |
| `swing-entry` | action | l’entrée a été touchée |
| `swing-exit`, `swing-stop` | action | la prise de profit ou le stop a été touché |
| `swing-start`, `swing-idle` | info | une position donnée est suivie ; pas d’entrée dans la direction permise |
| `swing-mode` | info | la tendance a changé pendant une position : elle garde ses sorties |
| `swing-gap` | info | des bougies manquaient depuis le passage précédent |

Le RSI, le MACD et le volume horaires terminent les messages, et les données contiennent tous les indicateurs. Ils servent de contexte : aucun événement n’en dépend. Vérifier sur l’historique qu’un filtre apporte quelque chose avant d’en ajouter un.

Le détecteur connaît les prix, pas les ordres. Un niveau touché n’est pas forcément une exécution, et il ignore le solde, le budget et les règles de l’utilisateur, comme une pause ou une vente de verrouillage. Il ne place aucun ordre.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.4.0-beta` inclus, premier cœur à fournir des indicateurs, à `2.0.0` exclu. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Il ne lit ni clé, ni compte, ni réseau. Une paire doit avoir 7 jours de bougies horaires.

```sh
okx-mcp plugins enable sr-swing-detector
okx-mcp watch add SOL-USDT -id sol-swing -detectors plugin:sr-swing-detector \
  -params '{"sr-swing-detector":{"target_pct":2,"direction":"down"}}'
okx-mcp watch once
okx-mcp plugins test sr-swing-detector
```

Pour suivre un ordre réel, le donner dans `trade`, puis remplacer l’entrée de veille avec `-replace` quand l’ordre change autrement que sur le conseil du détecteur.

Via MCP avec `-enable-watch-write`, `watch_add` prend `plugin:sr-swing-detector` dans `detectors` et les paramètres dans `plugin_params`.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/sr-swing-detector && go test -race ./... && go vet ./...)
scripts/build-plugin.sh sr-swing-detector "$(mktemp -d)"
```

Ce module utilise la [licence MIT](LICENSE) d’okx-mcp.
