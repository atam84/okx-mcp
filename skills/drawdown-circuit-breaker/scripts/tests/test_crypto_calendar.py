"""The crypto calendar (okx-mcp adaptation): 24/7 markets, UTC days.

Days are UTC days, weeks start Monday 00:00 UTC, months on the 1st at 00:00
UTC, and a halt lifts at the next such boundary, weekends included. The
original XNYS rules stay available as calendar="xnys" (pinned by
test_check_circuit_breaker.py).
"""

from __future__ import annotations

import importlib.util
import json
from datetime import datetime, timezone
from pathlib import Path

import check_circuit_breaker as cb
import pytest
import yaml

UTC = timezone.utc


def closed_thesis(state_dir: Path, thesis_id: str, pnl: float, at: str, *, ticker="BTC-USDT-SWAP"):
    """A CLOSED thesis whose whole P&L is realized by one ledger event at `at`."""
    state_dir.mkdir(parents=True, exist_ok=True)
    thesis = {
        "thesis_id": thesis_id,
        "ticker": ticker,
        "status": "CLOSED",
        "status_history": [
            {"status": "ACTIVE", "at": "2026-11-01T00:00:00+00:00", "reason": "opened"},
            {
                "status": "CLOSED",
                "at": at,
                "reason": "closed",
                "quantity_sold": 1,
                "realized_pnl": pnl,
            },
        ],
        "entry": {"actual_price": 100.0, "actual_date": "2026-11-01T00:00:00+00:00"},
        "exit": {"actual_price": 99.0, "actual_date": at, "exit_reason": "stop_hit"},
        "outcome": {"pnl_dollars": pnl},
    }
    (state_dir / f"{thesis_id}.yaml").write_text(yaml.safe_dump(thesis), encoding="utf-8")


def evaluate(state_dir: Path, as_of: str, calendar: str | None = None, **config) -> dict:
    theses, quality, warnings = cb.load_theses(state_dir)
    return cb.evaluate_circuit_breaker(
        theses,
        10_000.0,
        cb.parse_as_of(as_of, calendar),
        cb.CircuitConfig(**config),
        initial_quality=quality,
        initial_warnings=warnings,
        calendar=calendar,
    )


def rules(result: dict) -> dict[str, str]:
    return {rule["rule"]: rule["active_until"] for rule in result["triggered_rules"]}


def test_crypto_is_the_default_calendar():
    assert cb.DEFAULT_CALENDAR == "crypto"
    assert cb.parse_as_of("2026-11-10") == datetime(2026, 11, 10, 23, 59, 59, 999999, tzinfo=UTC)
    assert cb.parse_as_of(None).utcoffset().total_seconds() == 0
    with pytest.raises(ValueError, match="calendar must be one of"):
        cb.parse_as_of("2026-11-10", "nyse")


def test_days_are_utc_days(tmp_path):
    # 23:00 UTC on 10 Nov is 18:00 in New York; 04:30 UTC on 11 Nov is still 10 Nov there.
    closed_thesis(tmp_path, "th_btc_rev_20261110_0001", -300.0, "2026-11-10T23:00:00+00:00")
    crypto = evaluate(tmp_path, "2026-11-11T04:30:00+00:00")
    assert crypto["calendar"] == "crypto" and crypto["as_of_date"] == "2026-11-11"
    assert crypto["metrics"]["realized_pnl_today"] == 0.0
    assert "max_daily_loss" not in rules(crypto)

    xnys = evaluate(tmp_path, "2026-11-11T04:30:00+00:00", calendar="xnys")
    assert xnys["as_of_date"] == "2026-11-10" and xnys["metrics"]["realized_pnl_today"] == -300.0
    assert rules(xnys)["max_daily_loss"] == "2026-11-11T00:00:00-05:00"


def test_daily_halt_lifts_at_the_next_utc_midnight_even_on_weekends(tmp_path):
    closed_thesis(
        tmp_path, "th_btc_rev_20261113_0001", -300.0, "2026-11-13T21:00:00+00:00"
    )  # Friday
    crypto = evaluate(tmp_path, "2026-11-13T22:00:00+00:00")
    assert crypto["recommendation"] == "HALTED"
    assert rules(crypto)["max_daily_loss"] == "2026-11-14T00:00:00+00:00"  # Saturday
    # The equity calendar waits for Monday's session.
    xnys = evaluate(tmp_path, "2026-11-13T22:00:00+00:00", calendar="xnys")
    assert rules(xnys)["max_daily_loss"] == "2026-11-16T00:00:00-05:00"


def test_weeks_run_monday_to_sunday_utc(tmp_path):
    closed_thesis(
        tmp_path, "th_eth_rev_20261109_0001", -300.0, "2026-11-09T00:30:00+00:00"
    )  # Monday
    closed_thesis(
        tmp_path, "th_eth_rev_20261115_0002", -300.0, "2026-11-15T23:30:00+00:00"
    )  # Sunday
    result = evaluate(tmp_path, "2026-11-15T23:45:00+00:00")
    assert result["metrics"]["realized_pnl_wtd"] == -600.0
    assert rules(result)["weekly_drawdown_halt"] == "2026-11-16T00:00:00+00:00"
    # On Monday 16 Nov a new week starts: the weekly halt is over.
    monday = evaluate(tmp_path, "2026-11-16T00:00:01+00:00", losing_streak_n=5)
    assert (
        monday["metrics"]["realized_pnl_wtd"] == 0.0
        and monday["recommendation"] == "TRADING_ALLOWED"
    )


def test_monthly_halt_lifts_on_the_first_of_next_month_utc(tmp_path):
    closed_thesis(tmp_path, "th_sol_rev_20261231_0001", -900.0, "2026-12-31T23:00:00+00:00")
    result = evaluate(tmp_path, "2026-12-31")
    assert rules(result)["monthly_drawdown_halt"] == "2027-01-01T00:00:00+00:00"
    assert rules(result)["max_daily_loss"] == "2027-01-01T00:00:00+00:00"


def test_producer_bare_dates_count_on_the_named_utc_day(tmp_path):
    # trader-memory-core widens `trim --date 2026-11-10` to 2026-11-10T00:00:00+00:00.
    closed_thesis(tmp_path, "th_btc_rev_20261110_0001", -300.0, "2026-11-10T00:00:00+00:00")
    result = evaluate(tmp_path, "2026-11-10")
    assert result["metrics"]["realized_pnl_today"] == -300.0


def test_losing_streak_cooldown_is_calendar_independent(tmp_path):
    closed_thesis(tmp_path, "th_btc_rev_20261114_0001", -10.0, "2026-11-14T10:00:00+00:00")
    closed_thesis(tmp_path, "th_eth_rev_20261115_0002", -10.0, "2026-11-15T09:00:00+02:00")
    result = evaluate(tmp_path, "2026-11-15T12:00:00+00:00")
    assert result["recommendation"] == "COOLDOWN"
    # 24 hours after the last loss exit, 07:00 UTC.
    assert rules(result)["losing_streak_cooldown"] == "2026-11-16T07:00:00+00:00"
    assert result["metrics"]["last_loss_exit_at"] == "2026-11-15T07:00:00+00:00"


def test_crypto_calendar_needs_no_exchange_calendar(tmp_path, monkeypatch):
    def unavailable(*_args, **_kwargs):
        raise AssertionError("the XNYS calendar must not be queried on the crypto calendar")

    monkeypatch.setattr(cb, "next_session_after", unavailable)
    monkeypatch.setattr(cb, "next_session_on_or_after", unavailable)
    closed_thesis(tmp_path, "th_btc_rev_20261110_0001", -900.0, "2026-11-10T12:00:00+00:00")
    result = evaluate(tmp_path, "2026-11-10T13:00:00+00:00")
    assert set(rules(result)) == {"max_daily_loss", "weekly_drawdown_halt", "monthly_drawdown_halt"}


def test_cli_reports_the_calendar(tmp_path, capsys):
    state = tmp_path / "theses"
    closed_thesis(state, "th_btc_rev_20261110_0001", -300.0, "2026-11-10T12:00:00+00:00")
    out = tmp_path / "reports"
    args = [
        "--state-dir",
        str(state),
        "--account-size",
        "10000",
        "--as-of",
        "2026-11-10T13:00:00Z",
        "--output-dir",
        str(out),
    ]
    assert cb.main(args) == 0
    data = json.loads(next(out.glob("*.json")).read_text(encoding="utf-8"))
    assert data["calendar"] == "crypto" and data["recommendation"] == "HALTED"
    assert rules(data)["max_daily_loss"] == "2026-11-11T00:00:00+00:00"
    assert "**Calendar:** crypto (24/7, UTC days, weeks from Monday)" in next(
        out.glob("*.md")
    ).read_text(encoding="utf-8")

    xnys_out = tmp_path / "xnys"
    assert cb.main([*args[:-1], str(xnys_out), "--calendar", "xnys"]) == 0
    data = json.loads(next(xnys_out.glob("*.json")).read_text(encoding="utf-8"))
    assert (
        data["calendar"] == "xnys" and rules(data)["max_daily_loss"] == "2026-11-11T00:00:00-05:00"
    )
    capsys.readouterr()


def load_thesis_store():
    path = (
        Path(__file__).resolve().parents[3] / "trader-memory-core" / "scripts" / "thesis_store.py"
    )
    spec = importlib.util.spec_from_file_location("thesis_store_for_crypto_calendar", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_a_losing_perpetual_short_from_trader_memory_core_halts(tmp_path):
    store = load_thesis_store()
    state = tmp_path / "theses"
    tid = store.register(
        state,
        {
            "ticker": "ETH-USDT-SWAP",
            "thesis_type": "mean_reversion",
            "thesis_statement": "short the pump",
            "origin": {"skill": "test", "output_file": "t.json"},
            "_source_date": "2026-11-10",
        },
    )
    store.transition(state, tid, "ENTRY_READY", "ready", event_date="2026-11-10T08:00:00+00:00")
    store.open_position(
        state,
        tid,
        2000.0,
        "2026-11-10T08:00:00+00:00",
        contracts=50,
        multiplier=0.1,
        direction="SHORT",
        contract_currency="USDT",
        asset_type="perpetual",
        event_date="2026-11-10T08:00:00+00:00",
    )
    store.trim(state, tid, 20, 2100.0, "2026-11-10T09:00:00+00:00")  # -200 USDT
    store.close(
        state,
        tid,
        "stop_hit",
        2150.0,
        "2026-11-10T10:00:00+00:00",
        event_date="2026-11-10T10:00:00+00:00",
    )  # -450 USDT
    result = evaluate(state, "2026-11-10T12:00:00+00:00")
    assert result["data_quality"] == "OK" and result["warnings"] == []
    assert result["metrics"]["realized_pnl_today"] == -650.0
    assert result["recommendation"] == "HALTED"
    assert rules(result)["max_daily_loss"] == "2026-11-11T00:00:00+00:00"
