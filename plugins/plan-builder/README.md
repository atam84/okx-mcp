# plan-builder

[Français](README.fr.md)

Builds the `plan` object that `place_order` and `place_trigger_order` require for a new entry. It applies the server's estimate, `value × (|price − loss price| / price + cost_bps / 10000)`, so the plan passes the server's check when the order uses the same size and price. Offline: no network, no key, no order.

| Input | Use |
|---|---|
| `kind` | `entry` for a position with a stop-loss, `exit_buy` for a buy-back without one |
| `side` | `buy` (default) or `sell` for a short swap entry. `exit_buy` is always a buy |
| `price`, `size` | Limit price, or last price for a market order, and the size in base units or contracts |
| `lot_size`, `tick_size`, `min_size` | From `get_instrument`. Size, price and invalidation must be aligned |
| `contract_value`, `quote_rate_usdt` | For linear swaps, the contract value; for a quote other than USDT, its USDT rate. Both default to 1 |
| `invalidation_price`, `stop_order_price` | Entry only: the stop trigger, and its limit price when worse |
| `exit_buy_distance_pct` | Buy-back only: estimated invalidation below the price, 15 by default |
| `cost_bps` | Round-trip fees and slippage, 30 by default. Start from `get_fee_rates` |
| `max_risk_usdt` | The server's `-max-risk-usdt`, 5 by default |
| `reason` | The user-approved rationale, 1 to 500 bytes |

The budget is the estimated loss rounded up to the cent plus one cent. When it exceeds the cap, an entry is reduced to the largest lot multiple whose loss stays at least two cents under the cap (`SIZE_REDUCED`). A buy-back is not reduced and returns `NO_PLAN`, as does a reduced size below `min_size` or a single lot above the cap. `NO_PLAN` means do not place the order.

```json
{"kind":"entry","instrument":"SOL-USDT","price":"125.40","size":"1.5","lot_size":"0.0001","tick_size":"0.01","invalidation_price":"121.00","reason":"Breakout retest with a stop under the range"}
```

The example is cut to 1.0426 SOL with an estimated loss of 4.98 USDT and a budget of 4.99 USDT under the default 5 USDT cap. The estimate ignores gaps and partial fills: the realized loss can be higher.
