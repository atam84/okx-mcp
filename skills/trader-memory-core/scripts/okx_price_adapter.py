"""OKX price adapter for MAE/MFE: daily closes from OKX's public market data.

Same interface as FMPPriceAdapter (``get_daily_closes``), for crypto theses
whose ticker is an OKX instrument ID such as BTC-USDT (Spot) or
BTC-USDT-SWAP (perpetual swap). No API key: it reads the public endpoint
``GET /api/v5/market/history-candles`` (rate limit 20 requests per 2 seconds
per IP) with UTC daily candles (``bar=1Dutc``), which OKX returns newest
first, at most 300 per request; ``after`` pages to older candles.
"""

from __future__ import annotations

import json
import logging
import math
import re
import time
import urllib.parse
import urllib.request
from datetime import datetime, timezone

logger = logging.getLogger(__name__)

OKX_BASE_URL = "https://openapi.okx.com"
CANDLES_PATH = "/api/v5/market/history-candles"
PAGE_LIMIT = 300
# 20 pages of 300 days reach back more than 16 years: no thesis is longer.
MAX_PAGES = 20
DAY_MS = 86_400_000
USER_AGENT = "okx-mcp-trader-memory/1.0"

_INSTRUMENT_RE = re.compile(r"^[A-Z0-9]{1,20}(-[A-Z0-9_]{1,20}){1,4}$")


def _day_ms(day: str) -> int:
    """Midnight UTC of a YYYY-MM-DD date, in Unix milliseconds."""
    parsed = datetime.strptime(day, "%Y-%m-%d").replace(tzinfo=timezone.utc)
    return int(parsed.timestamp() * 1000)


def _ms_day(ms: int) -> str:
    return datetime.fromtimestamp(ms / 1000, tz=timezone.utc).strftime("%Y-%m-%d")


class OKXPriceAdapter:
    """Fetch UTC daily close prices of an OKX instrument."""

    source = "okx_daily_close"

    def __init__(
        self,
        base_url: str = OKX_BASE_URL,
        *,
        opener=None,
        timeout: float = 15,
        page_delay: float = 0.11,
    ):
        self.base_url = base_url.rstrip("/")
        self._open = opener or urllib.request.urlopen
        self.timeout = timeout
        self.page_delay = page_delay

    def get_daily_closes(self, ticker: str, from_date: str, to_date: str) -> list[dict]:
        """Return daily closes from from_date to to_date (both included), oldest first.

        Args:
            ticker: OKX instrument ID, e.g. "BTC-USDT" or "BTC-USDT-SWAP".
            from_date: Start date "YYYY-MM-DD" (UTC).
            to_date: End date "YYYY-MM-DD" (UTC).

        Returns:
            List of {"date": "YYYY-MM-DD", "close": float}. Today's candle,
            when in range, is still open: its close is the latest price.

        Raises:
            ValueError: On an invalid instrument, date range or OKX response.
            urllib.error.URLError: On network errors.
        """
        inst_id = str(ticker).strip().upper()
        if not _INSTRUMENT_RE.match(inst_id):
            raise ValueError(
                f"{ticker!r} is not an OKX instrument ID such as BTC-USDT or BTC-USDT-SWAP"
            )
        start, end = _day_ms(from_date), _day_ms(to_date)
        if end < start:
            raise ValueError(f"to_date {to_date} is before from_date {from_date}")

        closes: dict[int, float] = {}
        after = end + DAY_MS  # candles that open before the day after to_date
        for page in range(MAX_PAGES):
            if page:
                time.sleep(self.page_delay)
            rows = self._fetch(inst_id, after)
            if not rows:
                break
            oldest = None
            for ts, close in rows:
                oldest = ts if oldest is None else min(oldest, ts)
                if start <= ts <= end:
                    closes[ts] = close
            if oldest is None or oldest <= start or len(rows) < PAGE_LIMIT:
                break
            after = oldest
        if not closes:
            logger.warning("No OKX candles for %s (%s to %s)", inst_id, from_date, to_date)
        return [{"date": _ms_day(ts), "close": closes[ts]} for ts in sorted(closes)]

    def _fetch(self, inst_id: str, after: int) -> list[tuple[int, float]]:
        query = urllib.parse.urlencode(
            {"instId": inst_id, "bar": "1Dutc", "after": str(after), "limit": str(PAGE_LIMIT)}
        )
        # OKX's edge refuses urllib's default "Python-urllib/x.y" user agent
        # with HTTP 403, so the adapter names itself.
        request = urllib.request.Request(
            f"{self.base_url}{CANDLES_PATH}?{query}",
            headers={"Accept": "application/json", "User-Agent": USER_AGENT},
        )
        with self._open(request, timeout=self.timeout) as response:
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
            rows.append((ts, close))
        return rows
