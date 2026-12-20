"""Crypto friction (okx-mcp adaptation): OKX fees, slippage and perpetual funding are
modelled, deducted from gross results and stress-tested at 1.5x and 2x."""

from __future__ import annotations

import inspect
import json

import pytest

SWING = dict(
    total_trades=150,
    win_rate=55,
    avg_win_pct=2.4,
    avg_loss_pct=1.6,
    max_drawdown_pct=18,
    years_tested=6,
    num_parameters=3,
    slippage_tested=False,
)


def ids(result: dict) -> set[str]:
    return {flag["id"] for flag in result["red_flags"]}


def test_a_perpetual_swing_strategy_survives_its_friction(evaluator_module):
    result = evaluator_module.evaluate(**SWING, market="crypto-perp", avg_holding_hours=36)
    friction = result["crypto_friction"]
    # 2 x (0.05 fee + 0.05 slippage) + 0.01%/8h x 36h = 0.2 + 0.045.
    assert (friction["trading_cost_pct"], friction["funding_cost_pct"]) == (0.2, 0.045)
    assert friction["round_trip_cost_pct"] == 0.245
    # Gross 0.55 x 2.4 - 0.45 x 1.6 = 0.60; net 0.355.
    assert result["expectancy"] == friction["net_expectancy"] == 0.355
    assert (friction["net_avg_win_pct"], friction["net_avg_loss_pct"]) == (2.155, 1.845)
    assert friction["stressed_expectancy"] == {"1.5x": 0.2325, "2x": 0.11}
    assert result["market"] == "crypto-perp"
    # The friction model is the slippage test.
    assert "no_slippage_test" not in result["blocking_reasons"]
    assert result["decision"] == "DEPLOY" and result["blocking_reasons"] == []
    # The inputs stay as the user gave them (gross).
    assert result["inputs"]["avg_win_pct"] == 2.4


def test_a_scalper_whose_gross_edge_is_eaten_by_costs_is_rejected(evaluator_module):
    result = evaluator_module.evaluate(
        **{
            **SWING,
            "total_trades": 500,
            "win_rate": 60,
            "avg_win_pct": 0.4,
            "avg_loss_pct": 0.35,
        },
        market="crypto-perp",
        avg_holding_hours=2,
    )
    # Gross +0.10% a trade, cost 0.2025%.
    assert result["expectancy"] == pytest.approx(-0.1025)
    assert result["decision"] == "REJECT" and result["verdict"] == "Abandon"
    assert result["blocking_reasons"] == ["negative_expectancy", "friction_sensitive"]


def test_net_results_are_only_stress_tested(evaluator_module):
    fragile = evaluator_module.evaluate(
        **{**SWING, "win_rate": 50, "avg_win_pct": 1.2, "avg_loss_pct": 1.0},
        market="crypto-perp",
        avg_holding_hours=36,
        costs_included=True,
    )
    # Net 0.10% a trade, but 0.10 - 0.5 x 0.245 < 0 at 1.5x friction.
    assert fragile["expectancy"] == pytest.approx(0.1)
    assert fragile["decision"] == "REJECT"
    assert fragile["blocking_reasons"] == ["friction_sensitive"]
    assert fragile["crypto_friction"]["net_avg_win_pct"] == 1.2  # nothing deducted

    thin = evaluator_module.evaluate(
        **{**SWING, "win_rate": 50, "avg_win_pct": 1.4, "avg_loss_pct": 1.0},
        market="crypto-perp",
        avg_holding_hours=36,
        costs_included=True,
    )
    # Net 0.20: +0.0775 at 1.5x, -0.045 at 2x: flagged, not blocked.
    assert "thin_friction_margin" in ids(thin)
    assert "friction_sensitive" not in thin["blocking_reasons"]
    assert thin["decision"] in {"DEPLOY", "REFINE"}


def test_break_even_after_costs_is_exactly_zero(evaluator_module):
    result = evaluator_module.evaluate(
        **{**SWING, "win_rate": 50, "avg_win_pct": 1.4, "avg_loss_pct": 1.0},
        market="crypto-perp",
        avg_holding_hours=0,
    )
    # Gross 0.2, cost 0.2: no float noise may turn it into a tiny edge.
    assert result["expectancy"] == 0.0
    assert "zero_expectancy" in result["blocking_reasons"]
    assert result["decision"] == "REJECT"


def test_spot_has_higher_fees_and_no_funding(evaluator_module):
    result = evaluator_module.evaluate(**SWING, market="crypto-spot")
    friction = result["crypto_friction"]
    assert friction["fee_pct_per_side"] == 0.10 and friction["funding_rate_8h_pct"] is None
    assert friction["round_trip_cost_pct"] == pytest.approx(0.30)
    assert friction["funding_cost_pct"] == 0.0
    with pytest.raises(ValueError, match="crypto-perp only"):
        evaluator_module.evaluate(**SWING, market="crypto-spot", funding_rate_8h_pct=0.01)


def test_funding_grows_with_the_holding_time(evaluator_module):
    def cost(hours, rate=None):
        return evaluator_module.crypto_friction(
            "crypto-perp", avg_holding_hours=hours, funding_rate_8h_pct=rate
        )["funding_cost_pct"]

    assert cost(4) == pytest.approx(0.005)
    assert cost(80) == pytest.approx(0.1)
    assert cost(80, rate=0.05) == pytest.approx(0.5)  # a crowded trade paying 0.05%/8h


def test_a_winner_smaller_than_the_cost_is_flagged(evaluator_module):
    result = evaluator_module.evaluate(
        **{**SWING, "win_rate": 70, "avg_win_pct": 0.2, "avg_loss_pct": 0.1},
        market="crypto-perp",
        avg_holding_hours=8,
    )
    assert "cost_exceeds_avg_win" in ids(result)
    assert result["crypto_friction"]["net_avg_win_pct"] == 0.0
    assert result["decision"] == "REJECT"


@pytest.mark.parametrize(
    "options, message",
    [
        ({"market": "crypto-perp"}, "avg_holding_hours is required"),
        ({"market": "crypto-perp", "avg_holding_hours": -1}, "avg_holding_hours must be between"),
        ({"market": "crypto-spot", "fee_pct": -0.1}, "fee_pct must be between"),
        ({"market": "crypto-spot", "fee_pct": float("nan")}, "fee_pct must be a finite number"),
        ({"market": "crypto-spot", "slippage_pct": True}, "slippage_pct must be a finite number"),
        (
            {"market": "crypto-perp", "avg_holding_hours": 8, "funding_rate_8h_pct": 2},
            "funding_rate_8h_pct must be between",
        ),
        ({"market": "forex"}, "market must be one of"),
        ({"fee_pct": 0.05}, "need a crypto market"),
        ({"costs_included": True}, "need a crypto market"),
    ],
)
def test_invalid_crypto_options_are_unevaluable(evaluator_module, options, message):
    with pytest.raises(ValueError, match=message):
        evaluator_module.evaluate(**SWING, **options)


def test_stock_evaluations_are_unchanged(evaluator_module):
    result = evaluator_module.evaluate(**{**SWING, "slippage_tested": True})
    assert "market" not in result and "crypto_friction" not in result
    assert result["expectancy"] == pytest.approx(0.6)
    untested = evaluator_module.evaluate(**SWING)
    assert "no_slippage_test" in untested["blocking_reasons"]


def test_cli_reports_the_friction(evaluator_module, tmp_path, capsys):
    args = [
        "--total-trades",
        "150",
        "--win-rate",
        "55",
        "--avg-win-pct",
        "2.4",
        "--avg-loss-pct",
        "1.6",
        "--max-drawdown-pct",
        "18",
        "--years-tested",
        "6",
        "--num-parameters",
        "3",
        "--market",
        "crypto-perp",
        "--avg-holding-hours",
        "36",
        "--output-dir",
        str(tmp_path),
    ]
    assert evaluator_module.main(args) == 0
    data = json.loads(next(tmp_path.glob("backtest_eval_*.json")).read_text())
    assert data["decision"] == "DEPLOY" and data["crypto_friction"]["net_expectancy"] == 0.355
    report = next(tmp_path.glob("backtest_eval_*.md")).read_text()
    assert "## Crypto Friction (crypto-perp)" in report
    assert "0.245% (fees and slippage 0.200%, funding 0.045% over 36h at 0.01%/8h)" in report
    assert "0.233% at 1.5x friction, 0.110% at 2x" in report

    bad = tmp_path / "bad"
    assert evaluator_module.main([*args[:-2], "--fee-pct", "5", "--output-dir", str(bad)]) == 1
    assert "NOT_EVALUABLE" in capsys.readouterr().err
    assert not bad.exists()


def test_the_evaluator_is_offline(evaluator_module):
    source = inspect.getsource(evaluator_module)
    for forbidden in ("urllib", "requests", "http.client", "socket", "api/v5"):
        assert forbidden not in source, forbidden


def test_costs_above_all_winners_use_unclamped_expectancy_in_flags(evaluator_module):
    for rate, expected in ((100, "-0.100"), (50, "-0.250")):
        r = evaluator_module.evaluate(
            **{**SWING, "win_rate": rate, "avg_win_pct": 0.2, "avg_loss_pct": 0.1},
            market="crypto-spot",
        )
        flag = next(f for f in r["red_flags"] if f["id"] == "negative_expectancy")
        assert expected + "%" in flag["message"]
        assert r["expectancy"] == float(expected)
        assert "negative_expectancy" in r["blocking_reasons"]


def test_scores_compare_unrounded_net_components(evaluator_module):
    # Before costs: expectancy 0.5%, profit factor 2. Even tiny costs cross both tiers.
    for fee, scores in [(0, [10, 16]), (1e-17, [9, 15])]:
        r = evaluator_module.evaluate(
            **{**SWING, "win_rate": 50, "avg_win_pct": 2, "avg_loss_pct": 1},
            market="crypto-spot", fee_pct=fee, slippage_pct=0,
        )
        assert [row["score"] for row in r["dimensions"][1:3]] == scores


def test_integer_friction_grid(evaluator_module):
    # Units are 1/10000 of a percentage point. The cost is 0.2% plus 0.02% per 8h.
    for hours in (0, 4, 8, 36):
        cost = 2000 + 25 * hours
        for included in (False, True):
            for edge in (-1, 0, 1):
                gross = 3 * cost // 2 + edge
                net = gross - cost
                win = 10000 + 2 * gross - (cost if included else 0)
                loss = 10000 + (cost if included else 0)
                r = evaluator_module.evaluate(
                    **{**SWING, "win_rate": 50, "avg_win_pct": win / 10000,
                       "avg_loss_pct": loss / 10000}, market="crypto-perp",
                    avg_holding_hours=hours, funding_rate_8h_pct=0.02, costs_included=included,
                )
                assert r["expectancy"] == net / 10000
                assert r["crypto_friction"]["stressed_expectancy"]["1.5x"] == edge / 10000
                assert ("friction_sensitive" in r["blocking_reasons"]) == (edge <= 0)
