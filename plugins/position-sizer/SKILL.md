# position-sizer

Estimate position size and risk at the stop. Supply `instrument`, `account_size`, `side` (`long` or `short`), `entry`, `lot_size` and exactly one of `stop` or `atr`. Spot supports long positions only. Linear USDT or USDC perpetuals require `contract_value` in base units per contract. Verify instrument specifications and costs separately.

The default risk is 1% of account size and the default ATR multiplier is 2. The estimate includes fees on both legs, defaulting to 0.10% per side for Spot and 0.05% for perpetuals. The `max_position_pct` and `available_margin` limits are optional. Enter `maint_margin_rate` as a fraction (default 0.01). The isolated-margin liquidation estimate excludes fees and funding.

The result is `NO_TRADE` if the minimum size is out of reach, leverage exceeds `max_leverage` or estimated liquidation occurs at or before the stop. Any `order_template` is a JSON suggestion only. The plugin sends no orders.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help position-sizer
okx-mcp plugins test position-sizer
```

For local MCP, call `run_plugin` with `id` set to `position-sizer` and the input object in `data`. Treat the result as advisory. Never send secrets.
