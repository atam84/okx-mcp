"""Crypto pivots (okx-mcp adaptation): crypto friction counts as cost evidence, crypto
drafts pivot within crypto archetypes, and nothing is exported to the US-equity
candidate pipeline."""

from __future__ import annotations

import importlib.util
import inspect
import json
from pathlib import Path

import detect_stagnation as ds
import generate_pivots as gp
import pytest
import yaml
from helpers import make_eval, make_iteration

EVALUATOR = (
    Path(__file__).resolve().parents[3] / "backtest-expert" / "scripts" / "evaluate_backtest.py"
)

CRYPTO_DRAFT = {
    "id": "draft_perp_funding_fade",
    "market": "crypto",
    "hypothesis_type": "mean_reversion",
    "mechanism_tag": "behavior",
    "entry_family": "research_only",
    "regime": "Neutral",
    "exit": {"stop_loss_pct": 0.08, "take_profit_rr": 2.0, "time_stop_days": 3},
    "thesis": "Fade crowded perpetual funding extremes on OKX.",
}


@pytest.fixture(scope="module")
def evaluator():
    spec = importlib.util.spec_from_file_location("evaluate_backtest_for_pivots", EVALUATOR)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def crypto_eval(**changes) -> dict:
    data = make_eval(55, expectancy=0.5, profit_factor=1.8, **changes)
    data["market"] = "crypto-perp"
    data["crypto_friction"] = {
        "round_trip_cost_pct": 0.4,
        "stressed_expectancy": {"1.5x": -0.1, "2x": -0.3},
    }
    data["blocking_reasons"] = ["friction_sensitive"]
    return data


# --- Cost defeat from crypto friction ---------------------------------------------


def test_friction_sensitive_is_cost_defeat_even_above_the_thresholds():
    trigger = ds.detect_cost_defeat(crypto_eval())
    assert trigger["trigger"] == "cost_defeat" and trigger["severity"] == "high"
    assert trigger["evidence"]["stressed_expectancy_1_5x"] == -0.1
    assert "1.5x the modelled crypto friction" in trigger["message"]


def test_the_crypto_friction_model_counts_as_the_slippage_test():
    data = crypto_eval()
    data["blocking_reasons"] = []
    data.update(expectancy=0.2, profit_factor=1.2)
    assert data["inputs"]["slippage_tested"] is False
    trigger = ds.detect_cost_defeat(data)
    assert trigger["trigger"] == "cost_defeat" and trigger["severity"] == "medium"
    # A stock evaluation without a slippage test still does not fire.
    stock = make_eval(55, expectancy=0.2, profit_factor=1.2)
    assert ds.detect_cost_defeat(stock) is None


def two_iterations(eval_data: dict) -> list[dict]:
    # Stagnation triggers need at least two iterations.
    return [make_iteration(1, make_eval(50)), make_iteration(2, eval_data)]


def test_the_diagnosis_keeps_the_crypto_market():
    history = {"strategy_id": "fade", "iterations": two_iterations(crypto_eval())}
    diagnosis = ds.run_all_triggers(history)
    assert diagnosis["latest_eval_summary"]["market"] == "crypto-perp"
    assert "cost_defeat" in [t["trigger"] for t in diagnosis["triggers_fired"]]


# --- Crypto archetypes ------------------------------------------------------------


def test_a_crypto_draft_is_matched_in_the_crypto_catalog():
    assert gp.identify_current_archetype(CRYPTO_DRAFT) == "funding_extreme_fade"
    stock = {key: value for key, value in CRYPTO_DRAFT.items() if key != "market"}
    assert gp.identify_current_archetype(stock) in gp.ARCHETYPE_CATALOG


def test_crypto_catalog_is_consistent():
    for arch_id, arch in gp.CRYPTO_ARCHETYPE_CATALOG.items():
        assert arch["entry_family"] == "research_only", arch_id
        assert arch_id not in gp.ARCHETYPE_CATALOG
        for target in arch["compatible_pivots_from"]:
            assert target in gp.CRYPTO_ARCHETYPE_CATALOG, (arch_id, target)
        for trigger in ("cost_defeat", "tail_risk", "improvement_plateau", "overfitting_proxy"):
            assert (trigger, arch_id) in gp.CRYPTO_QUALITY_TABLE, (trigger, arch_id)
        text = json.dumps(arch).lower()
        for stock_only in ("sector", "earnings", "gap_up", "sp500"):
            assert stock_only not in text, (arch_id, stock_only)


def test_crypto_pivots_stay_crypto_and_research_only():
    triggers = [{"trigger": "cost_defeat"}, {"trigger": "improvement_plateau"}]
    source = gp.identify_current_archetype(CRYPTO_DRAFT)
    proposals = [
        *gp.generate_inversions(CRYPTO_DRAFT, triggers, source),
        *gp.generate_archetype_switches(CRYPTO_DRAFT, source, triggers),
        *gp.generate_objective_reframes(CRYPTO_DRAFT, triggers, source),
    ]
    assert proposals
    for draft in proposals:
        assert draft["pivot_metadata"]["target_archetype"] in gp.CRYPTO_ARCHETYPE_CATALOG
        assert draft["market"] == "crypto" and draft["export_ready_v1"] is False
        assert "max_sector_exposure" not in draft["risk"]
        assert draft["cost_model"] == gp.CRYPTO_COST_MODEL
        assert any(
            "residual-edge-analyzer" in c for c in draft["validation_plan"]["success_criteria"]
        )
        assert gp.build_export_ticket_if_eligible(draft) is None
    changes = {p["pivot_metadata"]["what_changed"]["signal"] for p in proposals}
    assert "Inversion: execution -> maker_entries_fewer_funding_periods" in changes


def test_a_crypto_draft_never_exports_even_an_exportable_family():
    draft = {**CRYPTO_DRAFT, "entry_family": "pivot_breakout", "id": "pivot_x"}
    assert gp.build_export_ticket_if_eligible(draft) is None
    stock = {key: value for key, value in draft.items() if key != "market"}
    assert gp.build_export_ticket_if_eligible(stock) is not None


@pytest.mark.parametrize(
    "requested, draft_market, evaluated, expected",
    [
        ("auto", None, "crypto-perp", "crypto"),
        ("auto", "crypto", None, "crypto"),
        ("auto", None, None, "stock"),
        ("stock", "crypto", "crypto-spot", "stock"),
        ("crypto", None, None, "crypto"),
    ],
)
def test_resolve_market(requested, draft_market, evaluated, expected):
    draft = {"market": draft_market} if draft_market else {}
    diagnosis = {"latest_eval_summary": {"market": evaluated}} if evaluated else {}
    assert gp.resolve_market(requested, draft, diagnosis) == expected


# --- End to end: backtest-expert crypto evaluation -> diagnosis -> pivots ----------


def test_a_crypto_scalper_eaten_by_costs_pivots_to_crypto_archetypes(evaluator, tmp_path, capsys):
    result = evaluator.evaluate(
        total_trades=500,
        win_rate=60,
        avg_win_pct=0.4,
        avg_loss_pct=0.35,
        max_drawdown_pct=18,
        years_tested=6,
        num_parameters=3,
        slippage_tested=False,
        market="crypto-perp",
        avg_holding_hours=2,
    )
    assert "friction_sensitive" in result["blocking_reasons"]
    eval_path = tmp_path / "eval.json"
    eval_path.write_text(json.dumps(result), encoding="utf-8")
    history_path = tmp_path / "history.json"
    ds.append_eval(eval_path, history_path, "perp_scalper", "baseline")
    ds.append_eval(eval_path, history_path, "perp_scalper", "tighter entry, same costs")
    diagnosis = ds.run_all_triggers(json.loads(history_path.read_text()))
    assert "cost_defeat" in [t["trigger"] for t in diagnosis["triggers_fired"]]

    diagnosis_path = tmp_path / "diagnosis.json"
    diagnosis_path.write_text(json.dumps(diagnosis), encoding="utf-8")
    # The draft does not say crypto: the evaluation does.
    draft = {key: value for key, value in CRYPTO_DRAFT.items() if key != "market"}
    draft_path = tmp_path / "draft.yaml"
    draft_path.write_text(yaml.safe_dump(draft), encoding="utf-8")
    out = tmp_path / "out"
    args = ["--diagnosis", str(diagnosis_path), "--strategy", str(draft_path)]
    assert gp.main([*args, "--output-dir", str(out)]) == 0

    manifest = json.loads(next(out.glob("pivot_manifest_*.json")).read_text())
    assert manifest["market"] == "crypto"
    assert manifest["exportable_count"] == 0 and manifest["research_only_count"] >= 1
    assert not list((out / "pivot_drafts" / "exportable").iterdir())
    for path in (out / "pivot_drafts" / "research_only").glob("*.yaml"):
        pivot = yaml.safe_load(path.read_text())
        assert pivot["pivot_metadata"]["target_archetype"] in gp.CRYPTO_ARCHETYPE_CATALOG
    report = next(out.glob("pivot_report_*.md")).read_text()
    assert "**Market**: crypto" in report and "| exportable |" not in report
    assert "exportable=0" in capsys.readouterr().out


def test_pivots_are_offline():
    for module in (ds, gp):
        source = inspect.getsource(module)
        for forbidden in ("urllib", "requests", "http.client", "socket", "place_order"):
            assert forbidden not in source, (module.__name__, forbidden)
