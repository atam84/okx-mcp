#!/usr/bin/env python3
"""Weekly Performance Digest Generator.

Pulls closed trades from trader-memory-core, calculates performance metrics,
identifies patterns, and generates structured digest reports (JSON + Markdown).

Pure calculation; no API required. Reads CLOSED (and, for the partial-trim block,
PARTIALLY_CLOSED) thesis YAML files written by trader-memory-core
(``state/theses/th_*.yaml``).

Double-counting invariant
-------------------------
A CLOSED thesis's ``outcome.pnl_dollars`` is the *cumulative* realized P&L over every
trim plus the final leg. Therefore:

* Headline metrics (summary + metrics) are computed over **CLOSED theses only**, keyed
  on ``exit.actual_date``, using the cumulative ``outcome.*`` values.
* The ``partial_trims`` block scans ``status_history[]`` of **PARTIALLY_CLOSED theses
  only** (still open). Trims of CLOSED theses are already inside the cumulative
  ``outcome.pnl_dollars`` and would be double-counted if scanned here.
* ``partial_trims`` is informational and is **never** added into the headline totals or
  win-rate.

A thesis trimmed in week 1 then closed in week 2 will appear as a partial trim in week
1's digest and (via cumulative ``outcome``) inside week 2's CLOSED headline. That is
correct per-report; the same dollars surface across two weekly reports by design.

Crypto (okx-mcp adaptation)
---------------------------
OKX Spot pairs (``BTC-USDT``) and perpetual swaps (``BTC-USDT-SWAP``) recorded by
trader-memory-core are digested alongside stocks and futures:

* R-multiple follows the direction and the contract value: the initial risk of a
  contract position is ``(entry - stop) x sign x contracts x multiplier`` (sign -1 for a
  short), so a short that hits a stop above its entry is -1R, not +1R.
* P&L stays in its settlement currency (``outcome.pnl_currency``, else the quote of a
  Spot pair, else USD). Totals are never converted: a week that mixes currencies says so.
* ``by_market`` (equity / futures / spot / perpetual) and ``by_direction`` (LONG /
  SHORT) are added to the pattern breakdowns, and holding time is also given in hours.
* ``--week`` selects a whole Monday-to-Sunday UTC week, the week the drawdown circuit
  breaker uses on its crypto calendar.

Funding payments and trading fees are not in trader-memory-core's P&L, so they are not
in this digest either.
"""

from __future__ import annotations

import argparse
import json
import logging
import math
import re
import statistics
import sys
from datetime import date, datetime, timedelta, timezone
from fractions import Fraction
from pathlib import Path
from typing import Any

import yaml

SCHEMA_VERSION = "1.0"
REPORT_TYPE = "weekly_performance_digest"
DEFAULT_TOP_N = 3
DEFAULT_CURRENCY = "USD"
MIXED_CURRENCY = "MIXED"

# An OKX Spot pair as trader-memory-core records it: BASE-QUOTE. The quote must be one
# OKX lists Spot pairs in, so a share class such as BRK-B is never read as a pair.
_CRYPTO_SPOT_RE = re.compile(r"^[A-Z0-9]{1,15}-(USDT|USDC|USD|BTC|ETH|OKB|EUR|DAI)$")
_ISO_WEEK_RE = re.compile(r"^(\d{4})-W(\d{2})$")

logger = logging.getLogger("weekly_performance_digest")


# --------------------------------------------------------------------------- #
# Utilities
# --------------------------------------------------------------------------- #
def _parse_dt(value: str) -> datetime:
    """Parse an ISO 8601 / RFC 3339 string into an aware datetime (assume UTC)."""
    text = value.strip().replace("Z", "+00:00")
    dt = datetime.fromisoformat(text)
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt


def _today_str() -> str:
    """Return today's date as YYYY-MM-DD (UTC)."""
    return datetime.now(timezone.utc).strftime("%Y-%m-%d")


def _load_thesis(path: Path) -> dict | None:
    """Load a thesis YAML file, or return None if it cannot be parsed."""
    try:
        with path.open("r", encoding="utf-8") as fh:
            data = yaml.safe_load(fh)
    except (OSError, yaml.YAMLError) as exc:  # pragma: no cover - defensive
        logger.warning("Failed to load %s: %s", path, exc)
        return None
    if not isinstance(data, dict):
        logger.warning("Skipping %s: not a mapping", path)
        return None
    return data


def _get(thesis: dict, *keys: str) -> Any:
    """Safely walk nested mappings; return None if any level is missing/None."""
    node: Any = thesis
    for key in keys:
        if not isinstance(node, dict):
            return None
        node = node.get(key)
    return node


# --------------------------------------------------------------------------- #
# Data collection
# --------------------------------------------------------------------------- #
def _window(from_date: str, to_date: str) -> tuple[datetime, datetime]:
    """[from_date 00:00 UTC, the day after to_date 00:00 UTC): whole UTC days."""
    start = _parse_dt(f"{from_date}T00:00:00+00:00")
    end = _parse_dt(f"{to_date}T00:00:00+00:00") + timedelta(days=1)
    return start, end


def gather_closed_theses(state_dir: Path, from_date: str, to_date: str) -> list[dict]:
    """Gather CLOSED theses whose exit.actual_date falls within [from_date, to_date]."""
    start, end = _window(from_date, to_date)
    out: list[dict] = []
    for path in sorted(state_dir.glob("th_*.yaml")):
        thesis = _load_thesis(path)
        if thesis is None or thesis.get("status") != "CLOSED":
            continue
        exit_date = _get(thesis, "exit", "actual_date")
        if not exit_date:
            continue
        try:
            when = _parse_dt(exit_date)
        except (ValueError, TypeError) as exc:
            logger.warning("Invalid exit date in %s: %s (%s)", path, exit_date, exc)
            continue
        if start <= when < end:
            out.append(thesis)
    return out


def gather_partial_trims(state_dir: Path, from_date: str, to_date: str) -> list[dict]:
    """Collect realized trims recorded in-week from PARTIALLY_CLOSED theses ONLY.

    CLOSED theses are deliberately excluded: their trims are already part of the
    cumulative ``outcome.pnl_dollars`` counted in the headline metrics (see module
    docstring's double-counting invariant).
    """
    start, end = _window(from_date, to_date)
    trims: list[dict] = []
    for path in sorted(state_dir.glob("th_*.yaml")):
        thesis = _load_thesis(path)
        if thesis is None or thesis.get("status") != "PARTIALLY_CLOSED":
            continue
        for entry in thesis.get("status_history") or []:
            realized = entry.get("realized_pnl")
            at = entry.get("at")
            if realized is None or not at:
                continue
            try:
                when = _parse_dt(at)
            except (ValueError, TypeError):
                continue
            if start <= when < end:
                trims.append(
                    {
                        "thesis_id": thesis.get("thesis_id"),
                        "ticker": thesis.get("ticker"),
                        "date": at,
                        "realized_pnl": realized,
                        "shares_sold": entry.get("shares_sold"),
                        # Contracts sold, for futures and perpetual swaps.
                        "quantity_sold": entry.get("quantity_sold"),
                        "price": entry.get("price"),
                        "currency": pnl_currency(thesis),
                    }
                )
    return trims


# --------------------------------------------------------------------------- #
# Per-thesis calculations
# --------------------------------------------------------------------------- #
def calculate_pnl(thesis: dict) -> tuple[float | None, float | None]:
    """Return (pnl_dollars, pnl_pct) from outcome; either may be None."""
    return _get(thesis, "outcome", "pnl_dollars"), _get(thesis, "outcome", "pnl_pct")


def calculate_holding_days(thesis: dict) -> int | None:
    """Holding period in days: outcome.holding_days, else exit - entry actual_date."""
    explicit = _get(thesis, "outcome", "holding_days")
    if explicit is not None:
        return explicit
    entry_date = _get(thesis, "entry", "actual_date")
    exit_date = _get(thesis, "exit", "actual_date")
    if not entry_date or not exit_date:
        return None
    try:
        return (_parse_dt(exit_date) - _parse_dt(entry_date)).days
    except (ValueError, TypeError):
        return None


def calculate_holding_hours(thesis: dict) -> float | None:
    """Holding period in hours from entry/exit actual_date (crypto trades are often
    intraday, where whole days read 0). A bare date counts as midnight UTC."""
    entry_date = _get(thesis, "entry", "actual_date")
    exit_date = _get(thesis, "exit", "actual_date")
    if not entry_date or not exit_date:
        return None
    try:
        seconds = (_parse_dt(exit_date) - _parse_dt(entry_date)).total_seconds()
    except (ValueError, TypeError):
        return None
    return round(seconds / 3600, 2) if seconds >= 0 else None


def _is_contract_position(thesis: dict) -> bool:
    position = _get(thesis, "position") or {}
    return isinstance(position, dict) and (
        position.get("asset_type") in ("futures", "perpetual")
        or position.get("quantity_unit") == "contracts"
    )


def market_of(thesis: dict) -> str:
    """equity, futures, spot (an OKX Spot pair) or perpetual (an OKX swap)."""
    position = _get(thesis, "position") or {}
    if isinstance(position, dict) and position.get("asset_type") == "perpetual":
        return "perpetual"
    if _is_contract_position(thesis):
        return "futures"
    if _get(thesis, "origin", "skill") == "crypto":
        kind = _get(thesis, "origin", "raw_provenance", "asset_type")
        if kind in ("spot", "perpetual"):
            return kind
    if _CRYPTO_SPOT_RE.match(str(thesis.get("ticker") or "").upper()):
        return "spot"
    return "equity"


def direction_of(thesis: dict) -> str:
    """LONG or SHORT. Only contract positions can be short; stocks and Spot are long."""
    if _is_contract_position(thesis):
        direction = _get(thesis, "position", "direction")
        if direction in ("LONG", "SHORT"):
            return direction
        return "unknown"
    return "LONG"


def pnl_currency(thesis: dict) -> str:
    """The currency the thesis P&L is in. Nothing is converted between currencies."""
    explicit = _get(thesis, "outcome", "pnl_currency")
    if isinstance(explicit, str) and explicit:
        return explicit.upper()
    if _is_contract_position(thesis):
        spec = _get(thesis, "position", "contract_spec", "currency")
        if isinstance(spec, str) and spec:
            return spec.upper()
    if market_of(thesis) == "spot":
        match = _CRYPTO_SPOT_RE.match(str(thesis.get("ticker") or "").upper())
        if match:
            return match.group(1)
    return DEFAULT_CURRENCY


def calculate_r_multiple(thesis: dict) -> float | None:
    """R-multiple = realized P&L / initial risk.

    initial risk = (entry.actual_price - exit.stop_loss) * position.shares for stocks
    and Spot, and (entry - stop) * sign * position.quantity * position.multiplier for
    futures and perpetual swaps (sign +1 long, -1 short).
    Note: stop_loss lives under ``exit`` in the real schema (not ``entry``).

    None when an input is missing, or when the risk is zero or negative: a stop on the
    winning side of the entry (moved there to protect a gain) no longer measures the
    risk taken, so it cannot scale an R-multiple.
    """
    pnl_dollars, _ = calculate_pnl(thesis)
    entry_price = _get(thesis, "entry", "actual_price")
    stop_loss = _get(thesis, "exit", "stop_loss")
    if _is_contract_position(thesis):
        quantity = _get(thesis, "position", "quantity")
        multiplier = _get(thesis, "position", "multiplier")
        direction = direction_of(thesis)
        if None in (pnl_dollars, entry_price, stop_loss, quantity, multiplier):
            return None
        if direction not in ("LONG", "SHORT"):
            return None
        sign = 1 if direction == "LONG" else -1
        risk = (_exact(entry_price) - _exact(stop_loss)) * sign * _exact(quantity) * _exact(multiplier)
    else:
        shares = _get(thesis, "position", "shares")
        if None in (pnl_dollars, entry_price, stop_loss, shares):
            return None
        risk = (_exact(entry_price) - _exact(stop_loss)) * _exact(shares)
    if risk <= 0:
        return None
    return float(round(_exact(pnl_dollars) / risk, 4))


# --------------------------------------------------------------------------- #
# Aggregation
# --------------------------------------------------------------------------- #
def _pnl_value(thesis: dict) -> float | None:
    dollars, pct = calculate_pnl(thesis)
    return dollars if dollars is not None else pct


def _exact(value: float) -> Fraction:
    return Fraction(str(value))


def calculate_mcp_metrics(theses: list[dict]) -> dict:
    """The caller has already selected the week's closures, one row per trade."""
    seen = set()
    for row in theses:
        if row.get("status", "CLOSED") != "CLOSED":
            raise ValueError("only closed trades belong in the digest")
        if "thesis_id" in row:
            key = row["thesis_id"]
            if not isinstance(key, str) or not key.strip() or key in seen:
                raise ValueError("invalid or duplicate thesis_id")
            seen.add(key)
        for section in ("outcome", "position", "entry", "exit"):
            if row.get(section) is not None and not isinstance(row[section], dict):
                raise ValueError(f"expected an object for {section}")
        if calculate_pnl(row)[0] is None:
            raise ValueError("missing outcome.pnl_dollars")
        for section, fields in (
            ("outcome", ("pnl_dollars", "pnl_pct", "mae_pct", "mfe_pct", "holding_days")),
            ("entry", ("actual_price",)), ("exit", ("stop_loss",)),
            ("position", ("quantity", "multiplier", "shares")),
        ):
            for field in fields:
                value = _get(row, section, field)
                if value is None:
                    continue
                if type(value) not in (int, float) or not math.isfinite(value):
                    raise ValueError(f"invalid {section}.{field}")
                if section == "position" and value <= 0:
                    raise ValueError(f"expected positive {field}")
                if field == "holding_days" and (value < 0 or value != int(value)):
                    raise ValueError("expected nonnegative whole holding_days")
        for currency in (_get(row, "outcome", "pnl_currency"),
                         _get(row, "position", "contract_spec", "currency")):
            if currency is not None and (
                not isinstance(currency, str) or not re.fullmatch(r"[a-zA-Z0-9]+", currency)
                or currency.upper() == MIXED_CURRENCY
            ):
                raise ValueError("invalid currency")
        dates = [_get(row, section, "actual_date") for section in ("entry", "exit")]
        if any(value is not None and not isinstance(value, str) for value in dates):
            raise ValueError("invalid holding dates")
        times = [_parse_dt(value) for value in dates if value is not None]
        if len(times) == 2 and times[1] < times[0]:
            raise ValueError("exit precedes entry")
    result = calculate_metrics(theses)
    if any(calculate_pnl(row)[1] is None for row in theses):
        result["summary"]["total_realized_pnl_pct"] = None
    return result


def calculate_metrics(theses: list[dict]) -> dict:
    """Aggregate performance metrics over CLOSED theses."""
    summary = {
        "total_trades": len(theses),
        "winners": 0,
        "losers": 0,
        "breakeven": 0,
        "win_rate": 0.0,
        "expectancy": 0.0,
        "profit_factor": None,
        "total_realized_pnl": 0.0,
        "total_realized_pnl_pct": 0.0,
        "pnl_currency": DEFAULT_CURRENCY,
        "by_currency": {},
    }
    metrics = {
        "avg_winner": None,
        "avg_loser": None,
        "largest_winner": None,
        "largest_loser": None,
        "avg_holding_days_winners": None,
        "avg_holding_days_losers": None,
        "avg_holding_hours_winners": None,
        "avg_holding_hours_losers": None,
        "r_multiple_avg": None,
        "r_multiple_stdev": None,
        "avg_mae_pct": None,
        "avg_mfe_pct": None,
    }
    if not theses:
        return {"summary": summary, "metrics": metrics}

    winners: list[Fraction] = []
    losers: list[Fraction] = []
    win_hold: list[int] = []
    loss_hold: list[int] = []
    win_hours: list[float] = []
    loss_hours: list[float] = []
    by_currency: dict[str, dict] = {}
    pnl_dollars_all: list[Fraction] = []
    pnl_pct_all: list[Fraction] = []
    r_multiples: list[float] = []
    mae_vals: list[float] = []
    mfe_vals: list[float] = []

    for thesis in theses:
        dollars, pct = calculate_pnl(thesis)
        value = dollars if dollars is not None else pct
        if value is None:
            continue
        value = _exact(value)
        pnl_dollars_all.append(value if dollars is not None else Fraction())
        if pct is not None:
            pnl_pct_all.append(_exact(pct))
        currency = by_currency.setdefault(
            pnl_currency(thesis), {"total_trades": 0, "total_realized_pnl": Fraction()}
        )
        currency["total_trades"] += 1
        currency["total_realized_pnl"] += pnl_dollars_all[-1]
        hold = calculate_holding_days(thesis)
        hours = calculate_holding_hours(thesis)
        if value > 0:
            summary["winners"] += 1
            winners.append(value)
            if hold is not None:
                win_hold.append(hold)
            if hours is not None:
                win_hours.append(hours)
        elif value < 0:
            summary["losers"] += 1
            losers.append(value)
            if hold is not None:
                loss_hold.append(hold)
            if hours is not None:
                loss_hours.append(hours)
        else:
            summary["breakeven"] += 1
        r = calculate_r_multiple(thesis)
        if r is not None:
            r_multiples.append(r)
        # Normalize to the documented sign convention: MAE is adverse (<= 0),
        # MFE is favorable (>= 0). TMC does not clamp, so an always-profitable
        # trade can carry mae_pct > 0 (and vice versa); clamp on read.
        mae = _get(thesis, "outcome", "mae_pct")
        if mae is not None:
            mae_vals.append(min(mae, 0.0))
        mfe = _get(thesis, "outcome", "mfe_pct")
        if mfe is not None:
            mfe_vals.append(max(mfe, 0.0))

    total = summary["total_trades"]
    summary["win_rate"] = float(round(Fraction(summary["winners"], total), 4)) if total else 0.0
    summary["total_realized_pnl"] = float(round(sum(pnl_dollars_all), 2))
    summary["total_realized_pnl_pct"] = float(round(sum(pnl_pct_all), 4))
    summary["expectancy"] = float(round(statistics.mean(pnl_dollars_all), 2)) if pnl_dollars_all else 0.0
    summary["by_currency"] = {
        name: {**row, "total_realized_pnl": float(round(row["total_realized_pnl"], 2))}
        for name, row in sorted(by_currency.items())
    }
    if len(by_currency) == 1:
        summary["pnl_currency"] = next(iter(by_currency))
    elif by_currency:
        # USDT is not USD: the headline totals add amounts that were never converted.
        summary["pnl_currency"] = MIXED_CURRENCY
    gross_profit = sum(winners)
    gross_loss = abs(sum(losers))
    if gross_loss > 0:
        summary["profit_factor"] = float(round(gross_profit / gross_loss, 4))
    elif winners:
        summary["profit_factor"] = None  # all winners, no losses -> undefined

    metrics["avg_winner"] = float(round(statistics.mean(winners), 2)) if winners else None
    metrics["avg_loser"] = float(round(statistics.mean(losers), 2)) if losers else None
    metrics["largest_winner"] = float(round(max(winners), 2)) if winners else None
    metrics["largest_loser"] = float(round(min(losers), 2)) if losers else None
    metrics["avg_holding_days_winners"] = round(statistics.mean(win_hold), 1) if win_hold else None
    metrics["avg_holding_days_losers"] = round(statistics.mean(loss_hold), 1) if loss_hold else None
    metrics["avg_holding_hours_winners"] = (
        round(statistics.mean(win_hours), 1) if win_hours else None
    )
    metrics["avg_holding_hours_losers"] = (
        round(statistics.mean(loss_hours), 1) if loss_hours else None
    )
    if r_multiples:
        metrics["r_multiple_avg"] = round(statistics.mean(r_multiples), 4)
        metrics["r_multiple_stdev"] = (
            round(statistics.stdev(r_multiples), 4) if len(r_multiples) > 1 else 0.0
        )
    if mae_vals:
        metrics["avg_mae_pct"] = round(statistics.mean(mae_vals), 4)
    if mfe_vals:
        metrics["avg_mfe_pct"] = round(statistics.mean(mfe_vals), 4)

    return {"summary": summary, "metrics": metrics}


_PATTERN_DIMENSIONS = (
    ("by_source_skill", ("origin", "skill")),
    ("by_exit_reason", ("exit", "exit_reason")),
    ("by_thesis_type", ("thesis_type",)),
    ("by_sector", ("market_context", "sector")),
    ("by_mechanism_tag", ("mechanism_tag",)),
    ("by_screening_grade", ("origin", "screening_grade")),
    # Crypto (okx-mcp): derived, not read from one field.
    ("by_market", market_of),
    ("by_direction", direction_of),
)


def analyze_patterns(theses: list[dict]) -> dict:
    """Win/loss breakdown across source skill, exit reason, type, sector, etc."""
    result: dict[str, dict] = {name: {} for name, _ in _PATTERN_DIMENSIONS}
    for thesis in theses:
        value = _pnl_value(thesis)
        if value is None:
            continue
        is_win = value > 0
        is_loss = value < 0
        for name, keys in _PATTERN_DIMENSIONS:
            bucket_key = keys(thesis) if callable(keys) else _get(thesis, *keys)
            if bucket_key is None:
                bucket_key = "unknown"
            bucket = result[name].setdefault(
                bucket_key, {"wins": 0, "losses": 0, "total": 0, "win_rate": 0.0}
            )
            bucket["total"] += 1
            if is_win:
                bucket["wins"] += 1
            elif is_loss:
                bucket["losses"] += 1
    for buckets in result.values():
        for bucket in buckets.values():
            decided = bucket["wins"] + bucket["losses"]
            bucket["win_rate"] = round(bucket["wins"] / decided, 4) if decided else 0.0
    return result


def _lesson_row(thesis: dict) -> dict:
    dollars, pct = calculate_pnl(thesis)
    return {
        "thesis_id": thesis.get("thesis_id"),
        "ticker": thesis.get("ticker"),
        "thesis_type": thesis.get("thesis_type"),
        "pnl_dollars": dollars,
        "pnl_currency": pnl_currency(thesis),
        "pnl_pct": pct,
        "market": market_of(thesis),
        "direction": direction_of(thesis),
        "holding_days": calculate_holding_days(thesis),
        "r_multiple": calculate_r_multiple(thesis),
        "exit_reason": _get(thesis, "exit", "exit_reason"),
        "source_skill": _get(thesis, "origin", "skill"),
        "lessons_learned": _get(thesis, "outcome", "lessons_learned"),
    }


def extract_lessons(theses: list[dict], top_n: int = DEFAULT_TOP_N) -> dict:
    """Top winners/losers (by pnl) plus simple process-improvement insights."""
    decided = [t for t in theses if _pnl_value(t) is not None]
    winners = sorted(
        (t for t in decided if _pnl_value(t) > 0),
        key=lambda t: _pnl_value(t),
        reverse=True,
    )
    losers = sorted((t for t in decided if _pnl_value(t) < 0), key=lambda t: _pnl_value(t))

    improvements: list[str] = []
    patterns = analyze_patterns(theses)
    for skill, bucket in patterns["by_source_skill"].items():
        if bucket["losses"] >= 2 and bucket["win_rate"] < 0.5:
            improvements.append(
                f"Source skill '{skill}' had {bucket['losses']} losses "
                f"(win rate {bucket['win_rate']:.0%}) this week — review its setups."
            )
    for direction, bucket in patterns["by_direction"].items():
        if direction == "SHORT" and bucket["losses"] >= 2 and bucket["win_rate"] < 0.5:
            improvements.append(
                f"Shorts had {bucket['losses']} losses (win rate {bucket['win_rate']:.0%}) "
                "this week — check them against the crypto regime before shorting again."
            )
    for reason, bucket in patterns["by_exit_reason"].items():
        if reason == "stop_hit" and bucket["total"] >= 2:
            improvements.append(
                f"{bucket['total']} trades exited via stop_hit — check entry timing/sizing."
            )

    return {
        "top_wins": [_lesson_row(t) for t in winners[:top_n]],
        "top_losses": [_lesson_row(t) for t in losers[:top_n]],
        "process_improvements": improvements,
    }


# --------------------------------------------------------------------------- #
# Reporting
# --------------------------------------------------------------------------- #
def _fmt_money(value: float | None, currency: str = DEFAULT_CURRENCY) -> str:
    if value is None:
        return "n/a"
    if currency == DEFAULT_CURRENCY:
        return f"${value:,.2f}"
    if currency == MIXED_CURRENCY:
        return f"{value:,.2f} (mixed currencies)"
    return f"{value:,.2f} {currency}"


def _fmt_pct(value: float | None) -> str:
    return f"{value:.1%}" if value is not None else "n/a"


def _fmt_num(value: float | None) -> str:
    return f"{value:.2f}" if value is not None else "n/a"


def _row_money(row: dict) -> str:
    return _fmt_money(row["pnl_dollars"], row.get("pnl_currency", DEFAULT_CURRENCY))


def generate_markdown_report(digest: dict, from_date: str, to_date: str) -> str:
    summary = digest["summary"]
    metrics = digest["metrics"]
    patterns = digest["pattern_analysis"]
    lessons = digest["lessons"]
    partial = digest.get("partial_trims", {})
    currency = summary.get("pnl_currency", DEFAULT_CURRENCY)

    def money(value: float | None) -> str:
        return _fmt_money(value, currency)

    lines: list[str] = []
    lines.append("# Weekly Performance Digest")
    lines.append("")
    lines.append(f"**Period:** {from_date} to {to_date}")
    lines.append(f"**Generated:** {digest['generated_at']}")
    lines.append("")
    lines.append("## Executive Summary")
    lines.append("")
    lines.append(
        f"- Closed trades: **{summary['total_trades']}** "
        f"({summary['winners']}W / {summary['losers']}L / {summary['breakeven']}BE)"
    )
    lines.append(f"- Win rate: **{_fmt_pct(summary['win_rate'])}**")
    lines.append(f"- Expectancy: **{money(summary['expectancy'])}** per trade")
    lines.append(f"- Total realized P&L: **{money(summary['total_realized_pnl'])}**")
    by_currency = summary.get("by_currency") or {}
    if len(by_currency) > 1:
        parts = ", ".join(
            f"{_fmt_money(row['total_realized_pnl'], name)} ({row['total_trades']} trades)"
            for name, row in by_currency.items()
        )
        lines.append(f"- By currency: {parts} — the total adds them without conversion")
    if partial.get("count"):
        lines.append(
            f"- Partial trims (open positions, informational): "
            f"{partial['count']} trims, "
            f"{_fmt_money(partial.get('total_realized_pnl'), partial.get('currency', currency))} "
            f"(not included in headline totals)"
        )
    lines.append("")
    lines.append("## Performance Metrics")
    lines.append("")
    lines.append("| Metric | Value |")
    lines.append("|---|---|")
    lines.append(f"| Profit factor | {_fmt_num(summary['profit_factor'])} |")
    lines.append(f"| Avg winner | {money(metrics['avg_winner'])} |")
    lines.append(f"| Avg loser | {money(metrics['avg_loser'])} |")
    lines.append(f"| Largest winner | {money(metrics['largest_winner'])} |")
    lines.append(f"| Largest loser | {money(metrics['largest_loser'])} |")
    lines.append(f"| Avg R-multiple | {_fmt_num(metrics['r_multiple_avg'])} |")
    lines.append(f"| R-multiple stdev | {_fmt_num(metrics['r_multiple_stdev'])} |")
    lines.append(f"| Avg MAE % | {_fmt_num(metrics['avg_mae_pct'])} |")
    lines.append(f"| Avg MFE % | {_fmt_num(metrics['avg_mfe_pct'])} |")
    lines.append(
        f"| Avg hold (W/L) days | "
        f"{_fmt_num(metrics['avg_holding_days_winners'])} / "
        f"{_fmt_num(metrics['avg_holding_days_losers'])} |"
    )
    if metrics.get("avg_holding_hours_winners") is not None or (
        metrics.get("avg_holding_hours_losers") is not None
    ):
        lines.append(
            f"| Avg hold (W/L) hours | "
            f"{_fmt_num(metrics.get('avg_holding_hours_winners'))} / "
            f"{_fmt_num(metrics.get('avg_holding_hours_losers'))} |"
        )
    lines.append("")
    lines.append("## Pattern Analysis")
    lines.append("")
    for name, label in (
        ("by_source_skill", "By source skill"),
        ("by_exit_reason", "By exit reason"),
        ("by_thesis_type", "By thesis type"),
        ("by_sector", "By sector"),
        ("by_mechanism_tag", "By mechanism tag"),
        ("by_screening_grade", "By screening grade"),
        ("by_market", "By market"),
        ("by_direction", "By direction"),
    ):
        buckets = patterns.get(name) or {}
        if not buckets:
            continue
        lines.append(f"### {label}")
        lines.append("")
        lines.append("| Bucket | Wins | Losses | Win rate |")
        lines.append("|---|---|---|---|")
        for key, bucket in sorted(buckets.items()):
            lines.append(
                f"| {key} | {bucket['wins']} | {bucket['losses']} | "
                f"{_fmt_pct(bucket['win_rate'])} |"
            )
        lines.append("")
    lines.append("## Lessons Learned")
    lines.append("")
    lines.append("### Top Winners")
    lines.append("")
    if lessons["top_wins"]:
        for row in lessons["top_wins"]:
            lines.append(
                f"- **{row['ticker']}** ({row['thesis_type']}): "
                f"{_row_money(row)} — {row.get('lessons_learned') or 'n/a'}"
            )
    else:
        lines.append("- None")
    lines.append("")
    lines.append("### Top Losers")
    lines.append("")
    if lessons["top_losses"]:
        for row in lessons["top_losses"]:
            lines.append(
                f"- **{row['ticker']}** ({row['thesis_type']}): "
                f"{_row_money(row)} — {row.get('lessons_learned') or 'n/a'}"
            )
    else:
        lines.append("- None")
    lines.append("")
    lines.append("### Process Improvements")
    lines.append("")
    if lessons["process_improvements"]:
        for item in lessons["process_improvements"]:
            lines.append(f"- {item}")
    else:
        lines.append("- No systematic issues flagged this week.")
    lines.append("")
    if "perpetual" in (patterns.get("by_market") or {}):
        lines.append(
            "_Perpetual P&L excludes funding payments and trading fees; okx-mcp's "
            "`get_positions` reports them per position._"
        )
        lines.append("")
    return "\n".join(lines)


def _single_currency(currencies) -> str:
    found = set(currencies)
    if not found:
        return DEFAULT_CURRENCY
    return found.pop() if len(found) == 1 else MIXED_CURRENCY


def generate_digest(state_dir: Path, from_date: str, to_date: str, output_dir: Path) -> dict:
    """Build the digest, write JSON + Markdown, and return the digest dict."""
    logger.info("Gathering closed theses from %s to %s", from_date, to_date)
    closed = gather_closed_theses(state_dir, from_date, to_date)
    logger.info("Found %d closed theses", len(closed))
    trims = gather_partial_trims(state_dir, from_date, to_date)

    metrics_block = calculate_metrics(closed)
    digest = {
        "schema_version": SCHEMA_VERSION,
        "report_type": REPORT_TYPE,
        "period": {"from": from_date, "to": to_date},
        "generated_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "summary": metrics_block["summary"],
        "metrics": metrics_block["metrics"],
        "pattern_analysis": analyze_patterns(closed),
        "partial_trims": {
            "count": len(trims),
            "total_realized_pnl": round(sum(t["realized_pnl"] for t in trims), 2),
            "currency": _single_currency(t["currency"] for t in trims),
            "trims": trims,
        },
        "lessons": extract_lessons(closed),
    }

    output_dir.mkdir(parents=True, exist_ok=True)
    json_path = output_dir / f"weekly_digest_{to_date}.json"
    json_path.write_text(json.dumps(digest, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    logger.info("Wrote JSON report: %s", json_path)
    md_path = output_dir / f"weekly_digest_{to_date}.md"
    md_path.write_text(generate_markdown_report(digest, from_date, to_date), encoding="utf-8")
    logger.info("Wrote Markdown report: %s", md_path)
    return digest


# --------------------------------------------------------------------------- #
# CLI
# --------------------------------------------------------------------------- #
def resolve_week(value: str, today: date | None = None) -> tuple[str, str]:
    """(from_date, to_date) of a Monday-to-Sunday UTC week.

    ``last`` is the most recent complete week, ``current`` runs from this Monday to
    today, and ``YYYY-Www`` is that ISO week.
    """
    today = today or datetime.now(timezone.utc).date()
    text = value.strip()
    if text.lower() == "last":
        monday = today - timedelta(days=today.weekday() + 7)
        return monday.isoformat(), (monday + timedelta(days=6)).isoformat()
    if text.lower() == "current":
        monday = today - timedelta(days=today.weekday())
        return monday.isoformat(), today.isoformat()
    match = _ISO_WEEK_RE.match(text.upper())
    if not match:
        raise ValueError(f"--week must be last, current or YYYY-Www, got {value!r}")
    try:
        monday = date.fromisocalendar(int(match.group(1)), int(match.group(2)), 1)
    except ValueError as exc:
        raise ValueError(f"--week {value!r} is not a valid ISO week: {exc}") from exc
    return monday.isoformat(), (monday + timedelta(days=6)).isoformat()


def main(argv: list[str] | None = None) -> int:
    """CLI entry point."""
    parser = argparse.ArgumentParser(
        description="Generate a weekly performance digest from closed trades."
    )
    parser.add_argument(
        "--state-dir",
        default="state/theses",
        help="trader-memory-core state directory (default: state/theses).",
    )
    parser.add_argument(
        "--from-date",
        default=None,
        help="Inclusive start date YYYY-MM-DD (default: 7 days ago).",
    )
    parser.add_argument(
        "--to-date",
        default=None,
        help="Inclusive end date YYYY-MM-DD (default: today).",
    )
    parser.add_argument(
        "--week",
        default=None,
        help=(
            "A whole Monday-to-Sunday UTC week instead of --from-date/--to-date: "
            "last (the last complete week), current, or an ISO week such as 2026-W45."
        ),
    )
    parser.add_argument(
        "--output-dir",
        default="reports",
        help="Output directory for reports (default: reports/).",
    )
    parser.add_argument("--verbose", "-v", action="store_true", help="Verbose logging.")
    args = parser.parse_args(argv)

    logging.basicConfig(
        level=logging.INFO if args.verbose else logging.WARNING,
        format="%(levelname)s: %(message)s",
    )

    if args.week is not None:
        if args.from_date or args.to_date:
            parser.error("--week cannot be combined with --from-date/--to-date")
        try:
            from_date, to_date = resolve_week(args.week)
        except ValueError as exc:
            parser.error(str(exc))
    else:
        to_date = args.to_date or _today_str()
        from_date = args.from_date or (
            _parse_dt(f"{to_date}T00:00:00+00:00") - timedelta(days=7)
        ).strftime("%Y-%m-%d")

    state_dir = Path(args.state_dir)
    if not state_dir.is_dir():
        print(f"error: state dir not found: {state_dir}", file=sys.stderr)
        return 1

    try:
        digest = generate_digest(state_dir, from_date, to_date, Path(args.output_dir))
    except Exception as exc:  # pragma: no cover - top-level guard
        logger.error("Failed to generate digest: %s", exc)
        return 1

    summary = digest["summary"]
    print(
        f"Generated digest: {summary['total_trades']} trades, "
        f"{summary['winners']}W/{summary['losers']}L, "
        f"P&L {_fmt_money(summary['total_realized_pnl'], summary['pnl_currency'])}"
    )
    return 0


if __name__ == "__main__":  # pragma: no cover
    raise SystemExit(main())
