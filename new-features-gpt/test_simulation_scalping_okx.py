"""Offline reference cases for scan_spot_liquidity."""

import json
import runpy
import sys
from pathlib import Path

import pytest

SCRIPT = Path(__file__).with_name("simulation_scalping_okx.py")


@pytest.fixture
def simulate(monkeypatch, capsys):
    def run(*args):
        monkeypatch.setattr(sys, "argv", [str(SCRIPT), *args])
        runpy.run_path(str(SCRIPT), run_name="__main__")
        return capsys.readouterr().out

    return run


@pytest.mark.parametrize(
    "size, accepted",
    [("100", {"BTC", "ETH", "SOL"}), ("500", {"BTC", "SOL"}), ("2000", set())],
)
def test_liquidity_reference(simulate, size, accepted):
    lines = simulate("--taille", size).splitlines()
    for symbol, spread, level in [
        ("BTC", "0.0219", "5952.05"),
        ("ETH", "0.0669", "914.47"),
        ("SOL", "1.7414", "6003.23"),
    ]:
        row = next(line for line in lines if line.startswith(symbol + "-USDT "))
        assert row.split()[2:4] == [spread, level]
        assert row.endswith("à étudier" if symbol in accepted else "rejet : niveau 1")


@pytest.mark.parametrize(
    "args",
    [
        ("--actualiser", "--paires", "BTC-USDT-SWAP"),
        ("--actualiser", "--taille", "0"),
        ("--actualiser", "--spread-max", "NaN"),
    ],
)
def test_invalid_input_precedes_network(simulate, args, monkeypatch):
    monkeypatch.setattr("urllib.request.urlopen", lambda *a, **kw: pytest.fail("network access"))
    with pytest.raises(SystemExit) as exc:
        simulate(*args)
    assert exc.value.code == 2


@pytest.mark.parametrize("case", ["empty", "duplicate", "crossed", "missing_size"])
def test_no_fallback_to_examples(simulate, tmp_path, capsys, case):
    row = runpy.run_path(str(SCRIPT))["RELEVES"][0]
    rows = {
        "empty": [],
        "duplicate": [row, row],
        "crossed": [dict(row, bidPx=row["askPx"])],
        "missing_size": [dict(row, askSz="")],
    }[case]
    path = tmp_path / "tickers.json"
    path.write_text(json.dumps({"code": "0", "data": rows}), encoding="utf-8")
    with pytest.raises(SystemExit) as exc:
        simulate("--json", str(path))
    assert exc.value.code == 2
    assert "à étudier" not in capsys.readouterr().out
