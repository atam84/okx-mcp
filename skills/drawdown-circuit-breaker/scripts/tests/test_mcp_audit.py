"""Independent UTC and exact loss-limit checks for the offline bridge."""
from datetime import datetime, timezone

import check_circuit_breaker as cb


def closed(key, at, pnl):
    return {
        "thesis_id": key,
        "ticker": "TEST",
        "status": "CLOSED",
        "status_history": [{"status": "CLOSED", "at": at, "realized_pnl": pnl}],
        "outcome": {"pnl_dollars": pnl},
    }


def evaluate(records, capital=10000, at="2026-12-31T23:59:59Z", **config):
    return cb.evaluate_circuit_breaker(
        records, capital, datetime.fromisoformat(at).astimezone(timezone.utc),
        cb.CircuitConfig(**config), calendar="crypto",
    )


def test_exact_limit_without_rounding_to_cents():
    for capital in (1, 35, 100, 105, 110, 999):
        for offset in (-1, 0, 1):
            # 2% in units of 1/1000. Never use percentage multiplication in the oracle.
            pnl = (-20 * capital + offset) / 1000
            result = evaluate([closed("a", "2026-12-31", pnl)], capital)
            assert (result["recommendation"] == "HALTED") == (offset <= 0), (capital, pnl)
            assert result["metrics"]["realized_pnl_today"] == pnl


def test_utc_buckets_and_lifts():
    records = [
        closed("a", "2026-12-27T23:59:59Z", -300),
        closed("b", "2026-12-28T00:00:00Z", -300),
        closed("c", "2027-01-01T00:30:00+01:00", -200),
        closed("d", "2027-01-01T00:00:00Z", 5000),
    ]
    result = evaluate(records)
    metrics = result["metrics"]
    assert [metrics[k] for k in ("realized_pnl_today", "realized_pnl_wtd", "realized_pnl_mtd")] == [-200,-500,-800]
    assert metrics["consecutive_losses"] == 3
    assert result["recommendation"] == "HALTED"
    assert {r["rule"]: r["active_until"] for r in result["triggered_rules"]} == {
        "max_daily_loss": "2027-01-01T00:00:00+00:00",
        "weekly_drawdown_halt": "2027-01-04T00:00:00+00:00",
        "monthly_drawdown_halt": "2027-01-01T00:00:00+00:00",
        "losing_streak_cooldown": "2027-01-01T23:30:00+00:00",
    }
    assert evaluate(records, at="2027-01-01T00:00:00Z")["metrics"]["consecutive_losses"] == 0


def test_future_result_does_not_change_quality():
    records = [closed("a", "2026-12-31", -1)]
    future = closed("b", "2027-01-01", -50)
    future["outcome"]["pnl_dollars"] = 10
    result = evaluate(records + [future])
    assert result["recommendation"] == "TRADING_ALLOWED"
    assert result["data_quality"] == "OK"


def test_cooldown_boundary():
    records = [closed("a","2026-12-31T12:00:00Z",-1),closed("b","2026-12-31T13:00:00Z",-1)]
    assert evaluate(records, at="2027-01-01T12:59:59Z")["recommendation"] == "COOLDOWN"
    assert evaluate(records, at="2027-01-01T13:00:00Z")["recommendation"] == "TRADING_ALLOWED"
