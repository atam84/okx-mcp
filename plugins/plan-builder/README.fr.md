# plan-builder

[English](README.md)

Construit l’objet `plan` qu’exigent `place_order` et `place_trigger_order` pour une nouvelle entrée. Il applique l’estimation du serveur, `valeur × (|prix − prix de perte| / prix + cost_bps / 10000)` : le plan passe le contrôle du serveur si l’ordre reprend la même taille et le même prix. Hors ligne : ni réseau, ni clé, ni ordre.

| Entrée | Usage |
|---|---|
| `kind` | `entry` pour une position avec stop, `exit_buy` pour un rachat sans stop |
| `side` | `buy` (par défaut) ou `sell` pour une entrée courte sur perpétuel. `exit_buy` est toujours un achat |
| `price`, `size` | Prix limite, ou dernier prix pour un ordre au marché, et taille en unités ou en contrats |
| `lot_size`, `tick_size`, `min_size` | Issus de `get_instrument`. Taille, prix et invalidation doivent être alignés |
| `contract_value`, `quote_rate_usdt` | Valeur du contrat d’un perpétuel linéaire ; cours en USDT d’une autre devise de cotation. 1 par défaut |
| `invalidation_price`, `stop_order_price` | Entrée seulement : déclencheur du stop, et son prix limite s’il est moins favorable |
| `exit_buy_distance_pct` | Rachat seulement : invalidation estimée sous le prix, 15 par défaut |
| `cost_bps` | Frais aller-retour et glissement, 30 par défaut. Partir de `get_fee_rates` |
| `max_risk_usdt` | Le `-max-risk-usdt` du serveur, 5 par défaut |
| `reason` | Justification validée par l’utilisateur, de 1 à 500 octets |

Le budget est la perte estimée arrondie au centime supérieur plus un centime. S’il dépasse le plafond, une entrée est réduite au plus grand multiple du lot dont la perte reste au moins deux centimes sous le plafond (`SIZE_REDUCED`). Un rachat n’est pas réduit et renvoie `NO_PLAN`, comme une taille réduite sous `min_size` ou un seul lot au-dessus du plafond. `NO_PLAN` signifie : ne pas passer l’ordre.

```json
{"kind":"entry","instrument":"SOL-USDT","price":"125.40","size":"1.5","lot_size":"0.0001","tick_size":"0.01","invalidation_price":"121.00","reason":"Breakout retest with a stop under the range"}
```

L’exemple est réduit à 1,0426 SOL, avec une perte estimée de 4,98 USDT et un budget de 4,99 USDT sous le plafond par défaut de 5 USDT. L’estimation ignore les écarts de cours et les exécutions partielles : la perte réelle peut être plus élevée.
