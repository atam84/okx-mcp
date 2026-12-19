#!/usr/bin/env python3
"""Add BTC/ETH baseline returns from OKX to a daily crypto strategy return series.

Crypto (okx-mcp adaptation). Most of a crypto strategy's return is usually a BTC bet;
the analyzer can only separate that beta from a residual edge if BTC's own return sits
on the same rows. This script reads a CSV of daily strategy returns, fetches the UTC
daily closes of the baseline instruments from OKX's public market data, and writes:

- the same CSV with one return column per instrument (``btc_return`` for BTC-USDT,
  ``btc_swap_return`` for BTC-USDT-SWAP), the close-to-close return of each UTC day;
- optionally a starting config for analyze_residual_edge.py: crypto calendar, the first
  instrument as primary baseline, all of them together as the sensitivity model, and
  data declarations left ``unknown`` for you to fill before reading the verdict.

It is the only part of this skill that uses the network: GET requests to OKX's public
candles endpoint, with no API key. The analyzer itself stays offline.
"""

from __future__ import annotations

import argparse
import csv
import json
import sys
from datetime import date, timedelta
from pathlib import Path
from typing import Callable

from okx_prices import fetch_okx_closes, is_okx_instrument

DEFAULT_INSTRUMENTS = ("BTC-USDT", "ETH-USDT")


class BaselineError(ValueError):
    """The strategy series or the baseline data cannot be aligned."""


def baseline_column(instrument: str) -> str:
    """btc_return for BTC-USDT, btc_swap_return for BTC-USDT-SWAP, btc_261225_return for
    a dated future."""
    parts = instrument.upper().split("-")
    suffix = [] if len(parts) == 2 else [parts[2].lower()]
    return "_".join([parts[0].lower(), *suffix, "return"])


def read_strategy_dates(path: Path, date_column: str) -> tuple[list[str], list[dict]]:
    try:
        handle = path.open(encoding="utf-8-sig", newline="")
    except OSError as exc:
        raise BaselineError(f"Cannot read CSV: {exc}") from exc
    with handle:
        reader = csv.DictReader(handle)
        if reader.fieldnames is None or date_column not in reader.fieldnames:
            raise BaselineError(f"CSV has no {date_column!r} column.")
        rows = list(reader)
    if not rows:
        raise BaselineError("CSV contains no data rows.")
    days = []
    for line, row in enumerate(rows, start=2):
        raw = (row.get(date_column) or "").strip()
        try:
            days.append(date.fromisoformat(raw).isoformat())
        except ValueError as exc:
            raise BaselineError(f"Invalid ISO date at CSV line {line}: {raw!r}") from exc
    if len(set(days)) != len(days):
        raise BaselineError("CSV contains duplicate dates.")
    return days, rows


def daily_returns(closes: dict[str, float], days: list[str]) -> dict[str, float]:
    """Close-to-close return of each UTC day: close(D) / close(D - 1) - 1."""
    out = {}
    for day in days:
        previous = (date.fromisoformat(day) - timedelta(days=1)).isoformat()
        if day in closes and previous in closes:
            out[day] = closes[day] / closes[previous] - 1
    return out


def build(
    strategy_csv: Path,
    output_csv: Path,
    instruments: list[str],
    *,
    date_column: str = "date",
    return_unit: str = "decimal",
    fetch: Callable[[str, str, str], dict[str, float]] | None = None,
) -> list[str]:
    """Write the strategy CSV with baseline columns; return the column names added.

    ``fetch(instrument, start, end)`` returns {day: close}; OKX by default.
    """
    fetch = fetch or fetch_okx_closes
    if not instruments:
        raise BaselineError("Give at least one baseline instrument.")
    for instrument in instruments:
        if not is_okx_instrument(instrument):
            raise BaselineError(f"{instrument!r} is not an OKX instrument such as BTC-USDT.")
    if return_unit not in ("decimal", "percent"):
        raise BaselineError("return_unit must be decimal or percent.")
    days, rows = read_strategy_dates(strategy_csv, date_column)
    columns = [baseline_column(instrument) for instrument in instruments]
    if len(set(columns)) != len(columns):
        raise BaselineError("Two instruments map to the same baseline column.")
    clash = sorted(set(columns) & set(rows[0]))
    if clash:
        raise BaselineError("The CSV already has columns named " + ", ".join(clash))

    start = (date.fromisoformat(min(days)) - timedelta(days=1)).isoformat()
    end = max(days)
    scale = 100.0 if return_unit == "percent" else 1.0
    series = {}
    for instrument, column in zip(instruments, columns):
        returns = daily_returns(fetch(instrument.upper(), start, end), days)
        missing = [day for day in days if day not in returns]
        if missing:
            shown = ", ".join(missing[:5]) + (" ..." if len(missing) > 5 else "")
            raise BaselineError(
                f"No OKX daily return for {instrument.upper()} on {len(missing)} dates: {shown}. "
                "The instrument may not have been listed yet, or the dates are not UTC days."
            )
        series[column] = returns

    output_csv.parent.mkdir(parents=True, exist_ok=True)
    with output_csv.open("w", encoding="utf-8", newline="") as handle:
        writer = csv.DictWriter(handle, fieldnames=[*rows[0], *columns])
        writer.writeheader()
        for day, row in zip(days, rows):
            writer.writerow(
                {**row, **{column: repr(series[column][day] * scale) for column in columns}}
            )
    return columns


def config_template(
    columns: list[str], *, strategy_column: str, date_column: str, return_unit: str
) -> dict:
    """A starting analyzer config. The declarations are yours to make: they are left
    ``unknown`` (the verdict stays REVIEW_REQUIRED until they are filled), except the
    universe, which a single-coin price baseline does not have."""
    sensitivity = (
        [
            {
                "name": "+".join(c.removesuffix("_return") for c in columns),
                "baseline_columns": columns,
            }
        ]
        if len(columns) > 1
        else []
    )
    return {
        "schema_version": "1.0",
        "date_column": date_column,
        "strategy_column": strategy_column,
        "return_unit": return_unit,
        "market": "crypto",
        "frequency": "daily",
        "primary_model": {
            "name": columns[0].removesuffix("_return"),
            "baseline_columns": [columns[0]],
        },
        "sensitivity_models": sensitivity,
        "data_declarations": {
            "baseline_selection": "unknown",
            "strategy_return_basis": "unknown",
            "baseline_return_basis": "unknown",
            "analysis_scope": "unknown",
            "universe_data": "not_applicable",
        },
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--strategy-csv", required=True, type=Path)
    parser.add_argument("--output-csv", required=True, type=Path)
    parser.add_argument(
        "--instruments",
        default=",".join(DEFAULT_INSTRUMENTS),
        help="Comma-separated OKX instruments (default: BTC-USDT,ETH-USDT)",
    )
    parser.add_argument("--date-column", default="date")
    parser.add_argument("--strategy-column", default="strategy_return")
    parser.add_argument(
        "--return-unit",
        choices=("decimal", "percent"),
        default="decimal",
        help="Unit of the strategy returns; the baseline columns are written in the same unit",
    )
    parser.add_argument(
        "--config-template", type=Path, help="Also write a starting analyzer config here"
    )
    args = parser.parse_args(argv)
    instruments = [item.strip() for item in args.instruments.split(",") if item.strip()]
    try:
        columns = build(
            args.strategy_csv,
            args.output_csv,
            instruments,
            date_column=args.date_column,
            return_unit=args.return_unit,
        )
    except ValueError as exc:  # BaselineError, or an OKX error response
        print(f"error: {exc}", file=sys.stderr)
        return 1
    except OSError as exc:  # network
        print(f"error: cannot fetch OKX closes: {exc}", file=sys.stderr)
        return 1
    print(f"Wrote {args.output_csv} with {', '.join(columns)}")
    if args.config_template:
        template = config_template(
            columns,
            strategy_column=args.strategy_column,
            date_column=args.date_column,
            return_unit=args.return_unit,
        )
        args.config_template.parent.mkdir(parents=True, exist_ok=True)
        args.config_template.write_text(json.dumps(template, indent=2) + "\n", encoding="utf-8")
        print(f"Wrote {args.config_template}: fill data_declarations before reading the verdict")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
