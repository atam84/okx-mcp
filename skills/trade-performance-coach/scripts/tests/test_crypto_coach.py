"""Crypto review (okx-mcp adaptation): direction, crypto regime zones, the pre-trade
gate and circuit-breaker decisions, and perpetual-swap leverage and liquidation."""

from __future__ import annotations

import copy
import inspect
import json
import sys
from pathlib import Path

import pytest

SCRIPT_DIR = Path(__file__).resolve().parents[1]
FIXTURES = Path(__file__).resolve().parent / "fixtures"
sys.path.insert(0, str(SCRIPT_DIR))

import review_trade_performance as rpc  # noqa: E402


def perp_short(**changes) -> dict:
    """A clean perpetual short: BTC-USDT-SWAP sold at 78000 with a stop at 80000, 5x,
    liquidation estimated at 92673 (crypto position sizer), placed on a GO."""
    record = json.loads((FIXTURES / "single_trade_clean_loss.json").read_text(encoding="utf-8"))
    record.update(trade_id="perp_short_btc_001", ticker="BTC-USDT-SWAP", direction="SHORT")
    record["planned"].update(
        entry=78000.0,
        stop=80000.0,
        target=72000.0,
        market_regime="RISK_OFF",
        pre_trade_gate="GO",
        circuit_breaker="TRADING_ALLOWED",
    )
    record["actual"].update(entry=78000.0, exit=80000.0, leverage=5, liquidation_price=92673.26)
    record["risk_plan"]["max_leverage"] = 10
    for path, value in changes.items():
        section, _, key = path.rpartition(".")
        target = record[section] if section else record
        if value is None:
            target.pop(key, None)
        else:
            target[key] = value
    return record


def review(record: dict) -> dict:
    return rpc.build_review(copy.deepcopy(record), ["fixture"])


def by(items: list[dict], key: str) -> dict:
    return {item[key]: item for item in items}


def notes(report: dict, topic: str) -> list[dict]:
    return [n for n in report["risk_manager_notes"] if n["topic"] == topic]


def test_clean_perpetual_short_in_a_risk_off_regime_is_ok():
    report = review(perp_short())
    assert report["overall_verdict"] == "OK"
    assert report["summary"]["direction"] == "SHORT"
    rules = by(report["process_adherence_findings"], "rule")
    # RISK_OFF describes a falling market: it does not argue against a short.
    assert "market_regime_gate" not in rules
    assert rules["pre_trade_gate"]["status"] == "met"
    assert rules["circuit_breaker"]["status"] == "met"
    assert [n["severity"] for n in notes(report, "leverage")] == ["info", "info"]
    assert {t["tag"] for t in report["behavioral_pattern_tags"]} == {"no_pattern_detected"}
    assert report["scores"]["risk_score"] == 100


def test_a_long_in_a_risk_off_regime_misses_the_regime_gate():
    report = review(
        perp_short(
            direction="LONG", **{"planned.stop": 76000.0, "actual.liquidation_price": 62000.0}
        )
    )
    finding = by(report["process_adherence_findings"], "rule")["market_regime_gate"]
    assert finding["severity"] == "critical" and "risk_off" in finding["evidence"]
    assert report["overall_verdict"] == "RULE_VIOLATION"
    for zone in ("RISK_ON", "NEUTRAL", "UNKNOWN"):
        rules = by(
            review(
                perp_short(
                    direction="LONG",
                    **{"planned.market_regime": zone, "actual.liquidation_price": None},
                )
            )["process_adherence_findings"],
            "rule",
        )
        assert "market_regime_gate" not in rules, zone


def test_exposure_instructions_still_bind_shorts():
    report = review(perp_short(**{"planned.market_regime": "cash_priority"}))
    assert by(report["process_adherence_findings"], "rule")["market_regime_gate"]["severity"] == (
        "critical"
    )


@pytest.mark.parametrize(
    "gate, severity, verdict",
    [
        ("NO_GO", "critical", "RULE_VIOLATION"),
        ("no_actionable_orders", "critical", "RULE_VIOLATION"),
        ("REVIEW_REQUIRED", "warning", "REVIEW_REQUIRED"),
    ],
)
def test_an_order_without_a_go_is_flagged(gate, severity, verdict):
    record = perp_short(**{"planned.pre_trade_gate": gate, "postmortem.root_cause": None})
    report = review(record)
    finding = by(report["process_adherence_findings"], "rule")["pre_trade_gate"]
    assert finding["status"] == "missed" and finding["severity"] == severity
    assert report["overall_verdict"] == verdict
    assert any(
        "GO from pre-trade-discipline-gate" in r["rule"]
        for r in report["next_session_operating_rules"]
    )
    if severity == "critical":
        assert report["summary"]["primary_root_cause"] == "rule_violation"


@pytest.mark.parametrize("breaker", ["COOLDOWN", "HALTED"])
def test_an_entry_while_the_breaker_blocks_trading_is_critical(breaker):
    report = review(perp_short(**{"planned.circuit_breaker": breaker}))
    finding = by(report["process_adherence_findings"], "rule")["circuit_breaker"]
    assert finding["severity"] == "critical" and breaker in finding["evidence"]
    assert report["overall_verdict"] == "RULE_VIOLATION"


def test_liquidation_before_the_stop_is_overleverage():
    # 30x short from 78000: isolated liquidation 78000 * (1 + 1/30) / 1.01 = 79801.98,
    # below the 80000 stop.
    report = review(
        perp_short(
            **{
                "actual.leverage": 30,
                "risk_plan.max_leverage": 50,
                "actual.liquidation_price": 79801.98,
            }
        )
    )
    severities = [n["severity"] for n in notes(report, "leverage")]
    assert severities == ["info", "critical"]
    assert "could not limit the loss" in notes(report, "leverage")[1]["finding"]
    tags = by(report["behavioral_pattern_tags"], "tag")
    assert tags["overleverage"]["confidence"] == "high"
    assert any("crypto position sizer" in r["rule"] for r in report["next_session_operating_rules"])
    assert "risk_sizing" in report["summary"]["secondary_root_causes"]

    # Same check for a long: liquidation at or above the stop.
    long = review(
        perp_short(
            direction="LONG",
            **{
                "planned.market_regime": "NEUTRAL",
                "planned.stop": 76000.0,
                "actual.liquidation_price": 76000.0,
            },
        )
    )
    assert notes(long, "leverage")[-1]["severity"] == "critical"
    # An adjusted stop in actual.stop takes precedence over the planned one.
    moved = review(perp_short(**{"actual.stop": 79000.0, "actual.liquidation_price": 79500.0}))
    assert notes(moved, "leverage")[-1]["severity"] == "info"


def test_leverage_above_the_plan_is_critical():
    report = review(perp_short(**{"actual.leverage": 20}))
    note = notes(report, "leverage")[0]
    assert note["severity"] == "critical" and "max_leverage=10" in note["evidence"]
    assert report["overall_verdict"] == "RULE_VIOLATION"


def test_a_perpetual_without_a_direction_cannot_be_checked():
    report = review(perp_short(direction=None))
    assert report["summary"]["direction"] == "unknown"
    assert notes(report, "leverage")[-1]["severity"] == "warning"
    assert report["overall_verdict"] == "REVIEW_REQUIRED"


@pytest.mark.parametrize(
    "reflection, tag",
    [
        ("I aped in when it started pumping.", "fomo_entry"),
        ("Got rekt on the last one and wanted it back.", "revenge_trade"),
        ("Went 50x on this one.", "overleverage"),
        ("All-in on the breakout.", "overleverage"),
    ],
)
def test_crypto_journal_language(reflection, tag):
    report = review(perp_short(**{"journal.reflection": reflection}))
    assert tag in {t["tag"] for t in report["behavioral_pattern_tags"]}


def test_plain_text_does_not_trip_the_crypto_patterns():
    report = review(perp_short(**{"journal.reflection": "Took 5 trades, 2x the usual patience."}))
    assert {t["tag"] for t in report["behavioral_pattern_tags"]} == {"no_pattern_detected"}


@pytest.mark.parametrize(
    "changes, message",
    [
        ({"direction": "sideways"}, "direction must be LONG or SHORT"),
        ({"planned.direction": 1}, "planned.direction must be LONG or SHORT"),
        ({"planned.pre_trade_gate": "MAYBE"}, "planned.pre_trade_gate must be one of"),
        ({"planned.circuit_breaker": "OPEN"}, "planned.circuit_breaker must be one of"),
        ({"actual.leverage": 0.5}, "actual.leverage must be at least 1"),
        ({"risk_plan.max_leverage": True}, "risk_plan.max_leverage must be"),
        ({"actual.liquidation_price": -1}, "actual.liquidation_price must be"),
    ],
)
def test_unreadable_crypto_evidence_is_rejected(changes, message):
    with pytest.raises(ValueError, match=message):
        review(perp_short(**changes))


def test_stock_records_are_unchanged():
    report = review(json.loads((FIXTURES / "single_trade_clean_loss.json").read_text()))
    assert "direction" not in report["summary"]
    rules = {f["rule"] for f in report["process_adherence_findings"]}
    assert not rules & {"pre_trade_gate", "circuit_breaker"}
    assert not notes(report, "leverage")


def test_crypto_reports_validate_against_the_schema():
    jsonschema = pytest.importorskip("jsonschema")
    schema = json.loads(
        (SCRIPT_DIR.parent / "assets" / "performance_coach_report.schema.json").read_text()
    )
    for record in (
        perp_short(),
        perp_short(**{"actual.liquidation_price": 79500.0, "planned.pre_trade_gate": "NO_GO"}),
        perp_short(**{"journal.reflection": "100x"}),
    ):
        jsonschema.Draft7Validator(schema).validate(review(record))


def test_cli_rejects_bad_crypto_input_and_renders_direction(tmp_path, capsys):
    good = tmp_path / "trade.json"
    good.write_text(json.dumps(perp_short()), encoding="utf-8")
    out = tmp_path / "out"
    assert rpc.main(["--input", str(good), "--output-dir", str(out), "--markdown"]) == 0
    md = (out / "trade_performance_coach_perp_short_btc_001.md").read_text(encoding="utf-8")
    assert "**Direction:** `SHORT`" in md and "`pre_trade_gate` — met" in md

    bad = tmp_path / "bad.json"
    bad.write_text(json.dumps(perp_short(**{"planned.pre_trade_gate": "YES"})), encoding="utf-8")
    assert rpc.main(["--input", str(bad), "--output-dir", str(tmp_path / "bad_out")]) == 2
    assert not (tmp_path / "bad_out").exists()
    capsys.readouterr()


def test_the_coach_is_offline_and_places_no_order():
    source = inspect.getsource(rpc)
    for forbidden in (
        "urllib",
        "requests",
        "http.client",
        "socket",
        "subprocess",
        "api/v5",
        "place_order",
    ):
        assert forbidden not in source, forbidden


def test_thresholds_in_ten_thousandths_of_r():
    for risk in (900, 901, 1124, 1125, 1126):
        for heat in (899, 900, 901, 1000, 1001):
            r = rpc.evaluate_crypto_input(perp_short(**{
                "risk_plan.max_risk_per_trade_r": 0.09, "actual.risk_r": risk / 10000,
                "risk_plan.max_portfolio_heat_r": 0.1, "actual.portfolio_heat_r": heat / 10000,
            }))
            penalties = [30 if risk > 1125 else 15 if risk > 900 else 0,
                         30 if heat > 1000 else 15 if heat > 900 else 0]
            assert r["scores"]["risk_score"] == 100 - sum(penalties)
            assert r["overall_verdict"] == (
                "COOL_DOWN" if penalties.count(30) == 2 else
                "RULE_VIOLATION" if 30 in penalties else
                "REVIEW_REQUIRED" if 15 in penalties else "OK"
            )


@pytest.mark.parametrize("field,bad", [
    ("trade_id", " "), ("actual.stop", "n/a"), ("planned.stop", False),
    ("planned.thesis_recorded_before_entry", "false"), ("actual.direction", "LONG"),
    ("risk_plan", []), ("actual.leverage", "0.99999999999999999"),
])
def test_mcp_ambiguous_evidence_rejected(field, bad):
    with pytest.raises(ValueError):
        rpc.evaluate_crypto_input(perp_short(**{field: bad}))


def test_mcp_decimal_stop_boundary():
    for value, expected in [("80000.0000000000001", "OK"), ("80000", "RULE_VIOLATION")]:
        r = rpc.evaluate_crypto_input(perp_short(**{"actual.liquidation_price": value}))
        assert r["overall_verdict"] == expected
