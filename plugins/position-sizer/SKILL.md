# position-sizer

Renseigner `instrument`, `account_size`, `side` (long ou short), `entry`, `lot_size` et exactement un champ parmi `stop` et `atr`. Au comptant, seul le sens long est admis. Un perpétuel linéaire USDT ou USDC nécessite `contract_value` en unités de base par contrat. Vérifier séparément les spécifications et les coûts.

Le risque par défaut est de 1 % du capital. Le multiplicateur ATR vaut 2. Le coût inclut les deux côtés avec, par défaut, 0,10 % par côté au comptant et 0,05 % sur perpétuel. Les limites `max_position_pct` et `available_margin` sont facultatives. La maintenance `maint_margin_rate` est une fraction (0,01 par défaut). La liquidation en marge isolée reste une estimation hors frais et financement.

Un minimum inaccessible, un levier supérieur à `max_leverage` ou une liquidation au stop ou avant donnent `NO_TRADE`. Le champ `order_template` éventuellement présent reste une suggestion JSON sans exécution.

Après installation et approbation locales, consulter le schéma et exécuter l’exemple fictif.

```sh
okx-mcp plugins help position-sizer
okx-mcp plugins test position-sizer
```

Via MCP local, utiliser `run_plugin` avec l’identifiant `position-sizer` et l’objet `data`. Le résultat est consultatif. Ne transmettre aucun secret.
