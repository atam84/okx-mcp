"""Generate a fictional two-week simulation with risk and data incidents."""
import json
from datetime import datetime, timezone

start = int(datetime(2026, 12, 1, 12, tzinfo=timezone.utc).timestamp() * 1000)
day = 86_400_000
plans = []
events = []
scenario = {
    "initial": [{"asset": "SOL", "price_usdt": "100", "protected": "15", "available": "5"},
                {"asset": "USDT", "available": "8000"}],
    "markets": [{"asset": "SOL", "tick_size": "0.1", "lot_size": "0.001", "min_size": "0.01"}],
    "dca": {"asset": "SOL", "start_ms": start, "interval_ms": day,
            "count": 14, "amount_usdt": "100", "fee_bps": "10"},
    "plans": plans, "events": events,
}
for i, price in enumerate([100, 101, 99, 102, 104, 103, 102, 105, 104, 107, 109, 107, 110, 111]):
    t = start + day * i
    close = price + (2 if i % 3 else -1)
    plans.append(dict(id=f"C{i+1:02}", asset="SOL", regime="uptrend", quantity="8" if i == 12 else "4",
                      at_ms=t, price=str(price), fee_bps="10", latency_ms=50))
    events.extend([
        dict(id=f"start{i}", kind="mark", asset="SOL", at_ms=t, price=str(price)),
        dict(id=f"ask{i}", kind="ask", asset="SOL", at_ms=t+60, price=str(price), quantity="4"),
        dict(id=f"move{i}", kind="mark", asset="SOL", at_ms=t+1200, price=str(close)),
        dict(id=f"bid{i}", kind="bid", asset="SOL", at_ms=t+1300, price=str(close), quantity="4"),
    ])
    if i == 4:
        events.extend([
            dict(id="flux", kind="feed_lost", at_ms=t+5000),
            dict(id="synchro", kind="resume", note="Flux de simulation rétabli", at_ms=t+9000),
        ])
    if i == 8:
        events.extend([
            dict(id="controle", kind="reconcile", asset="SOL", quantity="19", at_ms=t+5000),
            dict(id="audit", kind="reconcile", asset="SOL", quantity="20", at_ms=t+6000),
            dict(id="reprise", kind="resume", note="Quantité vérifiée", at_ms=t+9000),
        ])
print(json.dumps(scenario))
