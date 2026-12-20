"""Crypto support (okx-mcp adaptation): OKX Spot pairs and perpetual swaps.

Covers the `crypto` ingest source, perpetual accounting (fractional
contracts, contract value as multiplier, stablecoin settlement, LONG and
SHORT), the guards that hold an opening to the registered intent,
direction-aware MAE/MFE, the postmortem rendering, the OKX price adapter
and the CLI flags. Self-contained, like the other test files here.
"""

import io
import json
from pathlib import Path

import okx_price_adapter
import pytest
import thesis_ingest
import thesis_review
import thesis_store

# -- Helpers -------------------------------------------------------------------


def _ingest(tmp_path: Path, record: dict) -> tuple[Path, str]:
    state = tmp_path / "theses"
    source = tmp_path / "idea.json"
    source.write_text(json.dumps(record), encoding="utf-8")
    ids = thesis_ingest.ingest("crypto", str(source), str(state))
    assert len(ids) == 1, ids
    return state, ids[0]


def _ready(tmp_path: Path, **record) -> tuple[Path, str]:
    base = {
        "instrument": "BTC-USDT-SWAP",
        "thesis_type": "mean_reversion",
        "thesis_statement": "fade the move",
        "entry_date": "2026-11-01",
    }
    state, tid = _ingest(tmp_path, {**base, **record})
    thesis_store.transition(
        state, tid, "ENTRY_READY", "ready", event_date="2026-11-01T00:00:00+00:00"
    )
    return state, tid


def _open_perp(
    state: Path, tid: str, *, direction: str, contracts=1.5, price=78000.0, currency="USDT"
):
    return thesis_store.open_position(
        state,
        tid,
        price,
        "2026-11-01T00:00:00+00:00",
        contracts=contracts,
        multiplier=0.01,
        direction=direction,
        contract_symbol="BTC-USDT-SWAP",
        contract_currency=currency,
        asset_type="perpetual",
        event_date="2026-11-01T00:00:00+00:00",
    )


# -- Thesis IDs ------------------------------------------------------------------


def test_thesis_id_strips_instrument_separators(tmp_path):
    state, tid = _ingest(
        tmp_path,
        {
            "instrument": "eth-usdt-swap",
            "thesis_type": "growth_momentum",
            "thesis_statement": "trend",
        },
    )
    assert tid.startswith("th_ethusdtswap_grw_")
    thesis = thesis_store.get(state, tid)
    assert thesis["ticker"] == "ETH-USDT-SWAP"
    thesis_store.validate_thesis(thesis)


def test_thesis_id_needs_a_letter_or_digit():
    with pytest.raises(ValueError, match="no letters or digits"):
        thesis_store._generate_thesis_id("--", "mean_reversion", "20261101")


# -- crypto ingest -------------------------------------------------------------------


def test_ingest_records_intent_and_risk_levels(tmp_path):
    state, tid = _ingest(
        tmp_path,
        {
            "instrument": "BTC-USDT-SWAP",
            "direction": "short",
            "thesis_type": "mean_reversion",
            "thesis_statement": "funding overheated",
            "entry_price": 78300,
            "stop_loss": 81000,
            "take_profit": 72000,
            "entry_date": "2026-11-01",
        },
    )
    thesis = thesis_store.get(state, tid)
    raw = thesis["origin"]["raw_provenance"]
    assert thesis["status"] == "IDEA" and thesis["origin"]["skill"] == "crypto"
    assert (raw["asset_type"], raw["direction"], raw["instrument"]) == (
        "perpetual",
        "SHORT",
        "BTC-USDT-SWAP",
    )
    assert thesis["exit"]["stop_loss"] == 81000 and thesis["exit"]["take_profit"] == 72000
    assert thesis["status_history"][0]["at"].startswith("2026-11-01")
    assert thesis["position"] is None


def test_spot_idea_defaults_to_long(tmp_path):
    state, tid = _ingest(
        tmp_path,
        {"ticker": "SOL-USDC", "thesis_type": "pivot_breakout", "thesis_statement": "breakout"},
    )
    raw = thesis_store.get(state, tid)["origin"]["raw_provenance"]
    assert (raw["asset_type"], raw["direction"]) == ("spot", "LONG")


@pytest.mark.parametrize(
    "record, message",
    [
        ({"instrument": "BTCUSDT"}, "OKX instrument ID"),
        ({"instrument": "BTC-USDT-261225"}, "OKX instrument ID"),
        ({"instrument": "BTC-USDT", "direction": "SHORT"}, "cannot be shorted"),
        ({"direction": "SIDEWAYS"}, "LONG or SHORT"),
        ({"thesis_type": "dividend"}, "thesis_type"),
        ({"thesis_statement": ""}, "thesis_statement"),
        ({"direction": "LONG", "entry_price": 100, "stop_loss": 110}, "must be below the entry"),
        ({"direction": "SHORT", "entry_price": 100, "stop_loss": 90}, "must be above the entry"),
        ({"direction": "SHORT", "entry_price": 100, "take_profit": 120}, "target"),
        ({"entry_price": float("nan")}, "finite positive"),
        ({"stop_loss": -1}, "finite positive"),
    ],
)
def test_ingest_rejects_invalid_records(record, message):
    base = {"instrument": "BTC-USDT-SWAP", "thesis_type": "mean_reversion", "thesis_statement": "x"}
    with pytest.raises(ValueError, match=message):
        thesis_ingest.ingest_crypto({**base, **record}, "idea.json")


# -- Perpetual accounting ----------------------------------------------------------


def test_short_perpetual_round_trip(tmp_path):
    state, tid = _ready(tmp_path, direction="SHORT")
    t = _open_perp(state, tid, direction="SHORT", contracts=1.5, price=78000.0)
    pos = t["position"]
    assert t["status"] == "ACTIVE"
    assert (pos["asset_type"], pos["quantity"], pos["quantity_remaining"], pos["multiplier"]) == (
        "perpetual",
        1.5,
        1.5,
        0.01,
    )
    assert pos["contract_spec"]["currency"] == "USDT"

    # Short 0.5 contract closed 2000 lower: (76000 - 78000) * 0.01 * 0.5 * -1 = +10.
    t = thesis_store.trim(state, tid, 0.5, 76000.0, "2026-11-05")
    assert t["status"] == "PARTIALLY_CLOSED" and t["position"]["quantity_remaining"] == 1.0
    assert t["status_history"][-1]["realized_pnl"] == 10.0
    assert t["status_history"][-1]["quantity_sold"] == 0.5

    # Remaining 1 contract closed 1000 higher: -10. Cumulative 0.
    t = thesis_store.close(state, tid, "stop_hit", 79000.0, "2026-11-08T00:00:00+00:00")
    assert t["status"] == "CLOSED" and t["position"]["quantity_remaining"] == 0
    assert t["outcome"]["pnl_dollars"] == 0.0
    assert t["outcome"]["pnl_currency"] == "USDT"
    assert t["outcome"]["holding_days"] == 7
    thesis_store.validate_thesis(thesis_store.get(state, tid))


def test_long_perpetual_pnl_is_on_notional(tmp_path):
    state, tid = _ready(tmp_path, instrument="ETH-USDC-SWAP")
    t = thesis_store.open_position(
        state,
        tid,
        2000.0,
        "2026-11-01T00:00:00+00:00",
        contracts=3,
        multiplier=0.1,
        direction="LONG",
        contract_currency="USDC",
        asset_type="perpetual",
    )
    t = thesis_store.close(state, tid, "target_hit", 2200.0, "2026-11-03T00:00:00+00:00")
    # (2200 - 2000) * 0.1 * 3 = 60 on a notional of 2000 * 0.1 * 3 = 600.
    assert (t["outcome"]["pnl_dollars"], t["outcome"]["pnl_pct"], t["outcome"]["pnl_currency"]) == (
        60.0,
        10.0,
        "USDC",
    )


def test_fractional_trims_close_exactly(tmp_path):
    state, tid = _ready(tmp_path, direction="SHORT")
    _open_perp(state, tid, direction="SHORT", contracts=0.3)
    thesis_store.trim(state, tid, 0.1, 77000.0, "2026-11-02")
    t = thesis_store.trim(state, tid, 0.2, 77000.0, "2026-11-03", exit_reason="target_hit")
    # 0.3 - 0.1 - 0.2 is not exactly 0 in floating point; the trim must still close.
    assert t["status"] == "CLOSED" and t["position"]["quantity_remaining"] == 0
    assert t["exit"]["exit_reason"] == "target_hit"
    assert t["outcome"]["pnl_dollars"] == 3.0


def test_invalidated_perpetual_keeps_its_sign(tmp_path):
    state, tid = _ready(tmp_path, direction="SHORT")
    _open_perp(state, tid, direction="SHORT", contracts=2)
    t = thesis_store.terminate(
        state,
        tid,
        "INVALIDATED",
        "thesis broke",
        actual_price=80000.0,
        actual_date="2026-11-02T00:00:00+00:00",
    )
    assert t["status"] == "INVALIDATED" and t["outcome"]["pnl_dollars"] == -40.0


@pytest.mark.parametrize(
    "kwargs, message",
    [
        ({"currency": "EUR"}, "contract_currency"),
        ({"currency": None}, "contract_currency"),
        ({"contracts": 0}, "finite positive number of contracts"),
        ({"contracts": float("nan")}, "finite positive number of contracts"),
        ({"contracts": True}, "finite positive number of contracts"),
        ({"contracts": 10**13}, "finite positive number of contracts"),
    ],
)
def test_perpetual_open_rejects_invalid_inputs(tmp_path, kwargs, message):
    state, tid = _ready(tmp_path, direction="SHORT")
    with pytest.raises(ValueError, match=message):
        _open_perp(state, tid, direction="SHORT", **kwargs)
    assert thesis_store.get(state, tid)["status"] == "ENTRY_READY"


def test_trim_rejects_more_than_remaining(tmp_path):
    state, tid = _ready(tmp_path, direction="SHORT")
    _open_perp(state, tid, direction="SHORT", contracts=1.5)
    with pytest.raises(ValueError, match="must be > 0 and <="):
        thesis_store.trim(state, tid, 1.6, 77000.0, "2026-11-02")
    with pytest.raises(ValueError, match="finite positive number of contracts"):
        thesis_store.trim(state, tid, float("inf"), 77000.0, "2026-11-02")


def test_perpetual_needs_contracts():
    with pytest.raises(ValueError, match="requires contracts"):
        thesis_store.open_position(
            Path("unused"), "th_x", 1.0, "2026-11-01", asset_type="perpetual"
        )
    with pytest.raises(ValueError, match="asset_type must be"):
        thesis_store.open_position(
            Path("unused"), "th_x", 1.0, "2026-11-01", contracts=1, asset_type="spot"
        )


# -- Opening is held to the registered intent ----------------------------------


def test_perpetual_idea_cannot_open_as_shares(tmp_path):
    state, tid = _ready(tmp_path, direction="SHORT")
    with pytest.raises(ValueError, match="registered as a perpetual swap"):
        thesis_store.open_position(state, tid, 78000.0, "2026-11-01T00:00:00+00:00", shares=1)
    with pytest.raises(ValueError, match="registered as a perpetual swap"):
        thesis_store.open_position(
            state,
            tid,
            78000.0,
            "2026-11-01T00:00:00+00:00",
            contracts=1,
            multiplier=0.01,
            direction="SHORT",
            contract_currency="USD",
        )


def test_direction_must_match_the_idea(tmp_path):
    state, tid = _ready(tmp_path, direction="SHORT")
    with pytest.raises(ValueError, match="does not match"):
        _open_perp(state, tid, direction="LONG")


def test_spot_idea_opens_as_fractional_shares_only(tmp_path):
    state, tid = _ready(tmp_path, instrument="BTC-USDT", stop_loss=70000)
    with pytest.raises(ValueError, match="registered as a Spot position"):
        _open_perp(state, tid, direction="LONG")
    t = thesis_store.open_position(state, tid, 78000.0, "2026-11-01T00:00:00+00:00", shares=0.0125)
    t = thesis_store.close(state, tid, "target_hit", 80000.0, "2026-11-04T00:00:00+00:00")
    assert t["outcome"]["pnl_dollars"] == 25.0 and "pnl_currency" not in t["outcome"]


def test_non_crypto_ideas_may_open_a_perpetual(tmp_path):
    state = tmp_path / "theses"
    tid = thesis_store.register(
        state,
        {
            "ticker": "SOL-USDT-SWAP",
            "thesis_type": "growth_momentum",
            "thesis_statement": "manual",
            "origin": {"skill": "manual", "output_file": "m.json"},
            "_source_date": "2026-10-30",
        },
    )
    thesis_store.transition(
        state, tid, "ENTRY_READY", "ready", event_date="2026-10-31T00:00:00+00:00"
    )
    t = _open_perp(state, tid, direction="SHORT", contracts=7)
    assert t["position"]["direction"] == "SHORT"


# -- Schema and save-time validation --------------------------------------------


def _closed_futures_thesis(tmp_path) -> dict:
    state = tmp_path / "f"
    tid = thesis_store.register(
        state,
        {
            "ticker": "ES1",
            "thesis_type": "pivot_breakout",
            "thesis_statement": "es",
            "origin": {"skill": "t", "output_file": "t.json"},
        },
    )
    thesis_store.transition(state, tid, "ENTRY_READY", "ready")
    thesis_store.open_position(
        state,
        tid,
        5000.0,
        "2026-11-01T00:00:00+00:00",
        contracts=2,
        multiplier=50,
        direction="LONG",
        contract_currency="USD",
    )
    return thesis_store.get(state, tid)


def test_futures_counts_stay_whole_numbers(tmp_path):
    thesis = _closed_futures_thesis(tmp_path)
    fractional = json.loads(json.dumps(thesis))
    fractional["position"]["quantity"] = 1.5
    fractional["position"]["quantity_remaining"] = 1.5
    with pytest.raises(ValueError, match="Schema validation failed"):
        thesis_store.validate_thesis(fractional)
    ledger = json.loads(json.dumps(thesis))
    ledger["status_history"][-1]["quantity_sold"] = 0.5
    with pytest.raises(ValueError, match="Schema validation failed"):
        thesis_store.validate_thesis(ledger)


def test_perpetual_currency_is_checked_at_every_save(tmp_path):
    state, tid = _ready(tmp_path, direction="SHORT")
    _open_perp(state, tid, direction="SHORT")
    thesis = thesis_store.get(state, tid)
    thesis["position"]["contract_spec"]["currency"] = "EUR"
    with pytest.raises(ValueError, match="perpetual thesis position.contract_spec.currency"):
        thesis_store.validate_thesis(thesis)
    thesis["position"]["contract_spec"]["currency"] = "USDT"
    thesis["position"]["quantity_remaining"] = 2.0
    with pytest.raises(ValueError, match=r"quantity_remaining \(2.0\) must be <= quantity"):
        thesis_store.validate_thesis(thesis)


# -- Review: MAE/MFE and postmortem -----------------------------------------------


class _Prices:
    source = "okx_daily_close"

    def __init__(self, closes):
        self.closes = closes
        self.calls = []

    def get_daily_closes(self, ticker, from_date, to_date):
        self.calls.append((ticker, from_date, to_date))
        return [{"date": f"2026-11-0{i + 1}", "close": c} for i, c in enumerate(self.closes)]


def test_mae_mfe_follow_the_direction(tmp_path):
    state, tid = _ready(tmp_path, direction="SHORT")
    _open_perp(state, tid, direction="SHORT", price=100.0)
    thesis_store.close(state, tid, "target_hit", 90.0, "2026-11-04T00:00:00+00:00")
    short = thesis_store.get(state, tid)
    prices = _Prices([100.0, 104.0, 88.0, 90.0])
    result = thesis_review.compute_mae_mfe(short, prices)
    # The short's worst moment is the 104 high (-4%), its best the 88 low (+12%).
    assert result == {"mae_pct": -4.0, "mfe_pct": 12.0, "mae_mfe_source": "okx_daily_close"}
    assert prices.calls == [("BTC-USDT-SWAP", "2026-11-01", "2026-11-04")]

    long = {**short, "position": {**short["position"], "direction": "LONG"}}
    assert thesis_review.compute_mae_mfe(long, prices) == {
        "mae_pct": -12.0,
        "mfe_pct": 4.0,
        "mae_mfe_source": "okx_daily_close",
    }


def test_postmortem_shows_contract_details_and_currency(tmp_path):
    state, tid = _ready(tmp_path, direction="SHORT")
    _open_perp(state, tid, direction="SHORT", price=100.0, contracts=2)
    thesis_store.close(state, tid, "target_hit", 90.0, "2026-11-04T00:00:00+00:00")
    path = thesis_review.generate_postmortem(
        tid, str(state), price_adapter=_Prices([100.0, 92.0, 90.0])
    )
    report = Path(path).read_text(encoding="utf-8")
    assert "| P&L (USDT) | 0.2 |" in report
    assert "| Contract Value | 0.01 |" in report
    assert "| Direction | SHORT |" in report
    assert "| Settlement Currency | USDT |" in report
    assert "| MFE (%) | 10.0% |" in report
    stored = thesis_store.get(state, tid)["outcome"]
    assert (stored["mae_pct"], stored["mfe_pct"], stored["mae_mfe_source"]) == (
        0.0,
        10.0,
        "okx_daily_close",
    )


# -- OKX price adapter --------------------------------------------------------------

DAY = 86_400_000
NOV_1 = 1793491200000  # 2026-11-01T00:00:00Z


class _FakeOKX:
    """Serves daily candles newest first, 300 per page, as OKX does."""

    def __init__(self, first_ms, days, payload=None):
        self.candles = [
            [str(first_ms + i * DAY), "1", "2", "0.5", str(100 + i), "0", "0", "0", "1"]
            for i in range(days)
        ]
        self.payload = payload
        self.requests = []

    def __call__(self, request, timeout):
        self.requests.append(request)
        if self.payload is not None:
            return io.BytesIO(json.dumps(self.payload).encode())
        query = dict(part.split("=") for part in request.full_url.split("?", 1)[1].split("&"))
        after = int(query["after"])
        older = [c for c in reversed(self.candles) if int(c[0]) < after][: int(query["limit"])]
        return io.BytesIO(json.dumps({"code": "0", "msg": "", "data": older}).encode())


def test_adapter_pages_back_to_the_start_date():
    fake = _FakeOKX(NOV_1 - 699 * DAY, 710)  # 2024-12-02 .. 2026-11-11
    adapter = okx_price_adapter.OKXPriceAdapter(opener=fake, page_delay=0)
    closes = adapter.get_daily_closes("btc-usdt-swap", "2025-01-01", "2026-11-01")
    assert closes[0]["date"] == "2025-01-01" and closes[-1]["date"] == "2026-11-01"
    assert len(closes) == 670 and closes[-1]["close"] == 799.0
    assert [c["date"] for c in closes] == sorted(c["date"] for c in closes)
    first = fake.requests[0]
    assert "instId=BTC-USDT-SWAP" in first.full_url and "bar=1Dutc" in first.full_url
    assert f"after={NOV_1 + DAY}" in first.full_url
    # OKX's edge refuses urllib's default user agent with HTTP 403.
    assert first.get_header("User-agent") == okx_price_adapter.USER_AGENT
    assert len(fake.requests) == 3


@pytest.mark.parametrize(
    "payload, message",
    [
        ({"code": "51001", "msg": "Instrument ID doesn't exist", "data": []}, "error code 51001"),
        ({"code": "0", "data": {"oops": 1}}, "unexpected response"),
        ({"code": "0", "data": [["1793491200000", "1"]]}, "malformed candle"),
        ({"code": "0", "data": [["1793491200000", "1", "1", "1", "nan"]]}, "invalid close"),
    ],
)
def test_adapter_rejects_bad_responses(payload, message):
    adapter = okx_price_adapter.OKXPriceAdapter(
        opener=_FakeOKX(NOV_1, 0, payload=payload), page_delay=0
    )
    with pytest.raises(ValueError, match=message):
        adapter.get_daily_closes("BTC-USDT", "2026-11-01", "2026-11-02")


def test_adapter_rejects_bad_requests():
    adapter = okx_price_adapter.OKXPriceAdapter(opener=_FakeOKX(NOV_1, 0), page_delay=0)
    with pytest.raises(ValueError, match="OKX instrument ID"):
        adapter.get_daily_closes("BTC/USDT", "2026-11-01", "2026-11-02")
    with pytest.raises(ValueError, match="before from_date"):
        adapter.get_daily_closes("BTC-USDT", "2026-11-02", "2026-11-01")


# -- CLI ----------------------------------------------------------------------------------


def test_cli_perpetual_lifecycle(tmp_path, capsys):
    state, tid = _ready(tmp_path, direction="SHORT")
    sd = str(state)
    assert (
        thesis_store.main(
            [
                "--state-dir",
                sd,
                "open-position",
                tid,
                "--actual-price",
                "78000",
                "--actual-date",
                "2026-11-01",
                "--perp-contracts",
                "1.5",
                "--contract-value",
                "0.01",
                "--direction",
                "SHORT",
                "--contract-currency",
                "USDT",
                "--event-date",
                "2026-11-01",
            ]
        )
        == 0
    )
    assert "x 1.5 contracts" in capsys.readouterr().out
    assert (
        thesis_store.main(
            [
                "--state-dir",
                sd,
                "trim",
                tid,
                "--perp-contracts-sold",
                "0.5",
                "--price",
                "76000",
                "--date",
                "2026-11-05",
            ]
        )
        == 0
    )
    assert "remaining 1.0" in capsys.readouterr().out
    t = thesis_store.get(state, tid)
    assert t["status"] == "PARTIALLY_CLOSED" and t["position"]["multiplier"] == 0.01


def test_cli_rejects_conflicting_quantities(tmp_path):
    state, tid = _ready(tmp_path, direction="SHORT")
    sd = str(state)
    with pytest.raises(ValueError, match="only one quantity"):
        thesis_store.main(
            [
                "--state-dir",
                sd,
                "open-position",
                tid,
                "--actual-price",
                "1",
                "--actual-date",
                "2026-11-01",
                "--perp-contracts",
                "1",
                "--shares",
                "1",
            ]
        )
    with pytest.raises(ValueError, match="exactly one of"):
        thesis_store.main(
            [
                "--state-dir",
                sd,
                "trim",
                tid,
                "--perp-contracts-sold",
                "1",
                "--contracts-sold",
                "1",
                "--price",
                "1",
                "--date",
                "2026-11-02",
            ]
        )
    with pytest.raises(SystemExit):
        thesis_store.main(
            [
                "--state-dir",
                sd,
                "open-position",
                tid,
                "--actual-price",
                "1",
                "--actual-date",
                "2026-11-01",
                "--perp-contracts",
                "nan",
            ]
        )


def test_cli_postmortem_uses_okx_prices(tmp_path, monkeypatch):
    state, tid = _ready(tmp_path, direction="SHORT")
    _open_perp(state, tid, direction="SHORT", price=100.0)
    thesis_store.close(state, tid, "target_hit", 90.0, "2026-11-04T00:00:00+00:00")
    prices = _Prices([100.0, 95.0, 90.0])
    monkeypatch.setattr(okx_price_adapter, "OKXPriceAdapter", lambda: prices)
    assert (
        thesis_review.main(["--state-dir", str(state), "postmortem", tid, "--price-source", "okx"])
        == 0
    )
    assert (
        prices.calls
        and thesis_store.get(state, tid)["outcome"]["mae_mfe_source"] == "okx_daily_close"
    )


def test_mcp_complete_lifecycle_uses_real_producer(tmp_path):
    from copy import deepcopy

    state, tid = _ready(tmp_path)
    _open_perp(state, tid, direction="LONG")
    record = thesis_store.get(state, tid)
    assert record["status"] == "ACTIVE"
    before = deepcopy(record)
    thesis_store.validate_mcp_thesis(record)
    assert record == before
    for history in ([], record["status_history"][1:], record["status_history"][::2]):
        with pytest.raises(ValueError):
            thesis_store.validate_mcp_thesis(dict(record, status_history=history))


def test_mcp_rejects_terminal_reopening_and_invalid_datetimes(tmp_path):
    state, tid = _ready(tmp_path)
    row = thesis_store.get(state, tid)
    first, last = row["status_history"]
    invalidated = dict(first, status="INVALIDATED")
    thesis_store.validate_mcp_thesis(dict(row, status="INVALIDATED", status_history=[first, invalidated]))
    with pytest.raises(ValueError, match="transition"):
        thesis_store.validate_mcp_thesis(dict(row, status_history=[first, invalidated, last]))
    for bad in ("2026-11-01X00:00:00Z", "2026-11-01T00:00:00+01:60", "2026-11-01T00:00Z"):
        with pytest.raises(ValueError):
            thesis_store.validate_mcp_thesis(dict(row, created_at=bad))
    for field in ("ticker", "thesis_statement"):
        with pytest.raises(ValueError):
            thesis_store.validate_mcp_thesis(dict(row, **{field: " "}))
    thesis_store.validate_mcp_thesis(dict(row, created_at="2026-11-01T01:00:00+01:00",
                                        updated_at="2026-11-01T00:00:00Z"))
    with pytest.raises(ValueError, match="updated_at"):
        thesis_store.validate_mcp_thesis(dict(row, created_at="2026-11-01T00:00:01Z",
                                            updated_at="2026-11-01T00:00:00Z"))
