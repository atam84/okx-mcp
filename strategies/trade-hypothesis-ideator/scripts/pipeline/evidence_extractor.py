"""Extract and format evidence signals from normalized input bundle."""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any

from pipeline.normalize import market_of

# Crypto (okx-mcp adaptation): structural facts of the market, given to the prompt next
# to the evidence. They are constraints on what a hypothesis can assume, not evidence
# that an edge exists.
CRYPTO_MARKET_STRUCTURE = [
    "OKX trades 24/7: there is no session open and no opening gap (CME futures gaps and "
    "exchange outages excepted); daily bars are UTC days (OKX 1Dutc).",
    "Perpetual swaps exchange funding every 8 hours, every 4 hours on many contracts; "
    "extreme funding marks crowded positioning and is a cost for the crowded side.",
    "OKX publishes open interest, funding history and liquidation orders as public data; "
    "a hypothesis that uses them needs them in the feature inventory.",
    "Most altcoin moves are largely BTC's move: an edge must hold beyond BTC beta "
    "(residual-edge-analyzer with a BTC baseline).",
    "Costs per round trip: OKX taker fees (0.10% Spot, 0.05% perpetual per side), "
    "slippage, and funding while a perpetual is held (backtest-expert --market "
    "crypto-spot or crypto-perp).",
    "Spot cannot be shorted; shorts use perpetual swaps. Leverage adds liquidation risk "
    "that can come before the stop.",
    "Liquidity thins at weekends and varies across the Asia, Europe and US sessions.",
]


@dataclass
class EvidenceSummary:
    """Canonical evidence summary used by prompt generation."""

    primary_issues: list[str]
    regime_characteristics: list[str]
    winning_patterns: list[str]
    losing_patterns: list[str]
    available_features: list[str]
    rejected_directions: list[str]
    execution_constraints: list[str]
    market: str = "stock"
    market_structure: list[str] = field(default_factory=list)


def extract_evidence(normalized: dict) -> EvidenceSummary:
    """Extract structured evidence fields from a normalized input bundle."""
    strategy_context = normalized.get("strategy_context") if isinstance(normalized, dict) else {}
    market_context = normalized.get("market_context") if isinstance(normalized, dict) else {}
    trade_log_summary = normalized.get("trade_log_summary") if isinstance(normalized, dict) else {}
    constraints = normalized.get("constraints") if isinstance(normalized, dict) else {}

    strategy_context = strategy_context if isinstance(strategy_context, dict) else {}
    market_context = market_context if isinstance(market_context, dict) else {}
    trade_log_summary = trade_log_summary if isinstance(trade_log_summary, dict) else {}
    constraints = constraints if isinstance(constraints, dict) else {}

    primary_issues = _as_list_of_str(strategy_context.get("known_pain_points"))

    regime_characteristics = _as_list_of_str(market_context.get("regime_tags")) + _as_list_of_str(
        market_context.get("observations")
    )

    winning_patterns = _as_list_of_str(trade_log_summary.get("common_winner_traits"))
    losing_patterns = _as_list_of_str(trade_log_summary.get("common_loser_traits"))

    available_features = _as_list_of_str(normalized.get("feature_inventory"))

    rejected_directions: list[str] = []
    for snippet in normalized.get("journal_snippets", []):
        if not isinstance(snippet, dict):
            continue
        outcome = str(snippet.get("outcome", "")).strip().lower()
        if outcome == "promising":
            continue
        note = str(snippet.get("note", "")).strip()
        if note:
            rejected_directions.append(f"[{outcome or 'unknown'}] {note}")

    execution_constraints = _as_list_of_str(
        constraints.get("execution_constraints")
    ) + _as_list_of_str(constraints.get("risk_constraints"))

    return EvidenceSummary(
        primary_issues=primary_issues,
        regime_characteristics=regime_characteristics,
        winning_patterns=winning_patterns,
        losing_patterns=losing_patterns,
        available_features=available_features,
        rejected_directions=rejected_directions,
        execution_constraints=execution_constraints,
        market=market_of(normalized),
        market_structure=(
            list(CRYPTO_MARKET_STRUCTURE) if market_of(normalized) == "crypto" else []
        ),
    )


def format_evidence_for_prompt(summary: EvidenceSummary) -> str:
    """Format evidence summary into a deterministic prompt-friendly markdown block."""
    sections = [
        ("Primary issues", summary.primary_issues),
        ("Regime characteristics", summary.regime_characteristics),
        ("Winning patterns", summary.winning_patterns),
        ("Losing patterns", summary.losing_patterns),
        ("Available features", summary.available_features),
        ("Rejected directions", summary.rejected_directions),
        ("Execution constraints", summary.execution_constraints),
    ]
    if summary.market_structure:
        sections.append(("Market structure (crypto)", summary.market_structure))

    lines: list[str] = []
    for title, items in sections:
        lines.append(f"## {title}")
        if not items:
            lines.append("- (none)")
        else:
            lines.extend(f"- {item}" for item in items)
        lines.append("")

    return "\n".join(lines).strip() + "\n"


def _as_list_of_str(value: Any) -> list[str]:
    if not isinstance(value, list):
        return []
    return [str(item) for item in value if isinstance(item, str) and item.strip()]
