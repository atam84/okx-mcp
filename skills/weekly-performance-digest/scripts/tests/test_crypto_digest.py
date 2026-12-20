"""Crypto digest (okx-mcp adaptation): OKX Spot pairs and perpetual swaps.

The theses are written by the real trader-memory-core store (register, open, trim,
close), so the digest is tested against what the producer actually records for a
perpetual short, a perpetual long and a Spot pair.
"""

from __future__ import annotations

import importlib.util
import inspect
import json
from datetime import date
from pathlib import Path

import generate_weekly_digest as gwd
import pytest

_STORE = Path(__file__).resolve().parents[3] / "trader-memory-core" / "scripts" / "thesis_store.py"


@pytest.fixture(scope="module")
def store():
    spec = importlib.util.spec_from_file_location("thesis_store_for_crypto_digest", _STORE)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def _open(store, state, ticker, *, stop, entry, at, **position):
    tid = store.register(
        state,
        {
            "ticker": ticker,
            "thesis_type": "mean_reversion",
            "thesis_statement": f"{ticker} test trade",
            "origin": {"skill": "crypto-regime-analyzer", "output_file": "regime.json"},
            "exit": {"stop_loss": stop},
            "_source_date": at[:10],
        },
    )
    store.transition(state, tid, "ENTRY_READY", "ready", event_date=at)
    store.open_position(state, tid, entry, at, event_date=at, **position)
    return tid


def _perp(store, state, ticker, *, direction, entry, stop, contracts, ct_val, at):
    return _open(
        store,
        state,
        ticker,
        stop=stop,
        entry=entry,
        at=at,
        contracts=contracts,
        multiplier=ct_val,
        direction=direction,
        contract_symbol=ticker,
        contract_currency="USDT",
        asset_type="perpetual",
    )


@pytest.fixture
def week(tmp_path, store):
    """Week 2026-W45 (Mon 2 Nov - Sun 8 Nov): a perp short loss, a perp long win and a
    Spot win closed half a second before the week ends."""
    state = tmp_path / "theses"
    short = _perp(
        store,
        state,
        "ETH-USDT-SWAP",
        direction="SHORT",
        entry=2000.0,
        stop=2100.0,
        contracts=10,
        ct_val=0.1,
        at="2026-11-03T08:00:00+00:00",
    )
    at = "2026-11-03T20:00:00+00:00"
    store.close(state, short, "stop_hit", 2100.0, at, event_date=at)  # -100 USDT

    long = _perp(
        store,
        state,
        "BTC-USDT-SWAP",
        direction="LONG",
        entry=78000.0,
        stop=76000.0,
        contracts=2,
        ct_val=0.01,
        at="2026-11-04T00:00:00+00:00",
    )
    at = "2026-11-05T06:00:00+00:00"
    store.close(state, long, "target_hit", 82000.0, at, event_date=at)  # +80 USDT

    spot = _open(
        store,
        state,
        "BTC-USDT",
        stop=75000.0,
        entry=78000.0,
        at="2026-11-02T10:00:00+00:00",
        shares=0.01,
    )
    at = "2026-11-08T23:59:59.500000+00:00"
    store.close(state, spot, "target_hit", 79500.0, at, event_date=at)  # +15 USDT
    return state


def _by_ticker(theses):
    return {t["ticker"]: t for t in theses}


def test_week_window_includes_the_last_second(week):
    closed = gwd.gather_closed_theses(week, "2026-11-02", "2026-11-08")
    assert sorted(t["ticker"] for t in closed) == ["BTC-USDT", "BTC-USDT-SWAP", "ETH-USDT-SWAP"]
    # The Spot close at 23:59:59.5 on Sunday belongs to that week, not the next one.
    assert [t["ticker"] for t in gwd.gather_closed_theses(week, "2026-11-09", "2026-11-15")] == []


def test_r_multiple_follows_direction_and_contract_value(week):
    theses = _by_ticker(gwd.gather_closed_theses(week, "2026-11-02", "2026-11-08"))
    # Short stopped out above its entry: risk (2000-2100) * -1 * 10 * 0.1 = 100, P&L -100.
    assert gwd.calculate_r_multiple(theses["ETH-USDT-SWAP"]) == -1.0
    # Long: risk 2000 * 2 * 0.01 = 40, P&L 80.
    assert gwd.calculate_r_multiple(theses["BTC-USDT-SWAP"]) == 2.0
    # Spot: risk 3000 * 0.01 = 30, P&L 15.
    assert gwd.calculate_r_multiple(theses["BTC-USDT"]) == 0.5


def test_a_stop_moved_past_the_entry_gives_no_r_multiple(week):
    theses = _by_ticker(gwd.gather_closed_theses(week, "2026-11-02", "2026-11-08"))
    short = theses["ETH-USDT-SWAP"]
    short["exit"]["stop_loss"] = 1950.0  # trailed below a short's entry: no risk left
    assert gwd.calculate_r_multiple(short) is None
    spot = theses["BTC-USDT"]
    spot["exit"]["stop_loss"] = 78500.0
    assert gwd.calculate_r_multiple(spot) is None


def test_markets_directions_and_currency(week):
    theses = gwd.gather_closed_theses(week, "2026-11-02", "2026-11-08")
    by = _by_ticker(theses)
    assert [gwd.market_of(by[t]) for t in ("ETH-USDT-SWAP", "BTC-USDT-SWAP", "BTC-USDT")] == [
        "perpetual",
        "perpetual",
        "spot",
    ]
    assert gwd.direction_of(by["ETH-USDT-SWAP"]) == "SHORT"
    assert gwd.direction_of(by["BTC-USDT"]) == "LONG"
    assert {gwd.pnl_currency(t) for t in theses} == {"USDT"}

    out = gwd.calculate_metrics(theses)
    s, m = out["summary"], out["metrics"]
    assert (s["total_trades"], s["winners"], s["losers"]) == (3, 2, 1)
    assert s["total_realized_pnl"] == -5.0 and s["pnl_currency"] == "USDT"
    assert s["by_currency"] == {"USDT": {"total_trades": 3, "total_realized_pnl": -5.0}}
    assert m["r_multiple_avg"] == round((-1.0 + 2.0 + 0.5) / 3, 4)
    # Intraday trades read 0 or 1 whole days; hours keep them apart.
    assert m["avg_holding_hours_losers"] == 12.0
    assert m["avg_holding_hours_winners"] == 94.0  # (30 + 158) / 2

    patterns = gwd.analyze_patterns(theses)
    assert patterns["by_market"]["perpetual"] == {
        "wins": 1,
        "losses": 1,
        "total": 2,
        "win_rate": 0.5,
    }
    assert patterns["by_market"]["spot"]["wins"] == 1
    assert patterns["by_direction"]["SHORT"]["losses"] == 1
    assert patterns["by_direction"]["LONG"]["wins"] == 2


def test_mixed_currencies_are_flagged_not_converted(week):
    theses = gwd.gather_closed_theses(week, "2026-11-02", "2026-11-08")
    stock = {
        "ticker": "BRK-B",  # a share class, not a crypto pair
        "status": "CLOSED",
        "entry": {"actual_price": 400.0, "actual_date": "2026-11-02T15:00:00+00:00"},
        "exit": {"stop_loss": 390.0, "actual_date": "2026-11-06T20:00:00+00:00"},
        "position": {"shares": 5.0},
        "outcome": {"pnl_dollars": 25.0},
    }
    assert gwd.market_of(stock) == "equity" and gwd.pnl_currency(stock) == "USD"
    s = gwd.calculate_metrics([*theses, stock])["summary"]
    assert s["pnl_currency"] == "MIXED" and s["total_realized_pnl"] == 20.0
    assert s["by_currency"] == {
        "USD": {"total_trades": 1, "total_realized_pnl": 25.0},
        "USDT": {"total_trades": 3, "total_realized_pnl": -5.0},
    }


def test_perpetual_trims_report_contracts_and_currency(tmp_path, store):
    state = tmp_path / "theses"
    tid = _perp(
        store,
        state,
        "SOL-USDT-SWAP",
        direction="SHORT",
        entry=200.0,
        stop=210.0,
        contracts=4,
        ct_val=1.0,
        at="2026-11-02T00:00:00+00:00",
    )
    at = "2026-11-04T00:00:00+00:00"
    store.trim(state, tid, 1.5, 190.0, at, event_date=at)  # +15 USDT
    trims = gwd.gather_partial_trims(state, "2026-11-02", "2026-11-08")
    assert len(trims) == 1
    assert trims[0]["quantity_sold"] == 1.5 and trims[0]["shares_sold"] is None
    assert trims[0]["realized_pnl"] == 15.0 and trims[0]["currency"] == "USDT"


@pytest.mark.parametrize(
    "value, expected",
    [
        ("last", ("2026-11-02", "2026-11-08")),
        ("current", ("2026-11-09", "2026-11-10")),
        ("2026-W45", ("2026-11-02", "2026-11-08")),
        ("2026-w01", ("2025-12-29", "2026-01-04")),
    ],
)
def test_resolve_week(value, expected):
    assert gwd.resolve_week(value, today=date(2026, 11, 10)) == expected


@pytest.mark.parametrize("value", ["2026-45", "2026-W54", "lastweek"])
def test_resolve_week_rejects(value):
    with pytest.raises(ValueError, match="week"):
        gwd.resolve_week(value, today=date(2026, 11, 10))


def test_cli_week_writes_a_usdt_report(week, tmp_path, capsys):
    out = tmp_path / "reports"
    args = ["--state-dir", str(week), "--week", "2026-W45", "--output-dir", str(out)]
    assert gwd.main(args) == 0
    data = json.loads((out / "weekly_digest_2026-11-08.json").read_text(encoding="utf-8"))
    assert data["period"] == {"from": "2026-11-02", "to": "2026-11-08"}
    assert data["summary"]["pnl_currency"] == "USDT"
    assert set(data["pattern_analysis"]["by_market"]) == {"perpetual", "spot"}
    md = (out / "weekly_digest_2026-11-08.md").read_text(encoding="utf-8")
    assert "Total realized P&L: **-5.00 USDT**" in md
    assert "### By direction" in md and "| SHORT | 0 | 1 | 0.0% |" in md
    assert "Avg hold (W/L) hours" in md
    assert "excludes funding payments" in md and "$" not in md
    assert "P&L -5.00 USDT" in capsys.readouterr().out

    with pytest.raises(SystemExit):
        gwd.main([*args, "--to-date", "2026-11-08"])
    with pytest.raises(SystemExit):
        gwd.main(["--state-dir", str(week), "--week", "W45"])
    capsys.readouterr()


def test_the_digest_is_offline():
    source = inspect.getsource(gwd)
    for forbidden in ("urllib", "requests", "http.client", "socket", "subprocess", "api/v5"):
        assert forbidden not in source, forbidden


def test_mcp_cumulative_results_and_currency_rounding():
    rows = [
        dict(status="CLOSED", thesis_id="a", ticker="BTC-USDT",
             status_history=[{"status": "PARTIALLY_CLOSED", "realized_pnl": 1}],
             outcome=dict(pnl_dollars=2.675, pnl_pct=1.2)),
        dict(status="CLOSED", thesis_id="b", outcome=dict(pnl_dollars=-1, pnl_currency="USDC"),
             position=dict(asset_type="perpetual", direction="SHORT", quantity=0.5, multiplier=0.1),
             entry=dict(actual_price=100, actual_date="2026-12-01T23:00:00-01:00"),
             exit=dict(stop_loss=120, actual_date="2026-12-02T01:30:00Z")),
        dict(ticker="BTC-USDT", outcome=dict(pnl_dollars=0)),
    ]
    r = gwd.calculate_mcp_metrics(rows)
    assert r == gwd.calculate_mcp_metrics(rows[::-1])
    s = r["summary"]
    assert s["pnl_currency"] == "MIXED"
    assert s["total_realized_pnl"] == 1.68
    assert s["by_currency"]["USDT"] == dict(total_trades=2, total_realized_pnl=2.68)
    assert s["total_realized_pnl_pct"] is None
    assert (s["win_rate"], s["profit_factor"], s["expectancy"]) == (0.3333, 2.675, 0.56)
    assert r["metrics"]["r_multiple_avg"] == -1
    assert r["metrics"]["avg_holding_hours_losers"] == 1.5


@pytest.mark.parametrize("extra", [
    {"status": "PARTIALLY_CLOSED"}, {"outcome": {"pnl_pct": 10}},
    {"outcome": {"pnl_dollars": False}}, {"position": {"shares": -1}},
    {"outcome": {"pnl_dollars": 1, "pnl_currency": "MIXED"}},
    {"entry": {"actual_date": "2026-12-02"}, "exit": {"actual_date": "2026-12-01"}},
    {"thesis_id": "first"},
])
def test_mcp_rejects_ambiguous_rows(extra):
    row = dict(outcome=dict(pnl_dollars=2))
    with pytest.raises(ValueError):
        gwd.calculate_mcp_metrics([dict(row, thesis_id="first"), {**row, **extra}])
