#!/usr/bin/env python3
"""Evaluate backtest quality using a 5-dimension scoring framework.

Dimensions (each 20 points, total 100):
  1. Sample Size   — total trades
  2. Expectancy    — win rate * avg win vs loss rate * avg loss
  3. Risk Mgmt     — max drawdown and profit factor
  4. Robustness    — years tested and parameter count
  5. Exec Realism  — slippage/friction tested flag

Based on methodology from strategies/backtest-expert/references/methodology.md
and red-flag checklist from strategies/backtest-expert/references/failed_tests.md.

Crypto (okx-mcp adaptation): with --market crypto-spot or crypto-perp the evaluator
models the friction itself (OKX fees and slippage on both sides, plus funding on a
perpetual held across funding times), deducts it from gross results, and stress-tests
the edge at 1.5x and 2x that friction, the range the methodology asks for. An edge that
does not survive 1.5x friction is rejected (friction_sensitive).
"""

from __future__ import annotations

import argparse
import json
import math
import sys
from datetime import datetime
from decimal import Decimal, localcontext
from pathlib import Path

# ---------------------------------------------------------------------------
# Crypto friction (okx-mcp)
# ---------------------------------------------------------------------------

MARKETS = ("stock", "crypto-spot", "crypto-perp")
CRYPTO_MARKETS = ("crypto-spot", "crypto-perp")
# OKX regular-tier taker fees per side, as in position-sizer's crypto sizer.
DEFAULT_FEE_PCT = {"crypto-spot": 0.10, "crypto-perp": 0.05}
# Per side, for BTC/ETH at modest size; altcoins and size need more.
DEFAULT_SLIPPAGE_PCT = 0.05
# OKX's base funding rate per 8 hours. Counted as paid on every position: a backtest
# that books funding received relies on the crowd staying on the other side.
DEFAULT_FUNDING_RATE_8H_PCT = 0.01
FUNDING_PERIOD_HOURS = 8
# The methodology stresses slippage at 1.5 to 2x: an edge that dies at 1.5x is rejected,
# one that dies at 2x is flagged.
FRICTION_STRESS_GATE = Decimal("1.5")
FRICTION_STRESS_FLAG = Decimal("2")


def _finite_number(name: str, value: object, low: float, high: float) -> float:
    try:
        finite = math.isfinite(value)  # type: ignore[arg-type]
    except (TypeError, OverflowError):
        finite = False
    if isinstance(value, bool) or not isinstance(value, (int, float)) or not finite:
        raise ValueError(f"{name} must be a finite number")
    if not (low <= value <= high):
        raise ValueError(f"{name} must be between {low:g} and {high:g}")
    return float(value)


def crypto_friction(
    market: str,
    fee_pct: float | None = None,
    slippage_pct: float | None = None,
    funding_rate_8h_pct: float | None = None,
    avg_holding_hours: float | None = None,
    costs_included: bool = False,
) -> dict:
    """Cost of one round trip, in percent of the position's notional.

    trading = 2 x (fee + slippage), one entry and one exit
    funding = funding rate per 8h x holding hours / 8 (perpetual swaps only)

    OKX settles funding every 8 hours on most perpetuals and every 4 hours on some;
    a rate normalised to 8 hours covers both.
    """
    if market not in CRYPTO_MARKETS:
        raise ValueError(f"market must be one of {', '.join(CRYPTO_MARKETS)} for crypto friction")
    if not isinstance(costs_included, bool):
        raise ValueError("costs_included must be boolean")
    perp = market == "crypto-perp"
    fee = _finite_number("fee_pct", DEFAULT_FEE_PCT[market] if fee_pct is None else fee_pct, 0, 1)
    slippage = _finite_number(
        "slippage_pct", DEFAULT_SLIPPAGE_PCT if slippage_pct is None else slippage_pct, 0, 5
    )
    if perp:
        if avg_holding_hours is None:
            raise ValueError(
                "avg_holding_hours is required for crypto-perp: funding is paid while the "
                "position is held"
            )
        hours = _finite_number("avg_holding_hours", avg_holding_hours, 0, 100_000)
        funding_rate = _finite_number(
            "funding_rate_8h_pct",
            DEFAULT_FUNDING_RATE_8H_PCT if funding_rate_8h_pct is None else funding_rate_8h_pct,
            0,
            1,
        )
    else:
        if funding_rate_8h_pct is not None:
            raise ValueError("funding_rate_8h_pct applies to crypto-perp only")
        hours = (
            None
            if avg_holding_hours is None
            else _finite_number("avg_holding_hours", avg_holding_hours, 0, 100_000)
        )
        funding_rate = None

    with localcontext() as ctx:
        ctx.prec = 100
        trading = 2 * (_exact(fee) + _exact(slippage))
        funding = (
            _exact(funding_rate) * _exact(hours) / FUNDING_PERIOD_HOURS if perp else Decimal(0)
        )
        cost = trading + funding
    return {
        "market": market,
        "fee_pct_per_side": fee,
        "slippage_pct_per_side": slippage,
        "funding_rate_8h_pct": funding_rate,
        "avg_holding_hours": hours,
        "trading_cost_pct": float(trading),
        "funding_cost_pct": float(funding),
        "round_trip_cost_pct": float(cost),
        "costs_included": costs_included,
        "_cost": cost,
    }


# ---------------------------------------------------------------------------
# Scoring functions (each returns 0-20)
# ---------------------------------------------------------------------------


def score_sample_size(total_trades: int) -> int:
    """Score based on number of trades.

    <30  -> 0
    30   -> 8
    100  -> 15
    200+ -> 20
    """
    if total_trades < 30:
        return 0
    if total_trades < 100:
        # Linear interpolation 8..14 for 30..99
        return 8 + int((total_trades - 30) / 70 * 7)
    if total_trades < 200:
        return 15 + int((total_trades - 100) / 100 * 5)
    return 20


# Float noise (e.g. expectancy 2.2e-16 for 40/3/2, profit factor 1.0000000000000002)
# must not turn a break-even strategy into a passing one, and cancellation error grows
# with input magnitude (30/3.5e9/1.5e9 gives 1.2e-07; 10.1/8.99e16/1.01e16 gives -2.0
# instead of +0.222). No fixed tolerance is safe, so expectancy and profit factor are
# computed exactly in decimal from the inputs as the user wrote them, then rounded once.
# Sign, thresholds and reported values therefore all agree.
def _exact(value: float | Decimal) -> Decimal:
    return value if isinstance(value, Decimal) else Decimal(repr(float(value)))


def _exact_components(
    win_rate: float, avg_win_pct: float, avg_loss_pct: float
) -> tuple[Decimal, Decimal]:
    """Exact (win_rate * avg_win, (100 - win_rate) * avg_loss), both scaled by 100."""
    wr = _exact(win_rate)
    with localcontext() as ctx:
        ctx.prec = 100
        return wr * _exact(avg_win_pct), (Decimal(100) - wr) * _exact(avg_loss_pct)


def expectancy_sign(win_rate: float, avg_win_pct: float, avg_loss_pct: float) -> int:
    """Exact sign (-1, 0, 1) of win_rate * avg_win - (100 - win_rate) * avg_loss."""
    profit, loss = _exact_components(win_rate, avg_win_pct, avg_loss_pct)
    return (profit > loss) - (profit < loss)


def calc_profit_factor(win_rate: float, avg_win_pct: float, avg_loss_pct: float) -> float:
    """Calculate profit factor: (win_rate * avg_win) / (loss_rate * avg_loss).

    Returns infinity for positive gross profit with no losses (or a ratio beyond
    float range), or zero for 0/0.
    """
    profit, loss = _exact_components(win_rate, avg_win_pct, avg_loss_pct)
    if loss == 0:
        return float("inf") if profit > 0 else 0.0
    with localcontext() as ctx:
        ctx.prec = 100
        return float(profit / loss)


def calc_expectancy(win_rate: float, avg_win_pct: float, avg_loss_pct: float) -> float:
    """Calculate expectancy per trade in percent.

    E = win_rate * avg_win - loss_rate * avg_loss
    """
    profit, loss = _exact_components(win_rate, avg_win_pct, avg_loss_pct)
    with localcontext() as ctx:
        ctx.prec = 100
        return float((profit - loss) / 100)


def score_expectancy(win_rate: float, avg_win_pct: float, avg_loss_pct: float) -> int:
    """Score based on expectancy value.

    <=0       -> 0
    0..0.5    -> 5..10  (linear)
    0.5..1.5  -> 10..18 (linear)
    >=1.5     -> 20
    """
    profit, loss = _exact_components(win_rate, avg_win_pct, avg_loss_pct)
    with localcontext() as ctx:
        ctx.prec = 100
        scaled = profit - loss  # expectancy in hundredths of a percentage point
        if scaled <= 0:
            return 0
        if scaled < 50:
            return 5 + int(scaled / 10)
        if scaled < 150:
            return 10 + int((scaled - 50) * 8 / 100)
        return 20


def score_risk_management(
    max_drawdown_pct: float,
    win_rate: float,
    avg_win_pct: float,
    avg_loss_pct: float,
) -> int:
    """Score based on max drawdown and profit factor.

    Drawdown component (0-12):
      <20%  -> 12
      20-50% -> linear 12..0
      >50%  -> 0

    Profit factor component (0-8):
      <1.0  -> 0
      1.0-3.0 -> linear 0..8
      3.0+  -> 8
    """
    # Drawdown component (0-12)
    # 50%+ drawdown is catastrophic — override total to 0
    if max_drawdown_pct >= 50:
        return 0
    if max_drawdown_pct < 20:
        dd_score = 12
    else:
        dd_score = int(12 * (50 - max_drawdown_pct) / 30)

    # Profit factor component (0-8)
    # Continuous: PF 1.0→3.0 maps linearly to 0→8, capped at 8 for PF≥3.0
    # PF > 1 exactly when expectancy > 0, so the break-even edge uses the exact sign.
    profit, loss = _exact_components(win_rate, avg_win_pct, avg_loss_pct)
    with localcontext() as ctx:
        ctx.prec = 100
        if profit <= loss:
            pf_score = 0
        elif profit >= 3 * loss:
            pf_score = 8
        else:
            pf_score = int((profit - loss) * 4 / loss)

    total = dd_score + pf_score
    return min(20, total)


def score_robustness(years_tested: int, num_parameters: int) -> int:
    """Score based on test duration and parameter count.

    Years component (0-15):
      <5   -> 0
      5-9  -> linear 5..14
      10+  -> 15

    Parameter component (0-5):
      <=4  -> 5
      5-6  -> 3
      7    -> 1
      8+   -> 0
    """
    # Years component (0-15)
    if years_tested < 5:
        years_score = 0
    elif years_tested >= 10:
        years_score = 15
    else:
        years_score = 5 + int((years_tested - 5) / 5 * 10)

    # Parameter component (0-5)
    if num_parameters <= 4:
        param_score = 5
    elif num_parameters <= 6:
        param_score = 3
    elif num_parameters == 7:
        param_score = 1
    else:
        param_score = 0

    return min(20, years_score + param_score)


def score_execution_realism(slippage_tested: bool) -> int:
    """Score based on whether slippage/friction was tested.

    Tested   -> 20
    Untested -> 0
    """
    return 20 if slippage_tested else 0


# ---------------------------------------------------------------------------
# Verdict
# ---------------------------------------------------------------------------


def get_verdict(total_score: int) -> str:
    """Map total score to Deploy / Refine / Abandon."""
    if total_score >= 70:
        return "Deploy"
    if total_score >= 40:
        return "Refine"
    return "Abandon"


# ---------------------------------------------------------------------------
# Red flags
# ---------------------------------------------------------------------------


def detect_red_flags(
    total_trades: int,
    win_rate: float,
    avg_win_pct: float,
    avg_loss_pct: float,
    max_drawdown_pct: float,
    years_tested: int,
    num_parameters: int,
    slippage_tested: bool,
    *,
    net_expectancy: Decimal | None = None,
) -> list[dict]:
    """Detect red flags based on methodology checklist."""
    flags: list[dict] = []

    if total_trades < 30:
        flags.append(
            {
                "id": "small_sample",
                "severity": "high",
                "message": f"Only {total_trades} trades — minimum 30 required for statistical confidence.",
            }
        )

    if not slippage_tested:
        flags.append(
            {
                "id": "no_slippage_test",
                "severity": "high",
                "message": "Slippage/friction not tested — results may not survive real-world execution.",
            }
        )

    if max_drawdown_pct >= 50:
        flags.append(
            {
                "id": "excessive_drawdown",
                "severity": "high",
                "message": f"Max drawdown {max_drawdown_pct}% meets or exceeds the 50% hard ceiling — catastrophic risk.",
            }
        )

    if num_parameters >= 7:
        flags.append(
            {
                "id": "over_optimized",
                "severity": "medium",
                "message": f"{num_parameters} parameters suggests over-optimization / curve-fitting risk.",
            }
        )

    if years_tested < 5:
        flags.append(
            {
                "id": "short_test_period",
                "severity": "medium",
                "message": f"Only {years_tested} years tested — may miss regime changes (minimum 5 recommended).",
            }
        )

    if net_expectancy is None:
        exp = calc_expectancy(win_rate, avg_win_pct, avg_loss_pct)
        negative = expectancy_sign(win_rate, avg_win_pct, avg_loss_pct) < 0
    else:
        # A reported average winner is floored at zero, but its costs are still paid.
        exp = float(net_expectancy)
        negative = net_expectancy < 0
    if negative:
        flags.append(
            {
                "id": "negative_expectancy",
                "severity": "high",
                "message": f"Negative expectancy ({exp:.3f}%) — strategy loses money on average.",
            }
        )

    if win_rate > 90 and max_drawdown_pct < 5:
        flags.append(
            {
                "id": "too_good",
                "severity": "medium",
                "message": "Results look too good — audit for look-ahead bias or data issues.",
            }
        )

    return flags


# ---------------------------------------------------------------------------
# Main evaluation
# ---------------------------------------------------------------------------


def validate_inputs(
    total_trades: int,
    win_rate: float,
    avg_win_pct: float,
    avg_loss_pct: float,
    max_drawdown_pct: float,
    years_tested: int,
    num_parameters: int,
    slippage_tested: bool,
    max_acceptable_drawdown_pct: float,
) -> None:
    """Validate evaluation inputs at system boundary. Raises ValueError."""
    for name, value in (
        ("total_trades", total_trades),
        ("years_tested", years_tested),
        ("num_parameters", num_parameters),
    ):
        if isinstance(value, bool) or not isinstance(value, int):
            raise ValueError(f"{name} must be an integer")
    for name, value in (
        ("win_rate", win_rate),
        ("avg_win_pct", avg_win_pct),
        ("avg_loss_pct", avg_loss_pct),
        ("max_drawdown_pct", max_drawdown_pct),
        ("max_acceptable_drawdown_pct", max_acceptable_drawdown_pct),
    ):
        try:
            finite = math.isfinite(value)
        except (TypeError, OverflowError):
            finite = False
        if isinstance(value, bool) or not isinstance(value, (int, float)) or not finite:
            raise ValueError(f"{name} must be a finite number")
    if not isinstance(slippage_tested, bool):
        raise ValueError("slippage_tested must be boolean")
    if total_trades < 0:
        raise ValueError("total_trades must be >= 0")
    if not (0 <= win_rate <= 100):
        raise ValueError("win_rate must be between 0 and 100")
    if avg_win_pct < 0:
        raise ValueError("avg_win_pct must be >= 0")
    if avg_loss_pct < 0:
        raise ValueError("avg_loss_pct must be >= 0")
    if not (0 <= max_drawdown_pct <= 100):
        raise ValueError("max_drawdown_pct must be between 0 and 100")
    if not (0 <= max_acceptable_drawdown_pct <= 100):
        raise ValueError("max_acceptable_drawdown_pct must be between 0 and 100")
    if years_tested < 0:
        raise ValueError("years_tested must be >= 0")
    if num_parameters < 0:
        raise ValueError("num_parameters must be >= 0")
    win_fraction = win_rate / 100.0
    loss_fraction = 1.0 - win_fraction
    if win_rate > 0 and avg_win_pct > 0 and win_fraction * avg_win_pct == 0:
        raise ValueError("win_rate and avg_win_pct produce an unrepresentable gross profit")
    if win_rate < 100 and avg_loss_pct > 0 and loss_fraction * avg_loss_pct == 0:
        raise ValueError("avg_loss_pct produces an unrepresentable gross loss")


def evaluate(
    total_trades: int,
    win_rate: float,
    avg_win_pct: float,
    avg_loss_pct: float,
    max_drawdown_pct: float,
    years_tested: int,
    num_parameters: int,
    slippage_tested: bool,
    max_acceptable_drawdown_pct: float = 50,
    *,
    market: str = "stock",
    fee_pct: float | None = None,
    slippage_pct: float | None = None,
    funding_rate_8h_pct: float | None = None,
    avg_holding_hours: float | None = None,
    costs_included: bool = False,
) -> dict:
    """Run full 5-dimension evaluation and return structured result.

    With a crypto ``market`` the win/loss averages are gross of costs unless
    ``costs_included``; the modelled round-trip cost is then taken off each trade
    (winners shrink, losers grow by it), which leaves the expectancy exactly
    ``gross - cost``. The friction model counts as the slippage test.
    """
    validate_inputs(
        total_trades,
        win_rate,
        avg_win_pct,
        avg_loss_pct,
        max_drawdown_pct,
        years_tested,
        num_parameters,
        slippage_tested,
        max_acceptable_drawdown_pct,
    )
    friction = None
    if market == "stock":
        crypto_options = (fee_pct, slippage_pct, funding_rate_8h_pct, avg_holding_hours)
        if any(option is not None for option in crypto_options) or costs_included:
            raise ValueError(
                "fee, slippage, funding, holding-time and costs-included options need "
                "a crypto market (crypto-spot or crypto-perp)"
            )
    elif market in CRYPTO_MARKETS:
        friction = crypto_friction(
            market, fee_pct, slippage_pct, funding_rate_8h_pct, avg_holding_hours, costs_included
        )
    else:
        raise ValueError(f"market must be one of {', '.join(MARKETS)}")

    # Results the scores are computed on: net of the modelled costs for crypto.
    user_avg_win_pct, user_avg_loss_pct = avg_win_pct, avg_loss_pct
    net_expectancy_exact = None
    if friction is not None:
        cost = friction["_cost"]
        profit, loss = _exact_components(win_rate, avg_win_pct, avg_loss_pct)
        with localcontext() as ctx:
            ctx.prec = 100
            gross = (profit - loss) / 100
            net_expectancy_exact = gross if costs_included else gross - cost
            if not costs_included:
                avg_win_pct = max(Decimal(0), _exact(avg_win_pct) - cost)
                avg_loss_pct = _exact(avg_loss_pct) + cost
        slippage_tested = True
    d1 = score_sample_size(total_trades)
    d2 = score_expectancy(win_rate, avg_win_pct, avg_loss_pct)
    d3 = score_risk_management(max_drawdown_pct, win_rate, avg_win_pct, avg_loss_pct)
    d4 = score_robustness(years_tested, num_parameters)
    d5 = score_execution_realism(slippage_tested)

    total = d1 + d2 + d3 + d4 + d5
    total = max(0, min(100, total))

    expectancy = calc_expectancy(win_rate, avg_win_pct, avg_loss_pct)
    if net_expectancy_exact is not None:
        expectancy = float(net_expectancy_exact)
    profit_factor = calc_profit_factor(win_rate, avg_win_pct, avg_loss_pct)
    gross_profit, gross_loss = _exact_components(win_rate, avg_win_pct, avg_loss_pct)
    red_flags = detect_red_flags(
        total_trades,
        win_rate,
        avg_win_pct,
        avg_loss_pct,
        max_drawdown_pct,
        years_tested,
        num_parameters,
        slippage_tested,
        net_expectancy=net_expectancy_exact,
    )
    blocking_reasons = []
    if gross_loss > 0 and math.isinf(profit_factor):
        blocking_reasons.append("profit_factor_overflow")
    if total_trades < 30:
        blocking_reasons.append("small_sample")
    sign = expectancy_sign(win_rate, avg_win_pct, avg_loss_pct)
    if net_expectancy_exact is not None:
        sign = (net_expectancy_exact > 0) - (net_expectancy_exact < 0)
    if sign < 0:
        blocking_reasons.append("negative_expectancy")
    elif sign == 0:
        blocking_reasons.append("zero_expectancy")
    if max_drawdown_pct >= 50:
        blocking_reasons.append("excessive_drawdown")
    if max_acceptable_drawdown_pct < 50 and max_drawdown_pct > max_acceptable_drawdown_pct:
        blocking_reasons.append("risk_limit_exceeded")
    if not slippage_tested:
        blocking_reasons.append("no_slippage_test")
    if years_tested < 5:
        blocking_reasons.append("short_test_period")
    if any(flag["id"] == "too_good" for flag in red_flags):
        blocking_reasons.append("too_good")

    friction_report = None
    if friction is not None:
        friction_report, friction_flags = _stress_friction(
            friction, net_expectancy_exact, user_avg_win_pct, float(avg_win_pct), float(avg_loss_pct)
        )
        red_flags.extend(friction_flags)
        if any(flag["id"] == "friction_sensitive" for flag in friction_flags):
            blocking_reasons.append("friction_sensitive")

    if "small_sample" in blocking_reasons or "profit_factor_overflow" in blocking_reasons:
        decision = "NOT_EVALUABLE"
    elif any(
        reason in blocking_reasons
        for reason in (
            "negative_expectancy",
            "zero_expectancy",
            "excessive_drawdown",
            "friction_sensitive",
        )
    ):
        decision = "REJECT"
    elif "risk_limit_exceeded" in blocking_reasons:
        decision = "RISK_LIMIT_EXCEEDED"
    elif any(
        reason in blocking_reasons
        for reason in ("no_slippage_test", "short_test_period", "too_good")
    ):
        decision = "VALIDATION_REQUIRED"
    else:
        decision = get_verdict(total).upper()

    score_verdict = get_verdict(total)
    if decision == "REJECT":
        verdict = "Abandon"
    elif decision in ("NOT_EVALUABLE", "RISK_LIMIT_EXCEEDED", "VALIDATION_REQUIRED"):
        # Never better than the score-based verdict: Deploy -> Refine, Abandon stays.
        verdict = "Abandon" if score_verdict == "Abandon" else "Refine"
    else:
        verdict = score_verdict

    if gross_loss == 0 and gross_profit > 0:
        reported_profit_factor = None
        profit_factor_status = "NO_LOSSES"
    elif gross_loss == 0 and gross_profit == 0:
        reported_profit_factor = None
        profit_factor_status = "UNDEFINED_ZERO_GROSS"
    elif math.isinf(profit_factor):
        reported_profit_factor = None
        profit_factor_status = "OVERFLOW"
    else:
        reported_profit_factor = profit_factor
        profit_factor_status = "FINITE"

    crypto_fields = {}
    if friction_report is not None:
        crypto_fields = {"market": market, "crypto_friction": friction_report}

    return {
        **crypto_fields,
        "total_score": total,
        "quality_score": total,
        "decision": decision,
        "blocking_reasons": blocking_reasons,
        "verdict": verdict,
        "dimensions": [
            {"name": "Sample Size", "score": d1, "max_score": 20},
            {"name": "Expectancy", "score": d2, "max_score": 20},
            {"name": "Risk Management", "score": d3, "max_score": 20},
            {"name": "Robustness", "score": d4, "max_score": 20},
            {"name": "Execution Realism", "score": d5, "max_score": 20},
        ],
        "red_flags": red_flags,
        "profit_factor": reported_profit_factor,
        "profit_factor_status": profit_factor_status,
        "expectancy": expectancy,
        "inputs": {
            "total_trades": total_trades,
            "win_rate": win_rate,
            "avg_win_pct": user_avg_win_pct,
            "avg_loss_pct": user_avg_loss_pct,
            "max_drawdown_pct": max_drawdown_pct,
            "years_tested": years_tested,
            "num_parameters": num_parameters,
            "slippage_tested": slippage_tested,
            "max_acceptable_drawdown_pct": max_acceptable_drawdown_pct,
        },
    }


def _stress_friction(
    friction: dict,
    net_expectancy: Decimal,
    gross_avg_win_pct: float,
    net_avg_win_pct: float,
    net_avg_loss_pct: float,
) -> tuple[dict, list[dict]]:
    """Expectancy with the friction raised to 1.5x and 2x, and the flags it raises."""
    cost = friction["_cost"]
    with localcontext() as ctx:
        ctx.prec = 100
        stressed = {
            multiplier: net_expectancy - (multiplier - 1) * cost
            for multiplier in (FRICTION_STRESS_GATE, FRICTION_STRESS_FLAG)
        }
    flags: list[dict] = []
    if not friction["costs_included"] and _exact(gross_avg_win_pct) <= cost:
        flags.append(
            {
                "id": "cost_exceeds_avg_win",
                "severity": "high",
                "message": (
                    f"The average winner ({gross_avg_win_pct:g}%) does not cover the round-trip "
                    f"cost ({float(cost):.3f}%)."
                ),
            }
        )
    gate, flag = stressed[FRICTION_STRESS_GATE], stressed[FRICTION_STRESS_FLAG]
    if gate <= 0:
        flags.append(
            {
                "id": "friction_sensitive",
                "severity": "high",
                "message": (
                    f"Expectancy is {float(gate):.3f}% per trade at 1.5x the modelled friction "
                    f"({float(cost):.3f}% per round trip): the edge does not survive realistic "
                    "costs."
                ),
            }
        )
    elif flag <= 0:
        flags.append(
            {
                "id": "thin_friction_margin",
                "severity": "medium",
                "message": (
                    f"Expectancy turns to {float(flag):.3f}% per trade at 2x the modelled "
                    "friction: little room for worse fills or higher funding."
                ),
            }
        )
    report = {key: value for key, value in friction.items() if not key.startswith("_")}
    report.update(
        {
            "net_avg_win_pct": net_avg_win_pct,
            "net_avg_loss_pct": net_avg_loss_pct,
            "net_expectancy": float(net_expectancy),
            "stressed_expectancy": {
                "1.5x": float(stressed[FRICTION_STRESS_GATE]),
                "2x": float(stressed[FRICTION_STRESS_FLAG]),
            },
        }
    )
    return report, flags


# ---------------------------------------------------------------------------
# Output writers
# ---------------------------------------------------------------------------


def to_markdown(result: dict) -> str:
    """Render evaluation result as markdown report."""
    lines = [
        "# Backtest Evaluation Report",
        "",
        f"**Generated**: {datetime.now().strftime('%Y-%m-%d %H:%M:%S')}",
        "",
        f"## Decision: {result['decision']}",
        "",
        f"**Quality Score: {result['quality_score']} / 100**",
        f"**Legacy Verdict: {result['verdict']}**",
        "",
        "## Blocking Reasons",
        "",
        *([f"- {reason}" for reason in result["blocking_reasons"]] or ["None."]),
        "",
        "## Dimension Scores",
        "",
        "| Dimension | Score | Max |",
        "|-----------|------:|----:|",
    ]
    for dim in result["dimensions"]:
        lines.append(f"| {dim['name']} | {dim['score']} | {dim['max_score']} |")

    lines.extend(
        [
            "",
            "## Key Metrics",
            "",
            (
                f"- **Profit Factor**: {result['profit_factor']:.2f}"
                if result["profit_factor_status"] == "FINITE"
                else "- **Profit Factor**: Inf (no losing trades)"
                if result["profit_factor_status"] == "NO_LOSSES"
                else "- **Profit Factor**: Undefined (zero gross wins and losses)"
                if result["profit_factor_status"] == "UNDEFINED_ZERO_GROSS"
                else "- **Profit Factor**: Overflow (nonzero gross losses; evaluation required)"
            ),
            f"- **Expectancy**: {result['expectancy']:.3f}% per trade",
        ]
    )

    friction = result.get("crypto_friction")
    if friction:
        funding = (
            f", funding {friction['funding_cost_pct']:.3f}% over "
            f"{friction['avg_holding_hours']:g}h at {friction['funding_rate_8h_pct']:g}%/8h"
            if friction["market"] == "crypto-perp"
            else ""
        )
        basis = (
            "results already net of costs"
            if friction["costs_included"]
            else (
                f"costs deducted from gross results: avg win {friction['net_avg_win_pct']:.3f}%, "
                f"avg loss {friction['net_avg_loss_pct']:.3f}%"
            )
        )
        stressed = friction["stressed_expectancy"]
        lines.extend(
            [
                "",
                f"## Crypto Friction ({friction['market']})",
                "",
                f"- **Cost per round trip**: {friction['round_trip_cost_pct']:.3f}% "
                f"(fees and slippage {friction['trading_cost_pct']:.3f}%{funding})",
                f"- **Basis**: {basis}",
                f"- **Expectancy net of costs**: {friction['net_expectancy']:.3f}% per trade",
                f"- **Stressed expectancy**: {stressed['1.5x']:.3f}% at 1.5x friction, "
                f"{stressed['2x']:.3f}% at 2x",
            ]
        )

    if result["red_flags"]:
        lines.extend(["", "## Red Flags", ""])
        for flag in result["red_flags"]:
            icon = "🔴" if flag["severity"] == "high" else "🟡"
            lines.append(f"- {icon} **{flag['id']}**: {flag['message']}")
    else:
        lines.extend(["", "## Red Flags", "", "No red flags detected."])

    lines.extend(
        [
            "",
            "## Input Parameters",
            "",
        ]
    )
    for key, value in result["inputs"].items():
        lines.append(f"- **{key}**: {value}")

    lines.append("")
    return "\n".join(lines)


def write_outputs(result: dict, output_dir: Path) -> tuple[Path, Path]:
    """Write JSON and Markdown reports to output_dir. Returns (json_path, md_path)."""
    output_dir.mkdir(parents=True, exist_ok=True)
    timestamp = datetime.now().strftime("%Y-%m-%d_%H%M%S")
    stem = f"backtest_eval_{timestamp}"

    json_path = output_dir / f"{stem}.json"
    md_path = output_dir / f"{stem}.md"

    json_path.write_text(
        json.dumps(result, ensure_ascii=False, indent=2, allow_nan=False),
        encoding="utf-8",
    )
    md_path.write_text(to_markdown(result), encoding="utf-8")

    return json_path, md_path


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Evaluate backtest quality using a 5-dimension scoring framework."
    )
    parser.add_argument(
        "--total-trades", type=int, required=True, help="Number of trades in backtest"
    )
    parser.add_argument(
        "--win-rate", type=float, required=True, help="Win rate in percent (e.g. 58)"
    )
    parser.add_argument(
        "--avg-win-pct", type=float, required=True, help="Average winning trade in percent"
    )
    parser.add_argument(
        "--avg-loss-pct",
        type=float,
        required=True,
        help="Average losing trade in percent (positive number)",
    )
    parser.add_argument(
        "--max-drawdown-pct", type=float, required=True, help="Maximum drawdown in percent"
    )
    parser.add_argument(
        "--years-tested", type=int, required=True, help="Number of years in backtest period"
    )
    parser.add_argument(
        "--num-parameters", type=int, required=True, help="Number of tunable parameters in strategy"
    )
    parser.add_argument(
        "--slippage-tested", action="store_true", help="Whether slippage/friction was modeled"
    )
    parser.add_argument(
        "--max-acceptable-drawdown-pct",
        type=float,
        default=50,
        help="Personal maximum drawdown in percent (hard ceiling remains 50%%)",
    )
    parser.add_argument(
        "--market",
        choices=MARKETS,
        default="stock",
        help=(
            "stock (default) or crypto-spot / crypto-perp: model OKX fees, slippage and "
            "funding, and stress-test the edge at 1.5x and 2x that friction"
        ),
    )
    parser.add_argument(
        "--fee-pct",
        type=float,
        help="Crypto: fee per side in percent (default: OKX taker, 0.10 Spot, 0.05 perp)",
    )
    parser.add_argument(
        "--slippage-pct",
        type=float,
        help=f"Crypto: slippage per side in percent (default {DEFAULT_SLIPPAGE_PCT})",
    )
    parser.add_argument(
        "--funding-rate-8h-pct",
        type=float,
        help=(
            "crypto-perp: funding paid per 8 hours in percent "
            f"(default {DEFAULT_FUNDING_RATE_8H_PCT})"
        ),
    )
    parser.add_argument(
        "--avg-holding-hours",
        type=float,
        help="Crypto: average time a trade is held, in hours (required for crypto-perp)",
    )
    parser.add_argument(
        "--costs-included",
        action="store_true",
        help="Crypto: the averages are already net of fees, slippage and funding",
    )
    parser.add_argument(
        "--output-dir", default="reports/", help="Output directory (default: reports/)"
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)

    try:
        result = evaluate(
            total_trades=args.total_trades,
            win_rate=args.win_rate,
            avg_win_pct=args.avg_win_pct,
            avg_loss_pct=args.avg_loss_pct,
            max_drawdown_pct=args.max_drawdown_pct,
            years_tested=args.years_tested,
            num_parameters=args.num_parameters,
            slippage_tested=args.slippage_tested,
            max_acceptable_drawdown_pct=args.max_acceptable_drawdown_pct,
            market=args.market,
            fee_pct=args.fee_pct,
            slippage_pct=args.slippage_pct,
            funding_rate_8h_pct=args.funding_rate_8h_pct,
            avg_holding_hours=args.avg_holding_hours,
            costs_included=args.costs_included,
        )
    except ValueError as exc:
        print(f"NOT_EVALUABLE: {exc}", file=sys.stderr)
        return 1

    output_dir = Path(args.output_dir)
    json_path, md_path = write_outputs(result, output_dir)

    print(
        f"Quality score: {result['quality_score']}/100 — Decision: {result['decision']}"
        f" (legacy verdict: {result['verdict']})"
    )
    if result["blocking_reasons"]:
        print(f"Blocking reasons: {', '.join(result['blocking_reasons'])}")
    if result["red_flags"]:
        print(f"Red flags: {len(result['red_flags'])}")
        for flag in result["red_flags"]:
            print(f"  [{flag['severity'].upper()}] {flag['message']}")
    print(f"JSON: {json_path}")
    print(f"Markdown: {md_path}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
