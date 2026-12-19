"""Generate fictional, reproducible input for the prediction pipeline."""
import json
from random import Random

rng = Random(197)
day = 86_400_000
scenario = {
    "initial": [{"asset": "SOL", "available": "60", "price_usdt": "100"},
                {"asset": "USDT", "available": "4000"}],
    "markets": [{"asset": "SOL", "tick_size": "0.1", "lot_size": "0.001", "min_size": "0.01"}],
    "sell_assets": ["SOL"],
    "model": {"calibration_ms": 64 * day, "test_ms": 96 * day},
    "plans": [], "events": [],
}
for i in range(128):
    t = i * day
    up = i % 2 == 0
    size = rng.choice([1, 2, 3])
    latency = rng.choice([25, 75, 150])
    scenario["plans"].append(dict(id=f"p{i}", at_ms=t, asset="SOL",
                                  regime="uptrend" if up else "downtrend",
                                  quantity=str(size), price="100", latency_ms=latency, fee_bps="10"))
    move = 1 if rng.random() < (0.72 if size == 1 else 0.43) else -1
    final = str(100 + (move if up else -move))
    scenario["events"].extend([
        dict(id=f"start{i}", at_ms=t, kind="mark", asset="SOL", price="100"),
        dict(id=f"q{i}", at_ms=t + rng.choice([50, 100, 200]), kind="ask" if up else "bid",
             asset="SOL", price="100", quantity=str(size)),
        dict(id=f"mark{i}", at_ms=t+4000, kind="mark", asset="SOL", price=final),
        dict(id=f"end{i}", at_ms=t+4500, kind="bid" if up else "ask", asset="SOL", price=final, quantity="5"),
    ])
print(json.dumps(scenario))
