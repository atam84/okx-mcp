"""Crypto position sizer for OKX Spot pairs and linear perpetual swaps (okx-mcp adaptation).

Risk-based sizing: the loss at the stop, round-trip fees included, is a fixed
share of the account. For a perpetual swap the size is in contracts of
`contract value` (OKX ctVal) base units, long or short; for Spot it is in the
base asset, long only. The size is floored to the instrument's lot size and
checked against its minimum, the per-position and margin limits, and, for a
leveraged perpetual, against an estimate of the liquidation price: a
liquidation that would come before the stop makes the trade NO_TRADE.

Offline and stdlib-only: it reads its inputs from the command line (take lot
size, minimum size and contract value from okx-mcp's get_instrument) and only
writes report files. It sends nothing; `order_template` is a suggestion of
place_order arguments for after the pre-trade discipline gate returns GO.
"""

from __future__ import annotations

import argparse
import json
import math
import os
import re
import sys
from dataclasses import dataclass
from datetime import datetime
from decimal import ROUND_CEILING, ROUND_FLOOR, ROUND_HALF_UP, Decimal, localcontext
from fractions import Fraction

CENT = Decimal("0.01")
HUNDRED = Decimal(100)
INSTRUMENT_RE = re.compile(r"^[A-Z0-9]{1,20}-[A-Z0-9]{1,20}(-SWAP)?$")

# OKX regular-user taker fees per side, in percent; pass yours with --fee-pct.
DEFAULT_FEE_PCT = {"spot": Decimal("0.10"), "perpetual": Decimal("0.05")}
# A conservative maintenance margin rate for the liquidation estimate. OKX's
# tier-1 rate is about 0.4% for BTC and higher for smaller coins.
DEFAULT_MAINT_MARGIN_RATE = Decimal("0.01")


@dataclass
class CryptoSizingInputs:
    account_size: float
    instrument: str
    side: str
    entry: float
    lot_size: float
    stop: float | None = None
    atr: float | None = None
    atr_multiplier: float = 2.0
    risk_pct: float = 1.0
    contract_value: float | None = None
    min_size: float | None = None
    fee_pct: float | None = None
    leverage: float = 1.0
    max_leverage: float | None = None
    maint_margin_rate: float | None = None
    max_position_pct: float | None = None
    available_margin: float | None = None


def _dec(value: float | int) -> Decimal:
    """A user-facing number as an exact Decimal, without binary float noise."""
    return Decimal(str(value))


def _text(value: Decimal) -> str:
    """Plain decimal text (no exponent), trailing zeros removed."""
    text = format(value, "f")
    if "." in text:
        text = text.rstrip("0").rstrip(".")
    return text or "0"


def _money(value: Decimal) -> float:
    """Round half-up to cents, so a tie never understates risk."""
    return float(value.quantize(CENT, rounding=ROUND_HALF_UP))


def _pct(part: Decimal, whole: Decimal) -> float:
    return float((part / whole * HUNDRED).quantize(CENT, rounding=ROUND_HALF_UP))


def _lots(count: int, lot: Decimal) -> Decimal:
    with localcontext() as context:
        context.prec = len(str(count)) + len(lot.as_tuple().digits)
        return count * lot


def _affordable(budget: Decimal, cost: Decimal, lot: Decimal) -> Decimal:
    # Floor the exact ratio once, even for very small fractional lots.
    return _lots(Fraction(budget) // (Fraction(cost) * Fraction(lot)), lot)


def validate(inputs: CryptoSizingInputs) -> tuple[str, str]:
    """Check the inputs; return (instrument ID, market)."""
    numbers = {
        "account_size": inputs.account_size,
        "entry": inputs.entry,
        "lot_size": inputs.lot_size,
        "stop": inputs.stop,
        "atr": inputs.atr,
        "atr_multiplier": inputs.atr_multiplier,
        "risk_pct": inputs.risk_pct,
        "contract_value": inputs.contract_value,
        "min_size": inputs.min_size,
        "fee_pct": inputs.fee_pct,
        "leverage": inputs.leverage,
        "max_leverage": inputs.max_leverage,
        "maint_margin_rate": inputs.maint_margin_rate,
        "max_position_pct": inputs.max_position_pct,
        "available_margin": inputs.available_margin,
    }
    for name, value in numbers.items():
        if value is None:
            continue
        if (
            isinstance(value, bool)
            or not isinstance(value, (int, float))
            or not math.isfinite(value)
        ):
            raise ValueError(f"{name} must be a finite number")
    for name in ("account_size", "entry", "lot_size", "atr_multiplier", "risk_pct", "leverage"):
        if numbers[name] <= 0:
            raise ValueError(f"{name} must be positive")
    for name in ("stop", "atr", "contract_value", "max_leverage", "max_position_pct"):
        if numbers[name] is not None and numbers[name] <= 0:
            raise ValueError(f"{name} must be positive")
    for name in ("min_size", "fee_pct", "available_margin"):
        if numbers[name] is not None and numbers[name] < 0:
            raise ValueError(f"{name} must not be negative")
    if inputs.risk_pct > 10:
        raise ValueError("risk_pct is a percent of the account per trade; above 10 is refused")
    if inputs.fee_pct is not None and inputs.fee_pct >= 5:
        raise ValueError("fee_pct is a percent per side, e.g. 0.05; 5 or more is refused")
    if inputs.maint_margin_rate is not None and not 0 <= inputs.maint_margin_rate < 0.5:
        raise ValueError("maint_margin_rate is a fraction, e.g. 0.01 for 1%")

    instrument = str(inputs.instrument).strip().upper()
    if not INSTRUMENT_RE.match(instrument):
        raise ValueError(
            "instrument must be an OKX Spot pair (BTC-USDT) or perpetual swap (BTC-USDT-SWAP)"
        )
    market = "perpetual" if instrument.endswith("-SWAP") else "spot"
    if market == "perpetual" and not instrument.endswith(("-USDT-SWAP", "-USDC-SWAP")):
        raise ValueError("only linear USDT or USDC swaps are supported")
    side = inputs.side.strip().lower() if isinstance(inputs.side, str) else inputs.side
    if side not in ("long", "short"):
        raise ValueError("side must be long or short")
    if side == "short" and market == "spot":
        raise ValueError("a Spot pair cannot be shorted; size its perpetual swap instead")
    if market == "perpetual" and inputs.contract_value is None:
        raise ValueError(
            "a perpetual swap needs --contract-value (get_instrument's contract_value)"
        )
    if market == "spot":
        if inputs.contract_value is not None:
            raise ValueError("--contract-value applies to perpetual swaps only")
        if inputs.leverage != 1 or inputs.max_leverage is not None:
            raise ValueError("Spot has no leverage; --leverage and --max-leverage apply to swaps")
    if (inputs.stop is None) == (inputs.atr is None):
        raise ValueError("give exactly one of --stop or --atr")
    if inputs.stop is not None:
        if side == "long" and inputs.stop >= inputs.entry:
            raise ValueError("for a long the stop must be below the entry")
        if side == "short" and inputs.stop <= inputs.entry:
            raise ValueError("for a short the stop must be above the entry")
    return instrument, market


def liquidation_price(entry: Decimal, leverage: Decimal, mmr: Decimal, side: str) -> Decimal:
    """Estimated liquidation price of an isolated-margin linear position.

    Margin is entry/leverage per unit; liquidation comes when margin plus the
    unrealized P&L falls to the maintenance margin (mmr x price). Fees and
    funding are ignored, and cross margin, backed by the whole account, is
    usually liquidated further away: OKX reports the real price (liqPx) once
    the position is open.
    """
    if side == "long":
        return entry * (1 - 1 / leverage) / (1 - mmr)
    return entry * (1 + 1 / leverage) / (1 + mmr)


def max_leverage_before_stop(entry: Decimal, stop: Decimal, mmr: Decimal, side: str) -> Decimal:
    """The leverage at which the estimated liquidation reaches the stop."""
    if side == "long":
        gap = entry - stop * (1 - mmr)
    else:
        gap = stop * (1 + mmr) - entry
    return Decimal("Infinity") if gap <= 0 else entry / gap


def calculate(inputs: CryptoSizingInputs) -> dict:
    """Size the position and return the full report."""
    instrument, market = validate(inputs)
    side = inputs.side.strip().lower()
    account, entry, lot = _dec(inputs.account_size), _dec(inputs.entry), _dec(inputs.lot_size)
    min_size = _dec(inputs.min_size) if inputs.min_size is not None else lot
    unit_value = _dec(inputs.contract_value) if market == "perpetual" else Decimal(1)
    fee_pct = _dec(inputs.fee_pct) if inputs.fee_pct is not None else DEFAULT_FEE_PCT[market]
    leverage = _dec(inputs.leverage)
    mmr = (
        _dec(inputs.maint_margin_rate)
        if inputs.maint_margin_rate is not None
        else DEFAULT_MAINT_MARGIN_RATE
    )
    warnings: list[str] = []

    if inputs.stop is not None:
        stop = _dec(inputs.stop)
        stop_source = "given"
    else:
        distance = _dec(inputs.atr) * _dec(inputs.atr_multiplier)
        stop = entry - distance if side == "long" else entry + distance
        stop_source = "atr"
        if stop <= 0:
            raise ValueError("the ATR stop falls at or below zero; lower --atr-multiplier")

    risk_budget = account * _dec(inputs.risk_pct) / HUNDRED
    # The loss at the stop per unit of size (one contract, or one base unit),
    # plus a taker fee on the entry and on the exit at the stop.
    price_loss = abs(entry - stop) * unit_value
    fees = fee_pct / HUNDRED * (entry + stop) * unit_value
    risk_per_unit = price_loss + fees
    notional_per_unit = entry * unit_value

    constraints: list[dict] = []
    candidates = {"risk_budget": _affordable(risk_budget, risk_per_unit, lot)}
    if inputs.max_position_pct is not None:
        max_notional = account * _dec(inputs.max_position_pct) / HUNDRED
        candidates["max_position_pct"] = _affordable(max_notional, notional_per_unit, lot)
        constraints.append({"type": "max_position_pct", "limit": inputs.max_position_pct})
    if inputs.available_margin is not None:
        # Spot pays the whole notional; a perpetual posts notional / leverage.
        buying_power = _dec(inputs.available_margin) * (leverage if market == "perpetual" else 1)
        candidates["available_margin"] = _affordable(buying_power, notional_per_unit, lot)
        constraints.append({"type": "available_margin", "limit": inputs.available_margin})
    size = min(candidates.values())
    binding = None
    for constraint in constraints:
        constraint["max_size"] = _text(candidates[constraint["type"]])
        constraint["binding"] = (
            candidates[constraint["type"]] == size and size < candidates["risk_budget"]
        )
        if constraint["binding"]:
            binding = constraint["type"]

    status = "SIZED"
    reasons: list[str] = []
    if size < min_size or size <= 0:
        status = "NO_TRADE"
        minimum = _lots(max(1, math.ceil(Fraction(min_size) / Fraction(lot))), lot)
        min_risk = minimum * risk_per_unit
        reasons.append(
            f"the size ({_text(size)}) is below the minimum order size ({_text(minimum)}); "
            f"the minimum would risk {_money(min_risk):.2f}, {_pct(min_risk, account):.2f}% of the account"
        )

    report: dict = {
        "schema_version": "1.0",
        "mode": "crypto",
        "sizing_status": status,
        "instrument": instrument,
        "market": market,
        "side": side,
        "parameters": {
            "account_size": inputs.account_size,
            "entry_price": inputs.entry,
            "stop_price": float(stop),
            "stop_source": stop_source,
            "risk_pct": inputs.risk_pct,
            "lot_size": inputs.lot_size,
            "min_size": float(min_size),
            "contract_value": inputs.contract_value,
            "fee_pct_per_side": float(fee_pct),
            "leverage": inputs.leverage if market == "perpetual" else None,
            "maint_margin_rate": float(mmr) if market == "perpetual" else None,
        },
        "size": _text(size),
        "size_unit": "contracts" if market == "perpetual" else "base",
        "base_quantity": _text(size * unit_value),
        "risk_budget": _money(risk_budget),
        "risk_per_unit": float(risk_per_unit),
        "stop_distance_pct": _pct(abs(entry - stop), entry),
        "notional": _money(size * notional_per_unit),
        "final_risk": _money(size * risk_per_unit),
        "final_risk_pct": _pct(size * risk_per_unit, account),
        "fees_in_risk": _money(size * fees),
        "constraints_applied": constraints,
        "binding_constraint": binding,
        "reasons": reasons,
        "warnings": warnings,
    }

    if market == "perpetual":
        liq = liquidation_price(entry, leverage, mmr, side)
        safe_leverage = max_leverage_before_stop(entry, stop, mmr, side)
        report["margin_required"] = _money(size * notional_per_unit / leverage)
        report["estimated_liquidation_price"] = (
            float(liq.quantize(CENT, rounding=ROUND_FLOOR if side == "short" else ROUND_CEILING))
            if liq > 0
            else None
        )
        report["liquidation_distance_pct"] = _pct(abs(entry - liq), entry) if liq > 0 else None
        report["max_leverage_before_stop"] = (
            None
            if safe_leverage.is_infinite()
            else float(safe_leverage.quantize(CENT, ROUND_FLOOR))
        )
        required = leverage * (abs(entry - stop) + mmr * stop)
        if required >= entry:
            timing = "reaches" if required == entry else "comes before"
            status = report["sizing_status"] = "NO_TRADE"
            reasons.append(
                f"at {_text(leverage)}x the estimated liquidation ({report['estimated_liquidation_price']}) "
                f"{timing} the stop ({_text(stop)}); use less than "
                f"{report['max_leverage_before_stop']}x"
            )
        elif 2 * required > entry:
            warnings.append(
                f"the estimated liquidation is close to the stop: {_text(leverage)}x is over half of "
                f"the {report['max_leverage_before_stop']}x limit; slippage or funding could reach it first"
            )
        if inputs.max_leverage is not None and leverage > _dec(inputs.max_leverage):
            status = report["sizing_status"] = "NO_TRADE"
            reasons.append(
                f"{_text(leverage)}x exceeds the instrument's maximum ({inputs.max_leverage}x)"
            )
        warnings.append(
            "the liquidation price is an isolated-margin estimate; check liqPx in get_positions once open"
        )
    else:
        report["margin_required"] = report["notional"]

    if status == "SIZED":
        report["order_template"] = {
            "instrument": instrument,
            "side": "buy" if side == "long" else "sell",
            "order_type": "limit",
            "size": report["size"],
            "price": _text(entry),
            "stop_loss_trigger_price": _text(stop),
            "note": "not sent: pass to okx-mcp place_order only after the pre-trade discipline gate "
            "returns GO; in long/short position mode add position_side",
        }
    return report


def generate_markdown_report(report: dict) -> str:
    p = report["parameters"]
    unit = report["size_unit"]
    lines = [
        "# Crypto Position Sizing",
        f"**Generated:** {datetime.now().strftime('%Y-%m-%d %H:%M:%S')}",
        f"**Instrument:** {report['instrument']} ({report['market']}, {report['side']})",
        f"**Status:** {report['sizing_status']}",
        "",
        "| Item | Value |",
        "|------|-------|",
        f"| Entry / stop | {p['entry_price']} / {p['stop_price']} ({report['stop_distance_pct']}%) |",
        f"| Risk budget | {report['risk_budget']:.2f} ({p['risk_pct']}% of {p['account_size']}) |",
        f"| Size | {report['size']} {unit} ({report['base_quantity']} base) |",
        f"| Notional | {report['notional']:.2f} |",
        f"| Margin required | {report['margin_required']:.2f} |",
        f"| Risk at stop, fees included | {report['final_risk']:.2f} ({report['final_risk_pct']}%) |",
    ]
    if report["market"] == "perpetual":
        lines += [
            f"| Leverage | {p['leverage']}x (liquidation before the stop above "
            f"{report['max_leverage_before_stop']}x) |",
            f"| Estimated liquidation | {report['estimated_liquidation_price']} "
            f"({report['liquidation_distance_pct']}% away) |",
        ]
    if report.get("binding_constraint"):
        lines.append(f"| Binding constraint | {report['binding_constraint']} |")
    for title, items in (("Reasons", report["reasons"]), ("Warnings", report["warnings"])):
        if items:
            lines += ["", f"## {title}", ""] + [f"- {item}" for item in items]
    if report.get("order_template"):
        lines += [
            "",
            "## Order template (not sent)",
            "",
            "```json",
            json.dumps(report["order_template"], indent=2),
            "```",
        ]
    return "\n".join(lines) + "\n"


def _finite(value: str) -> float:
    try:
        number = float(value)
    except ValueError:
        raise argparse.ArgumentTypeError(f"invalid number: {value!r}") from None
    if not math.isfinite(number):
        raise argparse.ArgumentTypeError(f"{value!r} must be a finite number")
    return number


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Risk-based size for an OKX Spot pair or perpetual swap (offline; sends nothing)"
    )
    parser.add_argument(
        "--account-size",
        type=_finite,
        required=True,
        help="Account equity in the quote currency (USDT)",
    )
    parser.add_argument(
        "--instrument", required=True, help="OKX instrument: BTC-USDT or BTC-USDT-SWAP"
    )
    parser.add_argument("--side", required=True, choices=["long", "short"])
    parser.add_argument("--entry", type=_finite, required=True, help="Entry price")
    parser.add_argument("--stop", type=_finite, help="Stop-loss price")
    parser.add_argument("--atr", type=_finite, help="ATR, to set the stop at --atr-multiplier ATRs")
    parser.add_argument("--atr-multiplier", type=_finite, default=2.0)
    parser.add_argument(
        "--risk-pct", type=_finite, default=1.0, help="Risk per trade, %% of account"
    )
    parser.add_argument(
        "--lot-size",
        type=_finite,
        required=True,
        help="get_instrument lot_size (contracts for swaps, base asset for Spot)",
    )
    parser.add_argument(
        "--min-size", type=_finite, help="get_instrument min_size (default: lot size)"
    )
    parser.add_argument(
        "--contract-value",
        type=_finite,
        help="Perpetuals: get_instrument contract_value (OKX ctVal)",
    )
    parser.add_argument(
        "--fee-pct", type=_finite, help="Taker fee per side in %% (default 0.10 Spot, 0.05 swaps)"
    )
    parser.add_argument(
        "--leverage",
        type=_finite,
        default=1.0,
        help="Perpetuals: the leverage set on OKX for this instrument (default 1)",
    )
    parser.add_argument("--max-leverage", type=_finite, help="get_instrument max_leverage")
    parser.add_argument(
        "--maint-margin-rate",
        type=_finite,
        help="Maintenance margin rate as a fraction (default 0.01)",
    )
    parser.add_argument(
        "--max-position-pct", type=_finite, help="Largest notional as %% of the account"
    )
    parser.add_argument(
        "--available-margin",
        type=_finite,
        help="Available USDT for this position (get_trading_balances)",
    )
    parser.add_argument("--output-dir", default="reports/")
    return parser


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    inputs = CryptoSizingInputs(
        account_size=args.account_size,
        instrument=args.instrument,
        side=args.side,
        entry=args.entry,
        lot_size=args.lot_size,
        stop=args.stop,
        atr=args.atr,
        atr_multiplier=args.atr_multiplier,
        risk_pct=args.risk_pct,
        contract_value=args.contract_value,
        min_size=args.min_size,
        fee_pct=args.fee_pct,
        leverage=args.leverage,
        max_leverage=args.max_leverage,
        maint_margin_rate=args.maint_margin_rate,
        max_position_pct=args.max_position_pct,
        available_margin=args.available_margin,
    )
    try:
        report = calculate(inputs)
    except ValueError as exc:
        print(f"Error: {exc}", file=sys.stderr)
        return 1
    os.makedirs(args.output_dir, exist_ok=True)
    stamp = datetime.now().strftime("%Y-%m-%d_%H%M%S")
    json_path = os.path.join(args.output_dir, f"crypto_position_sizer_{stamp}.json")
    md_path = os.path.join(args.output_dir, f"crypto_position_sizer_{stamp}.md")
    with open(json_path, "w", encoding="utf-8") as f:
        json.dump(report, f, indent=2)
    with open(md_path, "w", encoding="utf-8") as f:
        f.write(generate_markdown_report(report))
    print(f"JSON report: {json_path}\nMarkdown report: {md_path}")
    print(
        f"\n{report['sizing_status']}: {report['size']} {report['size_unit']} {report['instrument']} "
        f"({report['side']}), risk {report['final_risk']:.2f} ({report['final_risk_pct']}%)"
    )
    for reason in report["reasons"]:
        print(f"- {reason}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
