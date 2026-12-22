# Count Candles

Example of a plugin that receives public market data from the okx-mcp core instead of the caller. Use it to check that the core can supply candles: how many instruments and confirmed hourly candles arrived, how many were missing, and how many were downloaded for this call.

Input: only the reserved fields `instruments` (Spot USDT pairs), `top` (most traded live USDT pairs), `days`, `as_of` (RFC 3339) and `offline` (local store only).

Example data: `{"instruments":["BTC-USDT"],"days":2}`

It does not analyze prices. It needs no credentials or account data, and it never places orders.
