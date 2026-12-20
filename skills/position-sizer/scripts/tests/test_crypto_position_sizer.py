"""Crypto position sizer (okx-mcp adaptation): OKX Spot and linear perpetuals."""

from __future__ import annotations

import dataclasses
import inspect
import json
from decimal import Decimal

import crypto_position_sizer as sizer
import pytest
from crypto_position_sizer import CryptoSizingInputs, calculate


def perp(**overrides) -> CryptoSizingInputs:
    base = dict(
        account_size=10_000.0,
        instrument="BTC-USDT-SWAP",
        side="short",
        entry=78_000.0,
        stop=80_000.0,
        lot_size=0.01,
        contract_value=0.01,
        leverage=5.0,
    )
    return CryptoSizingInputs(**{**base, **overrides})


def spot(**overrides) -> CryptoSizingInputs:
    base = dict(
        account_size=10_000.0,
        instrument="ETH-USDT",
        side="long",
        entry=2_000.0,
        stop=1_900.0,
        lot_size=0.000001,
        min_size=0.0001,
    )
    return CryptoSizingInputs(**{**base, **overrides})


def test_perpetual_short_is_sized_in_contracts_with_fees_in_the_risk():
    r = calculate(perp())
    # Per contract: 2000 * 0.01 at the stop + 0.05% * (78000 + 80000) * 0.01 in fees = 20.79.
    assert r["sizing_status"] == "SIZED" and r["market"] == "perpetual"
    assert r["risk_per_unit"] == 20.79 and r["size"] == "4.81" and r["size_unit"] == "contracts"
    assert r["base_quantity"] == "0.0481"
    assert r["final_risk"] <= 100.0 and r["final_risk_pct"] == 1.0
    assert (r["notional"], r["margin_required"], r["fees_in_risk"]) == (3751.8, 750.36, 3.8)
    # Isolated estimate: 78000 * (1 + 1/5) / (1 + 0.01), rounded toward the entry.
    assert r["estimated_liquidation_price"] == 92673.26
    assert r["max_leverage_before_stop"] == 27.85
    assert r["order_template"] == {
        "instrument": "BTC-USDT-SWAP",
        "side": "sell",
        "order_type": "limit",
        "size": "4.81",
        "price": "78000",
        "stop_loss_trigger_price": "80000",
        "note": r["order_template"]["note"],
    }
    assert "not sent" in r["order_template"]["note"]


def test_perpetual_long_liquidates_below_entry():
    r = calculate(perp(side="long", stop=76_000.0, leverage=10.0))
    expected = Decimal(78_000) * (1 - Decimal("0.1")) / Decimal("0.99")
    assert r["estimated_liquidation_price"] == float(
        expected.quantize(Decimal("0.01"), rounding="ROUND_CEILING")
    )
    assert r["estimated_liquidation_price"] < 76_000 and r["order_template"]["side"] == "buy"
    # At 1x a long has no liquidation price (ignoring fees and funding).
    assert (
        calculate(perp(side="long", stop=76_000.0, leverage=1.0))["estimated_liquidation_price"]
        is None
    )


def test_liquidation_before_the_stop_is_no_trade():
    r = calculate(perp(leverage=30.0))
    assert r["sizing_status"] == "NO_TRADE" and "order_template" not in r
    assert "comes before the stop" in r["reasons"][0] and "27.85x" in r["reasons"][0]
    close = calculate(perp(leverage=20.0))
    assert close["sizing_status"] == "SIZED"
    assert any("close to the stop" in w for w in close["warnings"])
    capped = calculate(perp(leverage=20.0, max_leverage=10.0))
    assert capped["sizing_status"] == "NO_TRADE" and "maximum (10.0x)" in capped["reasons"][0]


def test_spot_long_is_sized_in_the_base_asset():
    r = calculate(spot())
    # Per ETH: 100 at the stop + 0.10% * (2000 + 1900) = 103.9; 100 / 103.9 = 0.962464 ETH.
    assert r["risk_per_unit"] == 103.9 and r["size"] == "0.962463" and r["size_unit"] == "base"
    assert r["margin_required"] == r["notional"] == 1924.93
    assert "estimated_liquidation_price" not in r and r["parameters"]["leverage"] is None


def test_below_the_minimum_order_size_is_no_trade():
    r = calculate(perp(account_size=100.0, lot_size=1.0, contract_value=0.1))
    assert r["sizing_status"] == "NO_TRADE" and r["size"] == "0"
    assert "below the minimum order size (1)" in r["reasons"][0]


def test_position_and_margin_limits():
    by_position = calculate(perp(stop=78_500.0, max_position_pct=50.0))
    # 50% of 10000 is 5000 notional: 5000 / (78000 * 0.01) = 6.41 contracts.
    assert by_position["size"] == "6.41" and by_position["binding_constraint"] == "max_position_pct"
    by_margin = calculate(perp(stop=78_500.0, available_margin=500.0, leverage=2.0))
    # 500 margin at 2x buys 1000 notional: 1.28 contracts.
    assert by_margin["size"] == "1.28" and by_margin["binding_constraint"] == "available_margin"
    spot_cash = calculate(spot(available_margin=500.0))
    assert spot_cash["size"] == "0.25" and spot_cash["binding_constraint"] == "available_margin"


def test_atr_stop_follows_the_side():
    short = calculate(perp(stop=None, atr=500.0, atr_multiplier=2.0))
    assert (
        short["parameters"]["stop_price"] == 79_000.0
        and short["parameters"]["stop_source"] == "atr"
    )
    long = calculate(spot(stop=None, atr=40.0, atr_multiplier=1.5))
    assert long["parameters"]["stop_price"] == 1_940.0


@pytest.mark.parametrize(
    "inputs, message",
    [
        (spot(side="short", stop=2_100.0), "cannot be shorted"),
        (perp(stop=77_000.0), "above the entry"),
        (perp(side="long"), "below the entry"),
        (perp(contract_value=None), "--contract-value"),
        (spot(contract_value=1.0), "perpetual swaps only"),
        (spot(leverage=3.0), "Spot has no leverage"),
        (perp(entry=float("nan")), "finite"),
        (perp(lot_size=0.0), "lot_size must be positive"),
        (perp(atr=100.0), "exactly one of --stop or --atr"),
        (perp(risk_pct=25.0), "above 10"),
        (perp(fee_pct=5.0), "per side"),
        (perp(instrument="BTC/USDT"), "OKX Spot pair"),
        (perp(instrument="BTC-USDT-261225"), "OKX Spot pair"),
        (perp(side="sideways"), "long or short"),
        (spot(stop=None, atr=1500.0, atr_multiplier=2.0), "at or below zero"),
    ],
)
def test_invalid_inputs_are_refused(inputs, message):
    with pytest.raises(ValueError, match=message):
        calculate(inputs)


def test_cli_writes_reports(tmp_path, capsys):
    code = sizer.main(
        [
            "--account-size",
            "10000",
            "--instrument",
            "btc-usdt-swap",
            "--side",
            "short",
            "--entry",
            "78000",
            "--stop",
            "80000",
            "--lot-size",
            "0.01",
            "--contract-value",
            "0.01",
            "--leverage",
            "5",
            "--output-dir",
            str(tmp_path),
        ]
    )
    assert code == 0
    data = json.loads(next(tmp_path.glob("*.json")).read_text(encoding="utf-8"))
    assert data["instrument"] == "BTC-USDT-SWAP" and data["size"] == "4.81"
    md = next(tmp_path.glob("*.md")).read_text(encoding="utf-8")
    assert "Order template (not sent)" in md and "92673.26" in md
    assert "SIZED: 4.81 contracts" in capsys.readouterr().out
    assert (
        sizer.main(
            [
                "--account-size",
                "10000",
                "--instrument",
                "BTC-USDT",
                "--side",
                "short",
                "--entry",
                "1",
                "--stop",
                "2",
                "--lot-size",
                "1",
                "--output-dir",
                str(tmp_path),
            ]
        )
        == 1
    )


def test_the_sizer_is_offline_and_sends_nothing():
    source = inspect.getsource(sizer)
    for forbidden in ("urllib", "requests", "http.client", "socket", "subprocess", "api/v5"):
        assert forbidden not in source, forbidden
    # Equity sizing is untouched: the original module keeps its share-based contract.
    import position_sizer

    assert "final_recommended_shares" in inspect.getsource(position_sizer)
    assert {f.name for f in dataclasses.fields(position_sizer.SizingParameters)} >= {
        "fractional_shares"
    }


@pytest.mark.parametrize("instrument", ["BTC-SWAP", "BTC-USD-SWAP", "BTC-EUR-SWAP"])
def test_unsupported_contract_model(instrument):
    with pytest.raises(ValueError, match="linear"):
        calculate(perp(instrument=instrument))


@pytest.mark.parametrize("minimum, expected, risk", [(0, 1, 10), (1.1, 2, 20)])
def test_minimum_risk_uses_first_positive_tradable_lot(minimum, expected, risk):
    result = calculate(spot(account_size=100, entry=100, stop=90, lot_size=1,
                            min_size=minimum, fee_pct=0))
    assert "order_template" not in result
    assert f"minimum order size ({expected})" in result["reasons"][0]
    assert f"risk {risk}.00," in result["reasons"][0]
    assert result["parameters"]["min_size"] == minimum


def test_fractional_lot_cannot_round_up_past_budget():
    result = calculate(spot(account_size=100, entry=10, stop=4, lot_size=1e-28, fee_pct=0))
    assert result["size"] == "0.1" + "6" * 27


@pytest.mark.parametrize("side,stop", [("long", 8), ("short", 10)])
def test_liquidation_at_stop_excludes_template(side, stop):
    for lev in (8.99, 9, 9.01):
        result = calculate(perp(entry=9, stop=stop, side=side, leverage=lev,
                                maint_margin_rate=0, fee_pct=0))
        assert result["max_leverage_before_stop"] == 9
        assert ("order_template" in result) == (lev < 9)


def test_largest_lot_within_three_budgets_in_integer_millionths():
    # One lot is 0.25 contracts of 0.04 base units = 0.01 base.
    for side, stop in (("long", 96), ("short", 104)):
        for bps in (0, 5, 10):
            loss = 4 * 10_000 + (100 + stop) * bps
            for cap in (10, 100, 200):
                for margin in (0, 1, 14, 25):
                    r = calculate(perp(instrument="BTC-USDC-SWAP", account_size=100, entry=100,
                                       stop=stop, side=side, contract_value=0.04, leverage=2,
                                       fee_pct=bps / 100, lot_size=0.25,
                                       max_position_pct=cap, available_margin=margin))
                    # Each lot consumes one unit of notional and half a unit of margin.
                    lots = min(1_000_000 // loss, cap, 2 * margin)
                    assert Decimal(r["size"]) * 4 == lots
                    assert Decimal(r["base_quantity"]) * 100 == lots
                    assert ("order_template" in r) == (lots > 0)
