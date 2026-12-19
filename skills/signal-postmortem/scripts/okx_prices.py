"""Daily closes of OKX instruments, for crypto signal postmortems (okx-mcp adaptation).

Reads OKX's public market data, with no API key and nothing but GET requests to one
endpoint: ``/api/v5/market/history-candles`` with UTC daily candles (``bar=1Dutc``).
OKX returns them newest first, at most 300 per request; ``after`` pages to older ones.
The rate limit is 20 requests per 2 seconds per IP.

Only settled candles are kept: the candle of the current UTC day is still open, and a
postmortem must not be scored on a price that can still move.

A copy of trader-memory-core's ``okx_price_adapter``: each skill is packaged on its own
and does not import another skill's code.
"""

from __future__ import annotations

import json
import math
import re
import time
import urllib.parse
import urllib.request
from datetime import datetime, timezone

OKX_BASE_URL = "https://openapi.okx.com"
CANDLES_PATH = "/api/v5/market/history-candles"
PAGE_LIMIT = 300
MAX_PAGES = 20
DAY_MS = 86_400_000
# OKX's edge refuses urllib's default "Python-urllib/x.y" user agent with HTTP 403.
USER_AGENT = "okx-mcp-signal-postmortem/1.0"

# An OKX instrument a signal can name: a Spot pair (BTC-USDT), a perpetual swap
# (BTC-USDT-SWAP) or a dated future (BTC-USDT-261225). The quote must be one OKX
# lists, so a share class such as BRK-B is never read as a crypto instrument.
_OKX_INSTRUMENT_RE = re.compile(
    r"^[A-Z0-9]{1,20}-(USDT|USDC|USD|BTC|ETH|OKB|EUR|DAI)(-SWAP|-\d{6})?$"
)


def is_okx_instrument(ticker: object) -> bool:
    return isinstance(ticker, str) and bool(_OKX_INSTRUMENT_RE.match(ticker.strip().upper()))


def _day_ms(day: str) -> int:
    parsed = datetime.strptime(day, "%Y-%m-%d").replace(tzinfo=timezone.utc)
    return int(parsed.timestamp() * 1000)


def _ms_day(ms: int) -> str:
    return datetime.fromtimestamp(ms / 1000, tz=timezone.utc).strftime("%Y-%m-%d")


def fetch_okx_closes(
    ticker: str,
    start_date: str,
    end_date: str,
    *,
    opener=None,
    base_url: str = OKX_BASE_URL,
    timeout: float = 15,
    page_delay: float = 0.11,
) -> dict[str, float]:
    """Settled UTC daily closes from start_date to end_date (both included).

    Returns {"YYYY-MM-DD": close}, the same shape as the FMP fetcher.

    Raises:
        ValueError: On an invalid instrument, date range or OKX response.
        urllib.error.URLError: On network errors.
    """
    inst_id = str(ticker).strip().upper()
    if not is_okx_instrument(inst_id):
        raise ValueError(f"{ticker!r} is not an OKX instrument such as BTC-USDT or BTC-USDT-SWAP")
    start, end = _day_ms(start_date), _day_ms(end_date)
    if end < start:
        raise ValueError(f"end date {end_date} is before start date {start_date}")
    open_url = opener or urllib.request.urlopen

    closes: dict[int, float] = {}
    after = end + DAY_MS  # candles that open before the day after end_date
    for page in range(MAX_PAGES):
        if page:
            time.sleep(page_delay)
        rows = _fetch(open_url, base_url, inst_id, after, timeout)
        if not rows:
            break
        oldest = min(ts for ts, _, _ in rows)
        for ts, close, settled in rows:
            if settled and start <= ts <= end:
                closes[ts] = close
        if oldest <= start or len(rows) < PAGE_LIMIT:
            break
        after = oldest
    return {_ms_day(ts): closes[ts] for ts in sorted(closes)}


def _fetch(open_url, base_url: str, inst_id: str, after: int, timeout: float):
    query = urllib.parse.urlencode(
        {"instId": inst_id, "bar": "1Dutc", "after": str(after), "limit": str(PAGE_LIMIT)}
    )
    request = urllib.request.Request(
        f"{base_url.rstrip('/')}{CANDLES_PATH}?{query}",
        headers={"Accept": "application/json", "User-Agent": USER_AGENT},
    )
    with open_url(request, timeout=timeout) as response:
        payload = json.loads(response.read().decode("utf-8"))
    if not isinstance(payload, dict) or str(payload.get("code")) != "0":
        code = payload.get("code") if isinstance(payload, dict) else None
        message = payload.get("msg") if isinstance(payload, dict) else None
        raise ValueError(f"OKX candles for {inst_id}: error code {code} ({message})")
    data = payload.get("data")
    if not isinstance(data, list):
        raise ValueError(f"OKX candles for {inst_id}: unexpected response")
    rows = []
    for row in data:
        # [ts, open, high, low, close, vol, volCcy, volCcyQuote, confirm]
        if not isinstance(row, list) or len(row) < 5:
            raise ValueError(f"OKX candles for {inst_id}: malformed candle {row!r}")
        try:
            ts, close = int(row[0]), float(row[4])
        except (TypeError, ValueError) as exc:
            raise ValueError(f"OKX candles for {inst_id}: malformed candle {row!r}") from exc
        if not math.isfinite(close) or close <= 0:
            raise ValueError(f"OKX candles for {inst_id}: invalid close {row[4]!r}")
        settled = len(row) < 9 or str(row[8]) == "1"
        rows.append((ts, close, settled))
    return rows
