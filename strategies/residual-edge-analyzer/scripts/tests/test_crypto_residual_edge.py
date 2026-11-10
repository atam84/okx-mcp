"""Crypto residual edge (okx-mcp adaptation): a 365-day calendar, calendar checks, and
BTC/ETH baselines built from OKX daily closes. OKX is replaced by a fake fetcher."""

from __future__ import annotations

import csv
import inspect
import json
from datetime import date, timedelta
from pathlib import Path

import build_crypto_baselines as builder
import okx_prices
import pytest

START = date(2025, 1, 1)
DAYS = 200
NOISE = [-0.0006, -0.0002, 0.0002, 0.0006]


def btc_return(i: int) -> float:
    return ((i % 13) - 6) * 0.004


def eth_return(i: int) -> float:
    return 0.5 * btc_return(i) + ((i * 5 % 17) - 8) * 0.002


def closes(returns, first: float) -> dict[str, float]:
    """Closes from the day before START, so that every strategy day has a return."""
    prices = {(START - timedelta(days=1)).isoformat(): first}
    price = first
    for i in range(DAYS):
        price *= 1 + returns(i)
        prices[(START + timedelta(days=i)).isoformat()] = price
    return prices


FAKE_OKX = {"BTC-USDT": closes(btc_return, 50_000.0), "ETH-USDT": closes(eth_return, 3_000.0)}


def fake_fetch(instrument, start, end):
    assert start == (START - timedelta(days=1)).isoformat()
    return {day: px for day, px in FAKE_OKX[instrument].items() if start <= day <= end}


def write_strategy(path: Path, strategy, *, skip=()) -> Path:
    with path.open("w", encoding="utf-8", newline="") as handle:
        writer = csv.writer(handle)
        writer.writerow(["date", "strategy_return"])
        for i in range(DAYS):
            if i not in skip:
                writer.writerow([(START + timedelta(days=i)).isoformat(), strategy(i)])
    return path


def declared(template: dict) -> dict:
    return {
        **template,
        "data_declarations": {
            "baseline_selection": "predeclared",
            "strategy_return_basis": "net",
            "baseline_return_basis": "net",
            "analysis_scope": "out_of_sample",
            "universe_data": "not_applicable",
        },
    }


def run_case(tmp_path, analyzer_module, strategy, *, skip=(), config_changes=None):
    source = write_strategy(tmp_path / "strategy.csv", strategy, skip=skip)
    merged = tmp_path / "merged.csv"
    columns = builder.build(source, merged, ["BTC-USDT", "ETH-USDT"], fetch=fake_fetch)
    template = builder.config_template(
        columns, strategy_column="strategy_return", date_column="date", return_unit="decimal"
    )
    config = {**declared(template), **(config_changes or {})}
    config_path = tmp_path / "config.json"
    config_path.write_text(json.dumps(config), encoding="utf-8")
    return analyzer_module.analyze(merged, config_path)


# --- Baselines from OKX -----------------------------------------------------------


def test_builder_adds_close_to_close_btc_and_eth_returns(tmp_path):
    source = write_strategy(tmp_path / "s.csv", lambda i: 0.001)
    merged = tmp_path / "out" / "merged.csv"
    columns = builder.build(source, merged, ["btc-usdt", "ETH-USDT"], fetch=fake_fetch)
    assert columns == ["btc_return", "eth_return"]
    with merged.open(encoding="utf-8") as handle:
        rows = list(csv.DictReader(handle))
    assert len(rows) == DAYS and list(rows[0]) == ["date", "strategy_return", *columns]
    for i in (0, 1, 57, DAYS - 1):
        assert float(rows[i]["btc_return"]) == pytest.approx(btc_return(i), abs=1e-12)
        assert float(rows[i]["eth_return"]) == pytest.approx(eth_return(i), abs=1e-12)


def test_builder_writes_percent_when_the_strategy_is_in_percent(tmp_path):
    source = write_strategy(tmp_path / "s.csv", lambda i: 0.1)
    merged = tmp_path / "merged.csv"
    builder.build(source, merged, ["BTC-USDT"], fetch=fake_fetch, return_unit="percent")
    with merged.open(encoding="utf-8") as handle:
        first = next(csv.DictReader(handle))
    assert float(first["btc_return"]) == pytest.approx(btc_return(0) * 100)


@pytest.mark.parametrize(
    "instrument, column",
    [
        ("BTC-USDT", "btc_return"),
        ("BTC-USDT-SWAP", "btc_swap_return"),
        ("BTC-USD-261225", "btc_261225_return"),
    ],
)
def test_baseline_column_names(instrument, column):
    assert builder.baseline_column(instrument) == column


def test_builder_refuses_what_it_cannot_align(tmp_path):
    source = write_strategy(tmp_path / "s.csv", lambda i: 0.0)
    out = tmp_path / "m.csv"
    with pytest.raises(builder.BaselineError, match="not an OKX instrument"):
        builder.build(source, out, ["AAPL"], fetch=fake_fetch)

    def listed_late(instrument, start, end):
        return {d: p for d, p in fake_fetch(instrument, start, end).items() if d >= "2025-03-01"}

    with pytest.raises(builder.BaselineError, match="No OKX daily return for BTC-USDT on 60 dates"):
        builder.build(source, out, ["BTC-USDT"], fetch=listed_late)
    assert not out.exists()

    clash = tmp_path / "clash.csv"
    clash.write_text("date,strategy_return,btc_return\n2025-01-01,0,0\n", encoding="utf-8")
    with pytest.raises(builder.BaselineError, match="already has columns named btc_return"):
        builder.build(clash, out, ["BTC-USDT"], fetch=fake_fetch)


def test_config_template_is_valid_and_leaves_declarations_to_the_user(tmp_path, analyzer_module):
    template = builder.config_template(
        ["btc_return", "eth_return"],
        strategy_column="strategy_return",
        date_column="date",
        return_unit="decimal",
    )
    assert template["market"] == "crypto" and template["primary_model"]["name"] == "btc"
    assert template["sensitivity_models"] == [
        {"name": "btc+eth", "baseline_columns": ["btc_return", "eth_return"]}
    ]
    path = tmp_path / "c.json"
    path.write_text(json.dumps(template), encoding="utf-8")
    config = analyzer_module.load_config(path)
    assert config["annualization_factor"] == 365 and config["rolling_window"] == 91

    source = write_strategy(tmp_path / "s.csv", lambda i: 0.002 + 0.8 * btc_return(i))
    merged = tmp_path / "m.csv"
    builder.build(source, merged, ["BTC-USDT", "ETH-USDT"], fetch=fake_fetch)
    report = analyzer_module.analyze(merged, path)
    # Undeclared provenance: never decision-grade until the user fills it in.
    assert report["verdict"]["decision_eligibility"] == "REVIEW_REQUIRED"


# --- Beta or edge -----------------------------------------------------------------


def test_a_leveraged_btc_bet_is_baseline_explained(tmp_path, analyzer_module):
    report = run_case(tmp_path, analyzer_module, lambda i: 1.5 * btc_return(i) + NOISE[i % 4])
    primary = report["models"][0]
    assert primary["name"] == "btc" and primary["r_squared"] > 0.99
    assert primary["coefficients"][1]["estimate"] == pytest.approx(1.5, abs=0.01)
    assert report["verdict"]["status"] == "BASELINE_EXPLAINED"


def test_an_edge_beyond_btc_is_found(tmp_path, analyzer_module):
    report = run_case(
        tmp_path, analyzer_module, lambda i: 0.002 + 0.8 * btc_return(i) + NOISE[i % 4]
    )
    assert report["verdict"]["status"] == "RESIDUAL_EDGE"
    assert report["verdict"]["decision_eligibility"] == "ELIGIBLE"
    alpha = report["models"][0]["alpha"]["annualized_arithmetic"]
    # 0.2% a day over 365 days, not 252.
    assert alpha == pytest.approx(0.002 * 365, rel=0.02)
    assert report["data"]["market"] == "crypto"
    assert not any(w["id"].startswith("CRYPTO_") for w in report["warnings"])


# --- Calendar ---------------------------------------------------------------------


def test_missing_days_in_a_crypto_series_block_a_decision(tmp_path, analyzer_module):
    weekends = {i for i in range(DAYS) if (START + timedelta(days=i)).weekday() >= 5}
    report = run_case(
        tmp_path, analyzer_module, lambda i: 0.002 + 0.8 * btc_return(i), skip=weekends
    )
    gaps = [w for w in report["warnings"] if w["id"] == "CRYPTO_CALENDAR_GAPS"]
    assert gaps and gaps[0]["severity"] == "high"
    kept = [i for i in range(DAYS) if i not in weekends]
    missing = kept[-1] - kept[0] + 1 - len(kept)  # weekends inside the period
    assert f"{missing} calendar days are missing" in gaps[0]["message"]
    assert report["verdict"]["decision_eligibility"] == "REVIEW_REQUIRED"


def test_a_crypto_series_on_the_stock_calendar_gets_a_hint(tmp_path, analyzer_module):
    report = run_case(
        tmp_path,
        analyzer_module,
        lambda i: 0.002 + 0.8 * btc_return(i) + NOISE[i % 4],
        config_changes={"market": "stock"},
    )
    hint = [w for w in report["warnings"] if w["id"] == "WEEKEND_OBSERVATIONS"]
    assert hint and hint[0]["severity"] == "medium"
    assert report["data"]["annualization_factor"] == 252
    # A hint, not a block: stock users with a 7-day series decide.
    assert report["verdict"]["decision_eligibility"] == "ELIGIBLE"


def test_market_must_be_stock_or_crypto(tmp_path, analyzer_module):
    path = tmp_path / "c.json"
    template = builder.config_template(
        ["btc_return"], strategy_column="s", date_column="d", return_unit="decimal"
    )
    path.write_text(json.dumps({**template, "market": "fx"}), encoding="utf-8")
    with pytest.raises(analyzer_module.AnalysisError, match="market must be stock or crypto"):
        analyzer_module.load_config(path)
    assert template["sensitivity_models"] == []  # one baseline: no sensitivity model


def test_markdown_names_the_calendar(tmp_path, analyzer_module):
    report = run_case(tmp_path, analyzer_module, lambda i: 0.002 + 0.8 * btc_return(i))
    assert "**Market:** crypto (daily, 365 periods a year)" in analyzer_module.render_markdown(
        report
    )


# --- CLI and network boundary -----------------------------------------------------


def test_builder_cli(tmp_path, monkeypatch, capsys):
    monkeypatch.setattr(builder, "fetch_okx_closes", fake_fetch)
    source = write_strategy(tmp_path / "s.csv", lambda i: 0.001)
    out, config = tmp_path / "m.csv", tmp_path / "c.json"
    args = ["--strategy-csv", str(source), "--output-csv", str(out)]
    assert builder.main([*args, "--config-template", str(config)]) == 0
    assert json.loads(config.read_text())["primary_model"]["baseline_columns"] == ["btc_return"]
    assert "fill data_declarations" in capsys.readouterr().out
    assert builder.main([*args, "--instruments", "SPY"]) == 1
    assert "not an OKX instrument" in capsys.readouterr().err


def test_only_the_builder_reaches_the_network(analyzer_module):
    analyzer = inspect.getsource(analyzer_module)
    for forbidden in ("urllib", "requests", "socket", "okx_prices", "api/v5"):
        assert forbidden not in analyzer, forbidden
    source = inspect.getsource(okx_prices)
    for forbidden in ("POST", "/trade/", "/account/", "OK-ACCESS"):
        assert forbidden not in source, forbidden
    assert "place_order" not in inspect.getsource(builder)
