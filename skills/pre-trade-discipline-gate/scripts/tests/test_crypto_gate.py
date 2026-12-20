"""Crypto use of the gate (okx-mcp adaptation).

A crypto-regime-analyzer report can serve as the market context, bare dates
are UTC days by default, and the gate stays offline: it reads local files and
can never place an order.
"""

from __future__ import annotations

import importlib.util
import inspect
import json
from datetime import datetime, timedelta, timezone
from pathlib import Path

import check_pre_trade_discipline as gate
import pytest
import yaml

UTC = timezone.utc
AS_OF = datetime(2026, 11, 10, 20, 0, tzinfo=UTC)


def write_json(path: Path, data) -> Path:
    path.write_text(json.dumps(data), encoding="utf-8")
    return path


def regime(tmp_path: Path, zone: str, *, age=timedelta(hours=2), as_of="auto", name="regime.json"):
    report = {
        "metadata": {"universe_size": 20},
        "components": {},
        "composite": {"score": 60, "zone": zone, "guidance": "Mixed conditions observed"},
    }
    if as_of == "auto":
        report["metadata"]["as_of"] = (AS_OF - age).isoformat()
    elif as_of is not None:
        report["metadata"]["as_of"] = as_of
    return write_json(tmp_path / name, report)


def candidate(**overrides):
    base = {
        "symbol": "btc-usdt-swap",
        "order_intent": "ENTRY_READY",
        "entry_in_written_plan": True,
        "stop_predefined": True,
        "size_within_plan": True,
        "planned_risk_dollars": 50,
        "actual_risk_dollars": 50,
    }
    return {**base, **overrides}


def evaluate(tmp_path: Path, market: Path | None, *, as_of=AS_OF, state_dir=None, **kwargs) -> dict:
    circuit = write_json(tmp_path / "circuit.json", {"recommendation": "TRADING_ALLOWED"})
    return gate.evaluate_pre_trade_gate(
        [candidate()],
        as_of=as_of,
        state_dir=state_dir,
        revenge_window_hours=24.0,
        market_regime_decision=market,
        circuit_breaker_decision=circuit,
        output_dir=tmp_path / "out",
        json_only=True,
        **kwargs,
    )


def reasons(result: dict) -> str:
    return " | ".join(result["candidate_results"][0]["reasons"])


@pytest.mark.parametrize("zone", ["RISK_ON", "NEUTRAL"])
def test_constructive_crypto_regime_lets_the_order_through(tmp_path, zone):
    result = evaluate(tmp_path, regime(tmp_path, zone))
    assert result["overall_decision"] == "GO", reasons(result)
    assert result["calendar"] == "crypto"
    assert result["market_context"] == {
        "source": "crypto-regime-analyzer",
        "zone": zone,
        "as_of": (AS_OF - timedelta(hours=2)).isoformat(),
        "age_hours": 2.0,
    }
    assert result["candidate_results"][0]["symbol"] == "BTC-USDT-SWAP"


@pytest.mark.parametrize(
    "zone, expected",
    [
        ("RISK_OFF", "crypto regime is RISK_OFF"),
        ("UNKNOWN", "crypto regime is UNKNOWN (Mixed"),
        ("SIDEWAYS", "zone is unknown: SIDEWAYS"),
    ],
)
def test_defensive_or_unknown_regime_needs_review(tmp_path, zone, expected):
    result = evaluate(tmp_path, regime(tmp_path, zone))
    # The regime's zones are descriptive: review, not a flat NO_GO.
    assert result["overall_decision"] == "REVIEW_REQUIRED"
    assert expected in reasons(result)


def test_stale_or_future_regime_is_not_trusted(tmp_path):
    stale = evaluate(tmp_path, regime(tmp_path, "RISK_ON", age=timedelta(hours=25)))
    assert stale["overall_decision"] == "REVIEW_REQUIRED" and "25.0h old (max 24h)" in reasons(
        stale
    )

    relaxed = evaluate(
        tmp_path, regime(tmp_path, "RISK_ON", age=timedelta(hours=25)), max_regime_age_hours=48
    )
    assert relaxed["overall_decision"] == "GO"

    future = evaluate(tmp_path, regime(tmp_path, "RISK_ON", age=-timedelta(hours=1)))
    assert future[
        "overall_decision"
    ] == "REVIEW_REQUIRED" and "newer than the evaluation" in reasons(future)

    undated = evaluate(tmp_path, regime(tmp_path, "RISK_ON", as_of=None))
    assert undated["overall_decision"] == "REVIEW_REQUIRED" and "metadata.as_of" in reasons(undated)


def test_exposure_coach_decisions_are_unchanged(tmp_path):
    allowed = evaluate(
        tmp_path, write_json(tmp_path / "e.json", {"recommendation": "NEW_ENTRY_ALLOWED"})
    )
    assert allowed["overall_decision"] == "GO"
    assert allowed["market_context"] == {
        "source": "exposure-coach",
        "recommendation": "NEW_ENTRY_ALLOWED",
    }
    reduce = evaluate(tmp_path, write_json(tmp_path / "e.json", {"recommendation": "REDUCE_ONLY"}))
    assert reduce["overall_decision"] == "NO_GO"
    missing = evaluate(tmp_path, None)
    assert missing["overall_decision"] == "REVIEW_REQUIRED" and "not provided" in reasons(missing)


def closed_loss(state_dir: Path, thesis_id: str, exit_at: str) -> None:
    state_dir.mkdir(parents=True, exist_ok=True)
    thesis = {
        "thesis_id": thesis_id,
        "ticker": "ETH-USDT-SWAP",
        "status": "CLOSED",
        "status_history": [
            {"status": "CLOSED", "at": exit_at, "reason": "stop", "realized_pnl": -120.0}
        ],
        "exit": {"actual_date": exit_at, "actual_price": 2150.0, "exit_reason": "stop_hit"},
        "outcome": {"pnl_dollars": -120.0},
    }
    (state_dir / f"{thesis_id}.yaml").write_text(yaml.safe_dump(thesis), encoding="utf-8")


def test_bare_dates_are_utc_days_by_default(tmp_path):
    # A loss recorded with a bare date, 9 Nov: UTC midnight on the crypto calendar,
    # 05:00 UTC (midnight in New York) on xnys.
    state = tmp_path / "theses"
    closed_loss(state, "th_ethusdtswap_rev_20261109_0001", "2026-11-09")
    as_of = datetime(2026, 11, 10, 2, 0, tzinfo=UTC)
    market = regime(tmp_path, "NEUTRAL", age=timedelta(0))
    market = write_json(
        market, {**json.loads(market.read_text()), "metadata": {"as_of": as_of.isoformat()}}
    )

    crypto = evaluate(tmp_path, market, as_of=as_of, state_dir=state)
    assert crypto["overall_decision"] == "GO", reasons(crypto)  # 26 h before as_of
    xnys = evaluate(tmp_path, market, as_of=as_of, state_dir=state, calendar="xnys")
    assert xnys["overall_decision"] == "NO_GO" and "recent losing exit" in reasons(xnys)

    assert gate.parse_as_of("2026-11-10") == datetime(2026, 11, 10, 23, 59, 59, 999999, tzinfo=UTC)
    with pytest.raises(ValueError, match="calendar must be one of"):
        gate.parse_as_of("2026-11-10", "nyse")


def load_thesis_store():
    path = (
        Path(__file__).resolve().parents[3] / "trader-memory-core" / "scripts" / "thesis_store.py"
    )
    spec = importlib.util.spec_from_file_location("thesis_store_for_crypto_gate", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_a_recent_perpetual_loss_blocks_a_revenge_trade(tmp_path):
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
        contracts=10,
        multiplier=0.1,
        direction="SHORT",
        contract_currency="USDT",
        asset_type="perpetual",
        event_date="2026-11-10T08:00:00+00:00",
    )
    store.close(
        state,
        tid,
        "stop_hit",
        2100.0,
        "2026-11-10T10:00:00+00:00",
        event_date="2026-11-10T10:00:00+00:00",
    )  # -100 USDT
    result = evaluate(tmp_path, regime(tmp_path, "RISK_ON"), state_dir=state)
    assert result["overall_decision"] == "NO_GO"
    assert "ETH-USDT-SWAP -100.00 at 2026-11-10T10:00:00+00:00" in reasons(result)


def test_cli_with_a_crypto_regime_report(tmp_path, capsys):
    answers = write_json(tmp_path / "answers.json", {"candidates": [candidate()]})
    circuit = write_json(tmp_path / "circuit.json", {"recommendation": "TRADING_ALLOWED"})
    out = tmp_path / "out"
    args = [
        "--answers-file",
        str(answers),
        "--as-of",
        AS_OF.isoformat(),
        "--market-regime-decision",
        str(regime(tmp_path, "NEUTRAL")),
        "--circuit-breaker-decision",
        str(circuit),
        "--output-dir",
        str(out),
        "--journal-dir",
        str(tmp_path / "journal"),
    ]
    assert gate.main(args) == 0
    data = json.loads(next(out.glob("*.json")).read_text(encoding="utf-8"))
    assert data["overall_decision"] == "GO" and data["calendar"] == "crypto"
    assert data["market_context"]["zone"] == "NEUTRAL"
    md = next(out.glob("*.md")).read_text(encoding="utf-8")
    assert (
        "**Market context:** crypto regime NEUTRAL (as of 2026-11-10T18:00:00+00:00, 2h old)" in md
    )
    with pytest.raises(SystemExit):
        gate.main([*args, "--max-regime-age-hours", "0"])
    capsys.readouterr()


def test_the_gate_is_offline_and_places_no_order():
    source = inspect.getsource(gate)
    for forbidden in (
        "urllib",
        "requests",
        "http.client",
        "socket",
        "api/v5",
        "place_order",
        "subprocess",
    ):
        assert forbidden not in source, forbidden


def test_offline_checklist_truth_table():
    from itertools import product

    for plan, stop, size in product((False, True), repeat=3):
        for actual in ("0", "5", "5.0000000000000001", None, False, -1):
            row = dict(symbol="btc-usdt", order_intent="ENTRY_READY",
                       entry_in_written_plan=plan, stop_predefined=stop, size_within_plan=size,
                       planned_risk_dollars=5, actual_risk_dollars=actual)
            result = gate.evaluate_crypto_input([row], "2026-12-02T00:30:00+01:00")
            blocked = not all((plan, stop, size)) or actual == "5.0000000000000001"
            expected = "NO_GO" if blocked else "REVIEW_REQUIRED"
            assert result["as_of"] == "2026-12-01T23:30:00+00:00"
            assert result["overall_decision"] == expected
            candidate = result["candidate_results"][0]
            assert candidate["decision"] == expected
            assert candidate["checklist_answers"]["actual_risk_dollars"] == (
                actual if isinstance(actual, str) else None
            )
            assert "market_regime artifact not provided" in candidate["reasons"]
            assert "circuit_breaker artifact not provided" in candidate["reasons"]
            assert result["metrics"]["theses_scanned"] == 0
            assert "artifact_paths" not in result


def test_offline_checklist_priority_in_both_orders():
    rows = []
    for intent, expected in (("WATCHLIST", "NO_ACTIONABLE_ORDERS"),
                             ("?", "REVIEW_REQUIRED"), ("MANUAL_ORDER", "NO_GO")):
        rows.append({"symbol": "BTC-USDT", "order_intent": intent})
        for batch in (rows, rows[::-1]):
            result = gate.evaluate_crypto_input(batch, "2026-12-31")
            assert result["overall_decision"] == expected
            assert result["as_of"] == "2026-12-31T23:59:59.999999+00:00"


@pytest.mark.parametrize("bad", [None, False, 0, "", "  ", []])
def test_offline_checklist_requires_date_and_symbol(bad):
    with pytest.raises(ValueError, match="as_of"):
        gate.evaluate_crypto_input([{"symbol": "BTC-USDT"}], bad)
    with pytest.raises(ValueError, match="symbol"):
        gate.evaluate_crypto_input([{"symbol": bad}], "2026-12-01")
