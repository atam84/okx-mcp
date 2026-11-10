"""OKX funding (okx-mcp adaptation) and the public-endpoint-only guarantee.

The analyzer reads public market data only: every live request is an
unauthenticated GET to one of data_client.PUBLIC_ENDPOINTS. These tests pin
the OKX funding conversion and that nothing else can be requested.
"""

import inspect

import data_client
import pytest
from data_client import COINGECKO_BASE, OKX_BASE, OKX_FUNDING_PATH, DataClient

HOUR = 3600 * 1000
FUNDING_URL = f"{OKX_BASE}{OKX_FUNDING_PATH}"


def _row(inst_id, rate, interval_hours=8):
    return {
        "instId": inst_id,
        "instType": "SWAP",
        "fundingRate": rate,
        "fundingTime": "1794355200000",
        "nextFundingTime": str(1794355200000 + int(interval_hours * HOUR)),
    }


class _Requests:
    """Stands in for the requests module, answering per URL."""

    def __init__(self, routes):
        self.routes = routes
        self.calls = []

    def get(self, url, params=None, timeout=None):
        self.calls.append((url, params))
        payload = self.routes[url] if url in self.routes else self.routes["*market_chart"]
        return _Response(payload)


class _Response:
    status_code = 200
    headers = {}

    def __init__(self, payload):
        self.payload = payload

    def raise_for_status(self):
        pass

    def json(self):
        return self.payload


def test_funding_is_read_from_okx_and_scaled_to_8h(tmp_path, monkeypatch):
    fake = _Requests(
        {
            FUNDING_URL: {
                "code": "0",
                "msg": "",
                "data": [
                    _row("BTC-USDT-SWAP", "0.0001", 8),
                    _row("ETH-USDT-SWAP", "0.0001", 4),  # 4h period: 0.0002 per 8h
                    _row("SOL-USDT-SWAP", "-0.00001", 1),
                    _row("XRP-USDT-SWAP", "0.0001", 0),  # no usable interval
                    _row("ADA-USDT-SWAP", "not a number", 8),
                    _row("DOT-USD-SWAP", "0.0003", 8),  # coin-margined: not read
                ],
            }
        }
    )
    monkeypatch.setattr(data_client, "requests", fake)
    client = DataClient(str(tmp_path), quiet=True)

    funding = client.fetch_funding(["BTC", "ETH", "SOL", "XRP", "ADA", "DOT", "DOGE"])
    assert funding == pytest.approx(
        {"BTC-USDT-SWAP": 0.0001, "ETH-USDT-SWAP": 0.0002, "SOL-USDT-SWAP": -0.00008}
    )
    assert fake.calls == [(FUNDING_URL, {"instId": "ANY"})]
    # Cached for the day: a second call makes no request.
    assert client.fetch_funding(["BTC", "ETH", "SOL", "XRP", "ADA", "DOT", "DOGE"]) == funding
    assert len(fake.calls) == 1


@pytest.mark.parametrize(
    "payload",
    [
        {"code": "50011", "msg": "Rate limit reached", "data": []},
        {"code": "0", "data": {"not": "a list"}},
        ["not", "an", "object"],
    ],
)
def test_okx_errors_leave_funding_out(tmp_path, monkeypatch, payload):
    monkeypatch.setattr(data_client, "requests", _Requests({FUNDING_URL: payload}))
    assert DataClient(str(tmp_path), quiet=True).fetch_funding(["BTC"]) == {}


@pytest.mark.parametrize(
    "url",
    [
        f"{COINGECKO_BASE}/global",
        f"{COINGECKO_BASE}/coins/markets",
        f"{COINGECKO_BASE}/coins/bitcoin/market_chart",
        FUNDING_URL,
    ],
)
def test_public_endpoints_are_allowed(tmp_path, monkeypatch, url):
    fake = _Requests({url: {"ok": 1}})
    monkeypatch.setattr(data_client, "requests", fake)
    assert DataClient(str(tmp_path), quiet=True)._get(url) == {"ok": 1}


@pytest.mark.parametrize(
    "url",
    [
        f"{OKX_BASE}/api/v5/trade/order",
        f"{OKX_BASE}/api/v5/trade/cancel-order",
        f"{OKX_BASE}/api/v5/account/balance",
        f"{OKX_BASE}/api/v5/asset/withdrawal",
        f"{OKX_BASE}{OKX_FUNDING_PATH}/../../trade/order",
        f"{FUNDING_URL}?instId=ANY",
        "http://openapi.okx.com/api/v5/public/funding-rate",
        "https://fapi.binance.com/fapi/v1/premiumIndex",
        f"{COINGECKO_BASE}/coins/../../private/market_chart",
        f"{COINGECKO_BASE}/coins/markets/extra",
    ],
)
def test_any_other_url_is_refused_before_a_request(tmp_path, monkeypatch, url):
    fake = _Requests({})
    monkeypatch.setattr(data_client, "requests", fake)
    with pytest.raises(ValueError, match="not an allowed public market-data endpoint"):
        DataClient(str(tmp_path), quiet=True)._get(url)
    assert fake.calls == []


def test_the_client_has_no_write_or_authenticated_request():
    source = inspect.getsource(data_client)
    for forbidden in (
        "requests.post",
        "requests.put",
        "requests.delete",
        "requests.patch",
        "requests.request",
        "OK-ACCESS",
        "Authorization",
        "API_KEY",
        "api_key",
    ):
        assert forbidden not in source, forbidden


def test_live_snapshot_requests_only_public_endpoints(tmp_path, monkeypatch):
    closes = [[i, 100.0 + i] for i in range(400)]
    fake = _Requests(
        {
            f"{COINGECKO_BASE}/coins/markets": [
                {"id": "bitcoin", "symbol": "btc"},
                {"id": "tether", "symbol": "usdt"},  # stablecoin: excluded
                {"id": "ethereum", "symbol": "eth"},
            ],
            "*market_chart": {"prices": closes},
            f"{COINGECKO_BASE}/global": {"data": {"market_cap_percentage": {"btc": 57.5}}},
            FUNDING_URL: {"code": "0", "data": [_row("BTC-USDT-SWAP", "0.00005", 4)]},
        }
    )
    monkeypatch.setattr(data_client, "requests", fake)
    monkeypatch.setattr(data_client.time, "sleep", lambda _s: None)

    snapshot = DataClient(str(tmp_path), top_n=2, quiet=True).build_snapshot()
    assert sorted(snapshot["series"]) == ["BTC", "ETH"]
    assert snapshot["funding"] == pytest.approx({"BTC-USDT-SWAP": 0.0001})
    urls = [url for url, _params in fake.calls]
    assert urls == [
        f"{COINGECKO_BASE}/coins/markets",
        f"{COINGECKO_BASE}/coins/bitcoin/market_chart",
        f"{COINGECKO_BASE}/coins/ethereum/market_chart",
        f"{COINGECKO_BASE}/global",
        FUNDING_URL,
    ]
    assert all(any(p.match(url) for p in data_client.PUBLIC_ENDPOINTS) for url in urls)
