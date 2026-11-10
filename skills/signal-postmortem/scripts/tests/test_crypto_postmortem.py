"""Crypto postmortems (okx-mcp adaptation): OKX daily closes, crypto thresholds, the
regime at exit from a crypto-regime-analyzer report, and direction-aware analysis.

No test reaches the network: OKX is replaced by a fake opener or a fake fetcher.
"""

from __future__ import annotations

import inspect
import io
import json
import sys
import urllib.parse
from datetime import datetime, timezone

import okx_prices
import postmortem_analyzer as analyzer
import postmortem_recorder as recorder
import pytest


def day_ms(day: str) -> int:
    return int(datetime.strptime(day, "%Y-%m-%d").replace(tzinfo=timezone.utc).timestamp() * 1000)


def crypto_signal(**overrides) -> dict:
    return {
        "signal_id": "sig_btc_short_20261103",
        "ticker": "BTC-USDT-SWAP",
        "signal_date": "2026-11-03T08:00:00Z",
        "source_skill": "technical-analyst",
        "predicted_direction": "SHORT",
        "entry_price": 78000.0,
        "regime": "NEUTRAL",
        **overrides,
    }


@pytest.fixture
def no_fmp(monkeypatch):
    def forbidden(*args, **kwargs):
        raise AssertionError("a crypto ticker must never be sent to FMP")

    monkeypatch.setattr(recorder, "fetch_price_data", forbidden)


@pytest.fixture
def okx_closes(monkeypatch):
    """Fake OKX: BTC falls 4% by day 5 and 10% by day 20 after 3 Nov."""
    calls = []

    def fake(ticker, start, end):
        calls.append((ticker, start, end))
        return {"2026-11-08": 74880.0, "2026-11-23": 70200.0}

    monkeypatch.setattr(recorder, "fetch_okx_closes", fake)
    return calls


# --- Instruments, dates, thresholds ---------------------------------------------


@pytest.mark.parametrize(
    "ticker, expected",
    [
        ("BTC-USDT", True),
        ("btc-usdt-swap", True),
        ("ETH-USDC-SWAP", True),
        ("BTC-USDT-261225", True),
        ("BRK-B", False),
        ("AAPL", False),
        ("BTC/USDT", False),
        ("BTC-USDT-SWAP-X", False),
        (None, False),
    ],
)
def test_okx_instruments(ticker, expected):
    assert okx_prices.is_okx_instrument(ticker) is expected


def test_signal_day_reads_utc_dates_and_times():
    assert recorder.signal_day("2026-11-03") == "2026-11-03"
    assert recorder.signal_day("2026-11-03T08:00:00Z") == "2026-11-03"
    # 23:30 in New York is already the next UTC day.
    assert recorder.signal_day("2026-11-03T23:30:00-05:00") == "2026-11-04"
    assert recorder.signal_day("2026-11-03T23:30:00") == "2026-11-03"
    with pytest.raises(ValueError):
        recorder.signal_day("03/11/2026")


def test_crypto_thresholds_are_wider():
    assert recorder.thresholds_for("BTC-USDT-SWAP") == {"neutral": 0.015, "severe": 0.05}
    assert recorder.thresholds_for("AAPL") == {"neutral": 0.005, "severe": 0.02}
    assert recorder.thresholds_for("AAPL", {"severe": 0.03}) == {"neutral": 0.005, "severe": 0.03}

    def classify(ret, **kw):
        return recorder.classify_outcome("LONG", ret, "RISK_ON", "RISK_ON", **kw)

    crypto = {"threshold": 0.015, "severe_threshold": 0.05}
    # A 3% drop in five days is an ordinary miss for BTC, a severe one for a stock.
    assert classify(-0.03, **crypto) == "FALSE_POSITIVE"
    assert classify(-0.03) == "FALSE_POSITIVE_SEVERE"
    assert classify(-0.06, **crypto) == "FALSE_POSITIVE_SEVERE"
    assert classify(0.01, **crypto) == "NEUTRAL"


def test_a_regime_mismatch_needs_a_known_regime_at_signal():
    # Without a regime recorded at the signal, nothing shows that the regime changed.
    assert (
        recorder.classify_outcome("LONG", -0.10, "UNKNOWN", "RISK_OFF") == "FALSE_POSITIVE_SEVERE"
    )
    assert recorder.classify_outcome("LONG", -0.10, "RISK_ON", "RISK_OFF") == "REGIME_MISMATCH"
    assert (
        recorder.classify_outcome(
            "SHORT", 0.04, "RISK_OFF", "RISK_ON", threshold=0.015, severe_threshold=0.05
        )
        == "FALSE_POSITIVE"
    )


# --- Recording a crypto signal ----------------------------------------------------


def test_a_crypto_short_is_priced_from_okx(no_fmp, okx_closes):
    record = recorder.process_signal(crypto_signal(), [5, 20], api_key=None)
    assert okx_closes == [("BTC-USDT-SWAP", "2026-11-03", "2026-11-28")]
    assert record["realized_returns"] == pytest.approx({"5d": -0.04, "20d": -0.10})
    assert record["outcome_category"] == "TRUE_POSITIVE"  # the short was right
    assert record["exit_price"] == 74880.0 and record["exit_date"] == "2026-11-08"
    assert record["holding_days"] == 5
    assert record["price_source"] == "okx_daily_close"
    assert record["classification_thresholds"] == {"neutral": 0.015, "severe": 0.05}


def test_the_entry_price_can_come_from_okx(no_fmp, monkeypatch):
    monkeypatch.setattr(
        recorder,
        "fetch_okx_closes",
        lambda t, s, e: {"2026-11-03": 2000.0, "2026-11-08": 2020.0},
    )
    record = recorder.process_signal(
        crypto_signal(ticker="ETH-USDT", predicted_direction="LONG", entry_price=0.0), [5], None
    )
    assert record["entry_price"] == 2000.0
    # +1% is inside the crypto flat band.
    assert record["outcome_category"] == "NEUTRAL"


def test_an_okx_failure_records_without_prices(no_fmp, monkeypatch, capsys):
    def down(*args):
        raise OSError("network unreachable")

    monkeypatch.setattr(recorder, "fetch_okx_closes", down)
    record = recorder.process_signal(crypto_signal(), [5], None)
    assert record["realized_returns"] == {} and record["outcome_category"] == "NEUTRAL"
    assert "price_source" not in record
    assert "Failed to fetch OKX closes" in capsys.readouterr().err


@pytest.mark.parametrize(
    "ticker, source, key, expected",
    [
        ("BTC-USDT-SWAP", "auto", None, "okx"),
        ("BTC-USDT-SWAP", "fmp", "k", "none"),  # never sent to FMP
        ("AAPL", "okx", None, "none"),  # never sent to OKX
        ("AAPL", "auto", "k", "fmp"),
        ("AAPL", "auto", None, "none"),
        ("BTC-USDT", "none", None, "none"),
    ],
)
def test_price_source_routing(ticker, source, key, expected):
    assert recorder.resolve_price_source(ticker, source, key) == expected


# --- Regime at exit -------------------------------------------------------------


def write_regime(tmp_path, zone="RISK_OFF", as_of="2026-11-09T06:00:00+00:00", name="r.json"):
    path = tmp_path / name
    report = {"composite": {"zone": zone}, "metadata": {}}
    if as_of:
        report["metadata"]["as_of"] = as_of
    path.write_text(json.dumps(report), encoding="utf-8")
    return path


def test_regime_report_supplies_the_regime_near_the_exit(tmp_path):
    report = recorder.load_regime_report(str(write_regime(tmp_path)))
    assert report["zone"] == "RISK_OFF" and report["as_of_day"] == "2026-11-09"
    assert recorder.regime_for_exit(report, "2026-11-08") == "RISK_OFF"
    assert recorder.regime_for_exit(report, "2026-11-11") == "RISK_OFF"
    assert recorder.regime_for_exit(report, "2026-11-12") == "UNKNOWN"  # 3 days later
    assert recorder.regime_for_exit(None, "2026-11-08") == "UNKNOWN"

    for bad, message in (
        (write_regime(tmp_path, zone="SIDEWAYS", name="z.json"), "composite.zone"),
        (write_regime(tmp_path, as_of=None, name="a.json"), "metadata.as_of"),
        (write_regime(tmp_path, as_of="yesterday", name="b.json"), "invalid metadata.as_of"),
        (tmp_path / "missing.json", "cannot read"),
    ):
        with pytest.raises(ValueError, match=message):
            recorder.load_regime_report(str(bad))


def test_a_long_caught_by_a_regime_change_is_a_mismatch(no_fmp, monkeypatch, tmp_path):
    monkeypatch.setattr(recorder, "fetch_okx_closes", lambda t, s, e: {"2026-11-08": 71760.0})
    report = recorder.load_regime_report(str(write_regime(tmp_path)))
    signal = crypto_signal(predicted_direction="LONG", regime="RISK_ON")
    record = recorder.process_signal(signal, [5], None, regime_report=report)
    assert record["regime_at_exit"] == "RISK_OFF"
    assert record["realized_returns"]["5d"] == pytest.approx(-0.08)
    assert record["outcome_category"] == "REGIME_MISMATCH"


# --- OKX fetcher ----------------------------------------------------------------


class FakeResponse(io.BytesIO):
    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False


def candle(day, close, confirm="1"):
    return [str(day_ms(day)), "1", "1", "1", str(close), "0", "0", "0", confirm]


def test_fetch_okx_closes_reads_settled_daily_candles():
    requests = []

    def opener(request, timeout):
        requests.append(request)
        rows = [
            candle("2026-11-10", 79000, confirm="0"),  # today: still open
            candle("2026-11-09", 78500),
            candle("2026-11-08", 78000),
            candle("2026-11-07", 77000),
        ]
        return FakeResponse(json.dumps({"code": "0", "msg": "", "data": rows}).encode())

    closes = okx_prices.fetch_okx_closes("btc-usdt-swap", "2026-11-08", "2026-11-10", opener=opener)
    assert closes == {"2026-11-08": 78000.0, "2026-11-09": 78500.0}
    (request,) = requests
    url = urllib.parse.urlsplit(request.full_url)
    assert (url.scheme, url.netloc, url.path) == (
        "https",
        "openapi.okx.com",
        "/api/v5/market/history-candles",
    )
    query = urllib.parse.parse_qs(url.query)
    assert query["instId"] == ["BTC-USDT-SWAP"] and query["bar"] == ["1Dutc"]
    assert request.get_method() == "GET" and request.data is None
    assert request.get_header("User-agent") == okx_prices.USER_AGENT
    assert not any(h.lower().startswith("ok-access") for h in request.headers)


def test_fetch_okx_closes_refuses_bad_input_and_errors():
    with pytest.raises(ValueError, match="not an OKX instrument"):
        okx_prices.fetch_okx_closes("AAPL", "2026-11-01", "2026-11-02", opener=None)
    with pytest.raises(ValueError, match="before start"):
        okx_prices.fetch_okx_closes("BTC-USDT", "2026-11-02", "2026-11-01", opener=None)

    def failing(request, timeout):
        return FakeResponse(json.dumps({"code": "51001", "msg": "bad instId"}).encode())

    with pytest.raises(ValueError, match="51001"):
        okx_prices.fetch_okx_closes("BTC-USDT", "2026-11-01", "2026-11-02", opener=failing)


# --- CLI ------------------------------------------------------------------------


def run(monkeypatch, *args):
    monkeypatch.setattr(sys, "argv", ["postmortem_recorder.py", *map(str, args)])
    return recorder.main()


def test_cli_batch_with_crypto_and_stock_signals(no_fmp, okx_closes, monkeypatch, tmp_path, capsys):
    monkeypatch.delenv("FMP_API_KEY", raising=False)
    signals = tmp_path / "signals.json"
    stock = {
        "signal_id": "sig_aapl",
        "ticker": "AAPL",
        "signal_date": "2026-11-03",
        "predicted_direction": "LONG",
        "entry_price": 200.0,
        "source_skill": "vcp-screener",
    }
    signals.write_text(json.dumps([crypto_signal(), stock]), encoding="utf-8")
    out = tmp_path / "reports"
    run(
        monkeypatch,
        "--signals-file",
        signals,
        "--regime-report",
        write_regime(tmp_path),
        "--output-dir",
        out,
    )
    captured = capsys.readouterr()
    assert "Processed 2/2 signals" in captured.out
    assert "No FMP API key" in captured.err  # for the stock signal only
    crypto = json.loads((out / "postmortems" / "pm_sig_btc_short_20261103.json").read_text())
    assert crypto["outcome_category"] == "TRUE_POSITIVE"
    assert crypto["regime_at_exit"] == "RISK_OFF"
    assert crypto["price_source"] == "okx_daily_close"
    aapl = json.loads((out / "postmortems" / "pm_sig_aapl.json").read_text())
    assert aapl["realized_returns"] == {} and "price_source" not in aapl
    assert "classification_thresholds" not in aapl  # stock records are unchanged


@pytest.mark.parametrize(
    "extra, message",
    [
        (("--neutral-threshold", "0.06"), "must be below the severe threshold"),
        (("--severe-threshold", "1.5"), "between 0 and 1"),
        (("--regime-report", "missing.json"), "cannot read regime report"),
    ],
)
def test_cli_rejects_bad_crypto_options_before_recording(
    monkeypatch, tmp_path, capsys, extra, message
):
    monkeypatch.chdir(tmp_path)
    signals = tmp_path / "signals.json"
    signals.write_text(json.dumps([crypto_signal()]), encoding="utf-8")
    out = tmp_path / "reports"
    with pytest.raises(SystemExit) as error:
        run(monkeypatch, "--signals-file", signals, *extra, "--output-dir", out)
    assert error.value.code == 1
    assert message in capsys.readouterr().err
    assert not list(out.rglob("*.json"))


def test_list_ready_accepts_times_and_skips_bad_dates(monkeypatch, tmp_path, capsys):
    folder = tmp_path / "signals"
    folder.mkdir()
    (folder / "s.json").write_text(
        json.dumps([crypto_signal(), crypto_signal(signal_id="bad", signal_date="soon")]),
        encoding="utf-8",
    )
    ready = recorder.list_ready_signals(str(folder), min_days=0)
    assert [s["signal_id"] for s in ready] == ["sig_btc_short_20261103"]
    assert "Invalid signal date" in capsys.readouterr().err


# --- Analyzer -------------------------------------------------------------------


def postmortems():
    def pm(i, ticker, direction, ret, outcome):
        return {
            "postmortem_id": f"pm_{i}",
            "ticker": ticker,
            "signal_date": "2026-11-03",
            "source_skill": "technical-analyst",
            "predicted_direction": direction,
            "realized_returns": {"5d": ret},
            "outcome_category": outcome,
            "regime_at_signal": "NEUTRAL",
        }

    return [
        pm(1, "BTC-USDT-SWAP", "SHORT", -0.04, "TRUE_POSITIVE"),
        pm(2, "ETH-USDT-SWAP", "SHORT", -0.06, "TRUE_POSITIVE"),
        pm(3, "SOL-USDT", "LONG", -0.02, "FALSE_POSITIVE"),
        pm(4, "AAPL", "LONG", 0.03, "TRUE_POSITIVE"),
    ]


def test_signal_return_counts_a_short_falling_price_as_a_gain():
    metrics = analyzer.calculate_skill_metrics(postmortems())["technical-analyst"]
    assert metrics["avg_return_5d"] == pytest.approx((-0.04 - 0.06 - 0.02 + 0.03) / 4)
    assert metrics["avg_signal_return_5d"] == pytest.approx((0.04 + 0.06 - 0.02 + 0.03) / 4)


def test_summary_by_direction_and_market():
    data = postmortems()
    summary = analyzer.generate_summary(
        analyzer.calculate_skill_metrics(data), data, ["direction", "market"]
    )
    assert "## By Direction" in summary and "## By Market" in summary
    assert "| SHORT | 2 | 100.0% | 5.00% |" in summary
    assert "| LONG | 2 | 50.0% | 0.50% |" in summary
    assert "| crypto | 3 | 66.7% | 2.67% |" in summary
    assert "| stock | 1 | 100.0% | 3.00% |" in summary
    assert "## By Skill" not in summary


def test_only_public_market_data_is_read():
    source = inspect.getsource(okx_prices)
    for forbidden in ("POST", "/trade/", "/account/", "OK-ACCESS", "x-simulated-trading"):
        assert forbidden not in source, forbidden
    # One endpoint: market/history-candles.
    assert source.count("/api/v5/") == source.count("/api/v5/market/history-candles")
    for module in (recorder, analyzer):
        assert "place_order" not in inspect.getsource(module)
    assert "urllib" not in inspect.getsource(analyzer)
