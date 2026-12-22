# tier-ladder-detector

[English](README.md) · **Français**

Plugin détecteur pour la [liste de veille](../../README.fr.md#détecteurs-en-plugin). Il déclare la capacité `watch-detector`. La veille le lance à chaque passage d’une entrée qui le nomme, `plugin:tier-ladder-detector`, et lui donne les bougies 5 minutes et horaires de la paire, les paramètres de l’entrée et l’état qu’il a rendu la fois précédente.

Il suit une échelle de paliers virtuelle comme `tier_grid.py` d’okx-trading la trade, avec les mêmes règles que [`backtest_ladder`](../../README.fr.md#échelle-de-paliers-stratégie-t) :

- un palier détenu se vend un pas au-dessus de la référence, qui passe au prix de vente ;
- un palier vendu attend son rachat un pas sous sa vente ; le rachat y place la référence ;
- sans rachat en attente, une baisse d’un pas fait descendre la référence au prix ;
- dans une bougie, le chemin est ouverture, plus bas, plus haut, clôture pour une bougie haussière, et ouverture, plus haut, plus bas, clôture sinon ; les rachats passent avant les ventes.

Il lit les bougies 5 minutes clôturées qu’il n’a pas encore lues : un événement arrive au plus cinq minutes plus l’intervalle de passage après le contact. Il ne place aucun ordre : les événements disent à l’agent ou à l’utilisateur ce que l’échelle ferait.

| Paramètre | Défaut | Sens |
|---|---|---|
| `step_pct` | 2 | écart entre paliers, de 0,2 à 50 % |
| `tiers` | 4 | nombre de paliers, de 1 à 20 |
| `held_tiers` | tous | paliers détenus en coins au départ ; les autres attendent en USDT, un pas l’un sous l’autre |
| `ref` | dernier prix | référence de départ |
| `stop_pct` | 0 | racheter au marché un palier vendu quand le prix monte de ce pourcentage au-dessus de sa vente ; 0 ne le fait jamais |

| Événement | Sévérité | Quand |
|---|---|---|
| `ladder-start` | info | premier passage, ou nouveaux paramètres : l’échelle repart |
| `tier-sell` | action | un ou plusieurs paliers vendus |
| `tier-buyback` | action | un ou plusieurs paliers rachetés |
| `tier-stop` | action | un stop de hausse a racheté un palier |
| `ref-trail` | info | la référence a suivi une baisse, sans vente ni rachat |
| `ladder-gap` | info | des bougies manquaient depuis le passage précédent |

Les données de chaque événement donnent les niveaux touchés et l’échelle après le passage : `ref`, `held`, `waiting`, `next_sell` et `next_buyback`.

## Utilisation

Plugin Go autonome, protocole 1.0, compatible avec okx-mcp de `1.2.0-beta` inclus à `2.0.0` exclu ; il tourne comme détecteur à partir du cœur qui apporte les détecteurs en plugin. Voir [VERSION](VERSION) et [SKILL.md](SKILL.md). Il ne lit ni clé, ni compte, ni réseau.

```sh
okx-mcp plugins enable tier-ladder-detector
okx-mcp watch add OP-USDT -id op-ladder -detectors plugin:tier-ladder-detector \
  -params '{"tier-ladder-detector":{"step_pct":2,"tiers":4}}'
okx-mcp watch once
okx-mcp plugins test tier-ladder-detector
```

Via MCP avec `-enable-watch-write`, `watch_add` prend `plugin:tier-ladder-detector` dans `detectors` et les paramètres dans `plugin_params`.

## Développement

Depuis la racine du dépôt avec Go 1.26, tester puis compiler dans un dossier temporaire sans installation persistante.

```sh
(cd plugins/tier-ladder-detector && go test -race ./... && go vet ./...)
scripts/build-plugin.sh tier-ladder-detector "$(mktemp -d)"
```

Ce module utilise la [licence MIT](LICENSE) d’okx-mcp.
