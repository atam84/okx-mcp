#!/usr/bin/env python3
"""Deterministic trade performance coach.

Reviews closed trades / partial closes / monthly aggregates for process,
risk, execution, and possible behavior-pattern findings. This script is
advisory process-review tooling only; it does not produce trade signals or
broker instructions.

Crypto (okx-mcp adaptation): a record may also carry the trade's direction
(LONG/SHORT), a crypto-regime-analyzer zone as planned.market_regime, the
pre-trade-discipline-gate and drawdown-circuit-breaker decisions in force when
the order was placed, and the leverage and estimated liquidation price of a
perpetual swap. Each is optional: a record without them is reviewed exactly as
before.
"""

from __future__ import annotations

import argparse
import json
import math
import re
import sys
from dataclasses import dataclass
from datetime import datetime, timezone
from decimal import Decimal, InvalidOperation, localcontext
from pathlib import Path
from typing import Any

DISCLAIMER = (
    "This review is for trading-process improvement only. It is not financial "
    "advice, investment advice, therapy, mental-health diagnosis, or a trading "
    "signal. The human trader remains responsible for all decisions and risk."
)

ALLOWED_ACTIONS = ["accept_rules", "modify_rules", "defer", "journal_only"]

# Crypto (okx-mcp). crypto-regime-analyzer zones are descriptive: RISK_OFF argues
# against a new long, not against a short. The exposure instructions
# (restrictive, cash_priority) still apply to every direction.
CRYPTO_DEFENSIVE_ZONES = {"risk_off"}
DIRECTIONS = {"LONG", "SHORT"}
PRE_TRADE_GATE_DECISIONS = {"GO", "REVIEW_REQUIRED", "NO_GO", "NO_ACTIONABLE_ORDERS"}
CIRCUIT_BREAKER_DECISIONS = {"TRADING_ALLOWED", "COOLDOWN", "HALTED"}


@dataclass(frozen=True)
class Finding:
    rule: str
    status: str
    evidence: str
    severity: str

    def to_dict(self) -> dict[str, str]:
        return {
            "rule": self.rule,
            "status": self.status,
            "evidence": self.evidence,
            "severity": self.severity,
        }


@dataclass(frozen=True)
class RiskNote:
    topic: str
    finding: str
    severity: str
    evidence: str

    def to_dict(self) -> dict[str, str]:
        return {
            "topic": self.topic,
            "finding": self.finding,
            "severity": self.severity,
            "evidence": self.evidence,
        }


@dataclass(frozen=True)
class ExecutionFinding:
    phase: str
    finding: str
    evidence: str
    severity: str

    def to_dict(self) -> dict[str, str]:
        return {
            "phase": self.phase,
            "finding": self.finding,
            "evidence": self.evidence,
            "severity": self.severity,
        }


@dataclass(frozen=True)
class BehaviorTag:
    tag: str
    confidence: str
    evidence: str
    reflection_question: str

    def to_dict(self) -> dict[str, str]:
        return {
            "tag": self.tag,
            "confidence": self.confidence,
            "evidence": self.evidence,
            "reflection_question": self.reflection_question,
        }


def load_record(path: Path) -> dict[str, Any]:
    """Load JSON, or YAML if PyYAML is available."""
    text = path.read_text(encoding="utf-8")
    if path.suffix.lower() in {".yaml", ".yml"}:
        try:
            import yaml  # type: ignore
        except ImportError as exc:  # pragma: no cover - environment dependent
            raise RuntimeError(
                "PyYAML is required for YAML input; use JSON or install pyyaml"
            ) from exc
        data = yaml.safe_load(text)
    else:
        data = json.loads(text)
    if not isinstance(data, dict):
        raise ValueError(f"{path} must contain a JSON/YAML object")
    return data


def deep_get(data: dict[str, Any], *keys: str, default: Any = None) -> Any:
    current: Any = data
    for key in keys:
        if not isinstance(current, dict) or key not in current:
            return default
        current = current[key]
    return current


def number(value: Any) -> Decimal | None:
    if value is None:
        return None
    if isinstance(value, bool):
        return None
    try:
        exact = Decimal(str(value))
        if not exact.is_finite() or exact < 0:
            return None
        result = float(value)
    except (TypeError, ValueError, OverflowError, InvalidOperation):
        return None
    return exact if math.isfinite(result) and (result != 0 or exact == 0) else None


def _threshold(reference: Decimal, multiplier: str) -> Decimal:
    with localcontext() as ctx:
        ctx.prec = len(reference.as_tuple().digits) + len(multiplier)
        return reference * Decimal(multiplier)


NUMERIC_FIELDS = (
    ("planned", "risk_r"),
    ("actual", "risk_r"),
    ("risk_plan", "max_risk_per_trade_r"),
    ("actual", "portfolio_heat_r"),
    ("risk_plan", "max_portfolio_heat_r"),
    ("monthly", "consecutive_losses"),
    # Crypto perpetual swaps (okx-mcp).
    ("actual", "leverage"),
    ("risk_plan", "max_leverage"),
    ("actual", "liquidation_price"),
    ("actual", "stop"),
    ("planned", "stop"),
)
LEVERAGE_FIELDS = {"leverage", "max_leverage"}


def validate_numeric_inputs(record: dict[str, Any]) -> None:
    """Reject invalid supplied evidence before it can look like missing data."""
    for section, key in NUMERIC_FIELDS:
        value = deep_get(record, section, key)
        if value is None:
            continue
        parsed = number(value)
        if parsed is None or (
            key == "consecutive_losses"
            and Decimal(str(value)) != Decimal(str(value)).to_integral_value()
        ):
            requirement = "a finite nonnegative number"
            if key == "consecutive_losses":
                requirement = "a finite nonnegative whole number"
            raise ValueError(f"{section}.{key} must be {requirement}; booleans are invalid")
        if key in LEVERAGE_FIELDS and parsed < 1:
            raise ValueError(f"{section}.{key} must be at least 1 (1x is no leverage)")
    validate_crypto_inputs(record)


def _decision(record: dict[str, Any], key: str) -> str | None:
    value = deep_get(record, "planned", key)
    return value.strip().upper() if isinstance(value, str) else value


def validate_crypto_inputs(record: dict[str, Any]) -> None:
    """Reject a direction or a gate/breaker decision this reviewer cannot read,
    rather than treating it as absent."""
    for section in (None, "planned", "actual"):
        value = (
            record.get("direction") if section is None else deep_get(record, section, "direction")
        )
        if value is None:
            continue
        if not isinstance(value, str) or value.strip().upper() not in DIRECTIONS:
            where = "direction" if section is None else f"{section}.direction"
            raise ValueError(f"{where} must be LONG or SHORT, got {value!r}")
    for key, allowed in (
        ("pre_trade_gate", PRE_TRADE_GATE_DECISIONS),
        ("circuit_breaker", CIRCUIT_BREAKER_DECISIONS),
    ):
        value = _decision(record, key)
        if value is not None and value not in allowed:
            raise ValueError(
                f"planned.{key} must be one of {', '.join(sorted(allowed))}, got {value!r}"
            )


def trade_direction(record: dict[str, Any]) -> str | None:
    """LONG or SHORT from the record; LONG by default, except for a perpetual swap,
    which can be either and stays None until the record says."""
    for value in (
        record.get("direction"),
        deep_get(record, "planned", "direction"),
        deep_get(record, "actual", "direction"),
    ):
        if isinstance(value, str) and value.strip().upper() in DIRECTIONS:
            return value.strip().upper()
    if str(record.get("ticker") or "").upper().endswith("-SWAP"):
        return None
    return "LONG"


def boolish(value: Any) -> bool:
    if isinstance(value, bool):
        return value
    if isinstance(value, str):
        return value.strip().lower() in {"1", "true", "yes", "y"}
    return bool(value)


def collect_text(record: dict[str, Any]) -> str:
    parts: list[str] = []
    for path in [
        ("journal", "reflection"),
        ("journal", "notes"),
        ("postmortem", "notes"),
        ("postmortem", "root_cause_notes"),
        ("planned", "thesis"),
        ("summary",),
    ]:
        value = deep_get(record, *path)
        if isinstance(value, list):
            parts.extend(str(x) for x in value)
        elif value:
            parts.append(str(value))
    emotions = deep_get(record, "journal", "emotions")
    if isinstance(emotions, list):
        parts.extend(str(x) for x in emotions)
    return "\n".join(parts).lower()


def evaluate_process_adherence(record: dict[str, Any]) -> list[Finding]:
    findings: list[Finding] = []
    thesis_recorded = deep_get(record, "planned", "thesis_recorded_before_entry")
    if thesis_recorded is False:
        findings.append(
            Finding(
                "pre_entry_thesis_record",
                "missed",
                "planned.thesis_recorded_before_entry is false",
                "warning",
            )
        )
    elif thesis_recorded is None:
        findings.append(
            Finding(
                "pre_entry_thesis_record",
                "unclear",
                "No explicit thesis_recorded_before_entry field was provided",
                "warning",
            )
        )
    else:
        findings.append(
            Finding(
                "pre_entry_thesis_record",
                "met",
                "A pre-entry thesis record is present",
                "info",
            )
        )

    setup_confirmed = deep_get(record, "planned", "setup_confirmed")
    entry_before_confirmation = boolish(
        deep_get(record, "actual", "entry_before_confirmation", default=False)
    )
    if entry_before_confirmation or setup_confirmed is False:
        findings.append(
            Finding(
                "setup_confirmation",
                "missed",
                "Entry appears to have occurred before planned setup confirmation",
                "critical",
            )
        )

    regime = str(deep_get(record, "planned", "market_regime", default="unknown")).lower()
    traded_against_regime = boolish(
        deep_get(record, "actual", "traded_against_regime", default=False)
    )
    direction = trade_direction(record)
    defensive_crypto_long = regime in CRYPTO_DEFENSIVE_ZONES and direction == "LONG"
    if (
        traded_against_regime
        or regime in {"restrictive", "cash_priority", "cash-priority"}
        or defensive_crypto_long
    ):
        findings.append(
            Finding(
                "market_regime_gate",
                "missed",
                f"Trade was taken while market_regime={regime!r} or actual.traded_against_regime=true",
                "critical",
            )
        )
    elif regime in CRYPTO_DEFENSIVE_ZONES and direction is None:
        findings.append(
            Finding(
                "market_regime_gate",
                "unclear",
                f"market_regime={regime!r} argues against a long but the record has no direction",
                "warning",
            )
        )

    findings.extend(evaluate_trading_gates(record))

    stop_moved = boolish(deep_get(record, "actual", "stop_moved", default=False))
    stop_move_planned = boolish(deep_get(record, "actual", "stop_move_planned", default=False))
    if stop_moved and not stop_move_planned:
        findings.append(
            Finding(
                "stop_change_rule",
                "missed",
                "Stop was moved after entry without evidence of a pre-defined stop-change rule",
                "critical",
            )
        )

    return findings


def evaluate_trading_gates(record: dict[str, Any]) -> list[Finding]:
    """The okx-mcp order flow: crypto regime, then the drawdown circuit breaker, then
    the pre-trade discipline gate, and an order only on GO. Each check runs only when
    the record carries that decision."""
    findings: list[Finding] = []
    gate = _decision(record, "pre_trade_gate")
    if gate == "GO":
        findings.append(Finding("pre_trade_gate", "met", "The pre-trade gate returned GO", "info"))
    elif gate == "REVIEW_REQUIRED":
        findings.append(
            Finding(
                "pre_trade_gate",
                "missed",
                "The order was placed while the pre-trade gate asked for a review "
                "(planned.pre_trade_gate=REVIEW_REQUIRED)",
                "warning",
            )
        )
    elif gate in {"NO_GO", "NO_ACTIONABLE_ORDERS"}:
        findings.append(
            Finding(
                "pre_trade_gate",
                "missed",
                f"The order was placed although the pre-trade gate returned {gate}",
                "critical",
            )
        )

    breaker = _decision(record, "circuit_breaker")
    if breaker == "TRADING_ALLOWED":
        findings.append(
            Finding("circuit_breaker", "met", "The circuit breaker allowed trading", "info")
        )
    elif breaker in {"COOLDOWN", "HALTED"}:
        findings.append(
            Finding(
                "circuit_breaker",
                "missed",
                f"A new position was opened while the drawdown circuit breaker was {breaker}",
                "critical",
            )
        )
    return findings


def evaluate_leverage(record: dict[str, Any]) -> list[RiskNote]:
    """Perpetual swaps: leverage against the plan, and the liquidation price against
    the stop. A liquidation reached before the stop means the stop never limited the
    loss: the position could be closed out first."""
    notes: list[RiskNote] = []
    leverage = number(deep_get(record, "actual", "leverage"))
    max_leverage = number(deep_get(record, "risk_plan", "max_leverage"))
    if leverage is not None and max_leverage is not None:
        if leverage > max_leverage:
            notes.append(
                RiskNote(
                    "leverage",
                    "Leverage exceeded the provided maximum.",
                    "critical",
                    f"actual.leverage={leverage:g}, risk_plan.max_leverage={max_leverage:g}",
                )
            )
        else:
            notes.append(
                RiskNote(
                    "leverage",
                    "Leverage was within the provided maximum.",
                    "info",
                    f"actual.leverage={leverage:g}, risk_plan.max_leverage={max_leverage:g}",
                )
            )

    liquidation = number(deep_get(record, "actual", "liquidation_price"))
    if liquidation is None:
        return notes
    stop = number(deep_get(record, "actual", "stop"))
    stop_field = "actual.stop"
    if stop is None:
        stop, stop_field = number(deep_get(record, "planned", "stop")), "planned.stop"
    direction = trade_direction(record)
    if stop is None or direction is None:
        notes.append(
            RiskNote(
                "leverage",
                "The liquidation price cannot be checked against the stop.",
                "warning",
                "actual.liquidation_price is set but the stop or the direction is missing",
            )
        )
        return notes
    evidence = f"{direction} with actual.liquidation_price={liquidation:g}, {stop_field}={stop:g}"
    before_stop = liquidation >= stop if direction == "LONG" else liquidation <= stop
    if before_stop:
        notes.append(
            RiskNote(
                "leverage",
                "The estimated liquidation price came at or before the stop, so the stop "
                "could not limit the loss.",
                "critical",
                evidence,
            )
        )
    else:
        notes.append(
            RiskNote(
                "leverage",
                "The estimated liquidation price was beyond the stop.",
                "info",
                evidence,
            )
        )
    return notes


def evaluate_risk_discipline(record: dict[str, Any]) -> list[RiskNote]:
    notes: list[RiskNote] = []
    actual_r = number(deep_get(record, "actual", "risk_r"))
    planned_r = number(deep_get(record, "planned", "risk_r"))
    max_r = number(deep_get(record, "risk_plan", "max_risk_per_trade_r"))
    reference_r = max_r if max_r is not None else planned_r
    if actual_r is not None and reference_r is not None:
        if actual_r > _threshold(reference_r, "1.25"):
            notes.append(
                RiskNote(
                    "position_size",
                    "Actual risk materially exceeded the planned or maximum risk.",
                    "critical",
                    f"actual.risk_r={actual_r:g}, reference_r={reference_r:g}",
                )
            )
        elif actual_r > reference_r:
            notes.append(
                RiskNote(
                    "position_size",
                    "Actual risk exceeded the plan by a small amount.",
                    "warning",
                    f"actual.risk_r={actual_r:g}, reference_r={reference_r:g}",
                )
            )
        else:
            notes.append(
                RiskNote(
                    "position_size",
                    "Actual risk was within the provided risk limit.",
                    "info",
                    f"actual.risk_r={actual_r:g}, reference_r={reference_r:g}",
                )
            )
    else:
        notes.append(
            RiskNote(
                "position_size",
                "Risk comparison is unclear because actual risk or risk plan is missing.",
                "warning",
                "Missing actual.risk_r, planned.risk_r, or risk_plan.max_risk_per_trade_r",
            )
        )

    heat = number(deep_get(record, "actual", "portfolio_heat_r"))
    max_heat = number(deep_get(record, "risk_plan", "max_portfolio_heat_r"))
    if heat is not None and max_heat is not None:
        if heat > max_heat:
            notes.append(
                RiskNote(
                    "portfolio_heat",
                    "Portfolio heat exceeded the provided maximum.",
                    "critical",
                    f"portfolio_heat_r={heat:g}, max_portfolio_heat_r={max_heat:g}",
                )
            )
        elif heat > _threshold(max_heat, "0.9"):
            notes.append(
                RiskNote(
                    "portfolio_heat",
                    "Portfolio heat is close to the provided maximum.",
                    "warning",
                    f"portfolio_heat_r={heat:g}, max_portfolio_heat_r={max_heat:g}",
                )
            )

    consecutive_losses = number(deep_get(record, "monthly", "consecutive_losses"))
    if consecutive_losses is not None and consecutive_losses >= 3:
        notes.append(
            RiskNote(
                "drawdown",
                "Consecutive losses are elevated; consider temporary review-only mode.",
                "critical" if consecutive_losses >= 4 else "warning",
                f"monthly.consecutive_losses={consecutive_losses:g}",
            )
        )

    notes.extend(evaluate_leverage(record))
    return notes


def evaluate_execution_quality(record: dict[str, Any]) -> list[ExecutionFinding]:
    findings: list[ExecutionFinding] = []
    if boolish(deep_get(record, "actual", "entry_before_confirmation", default=False)):
        findings.append(
            ExecutionFinding(
                "entry",
                "Entry appears to have occurred before planned confirmation.",
                "actual.entry_before_confirmation is true",
                "critical",
            )
        )
    else:
        findings.append(
            ExecutionFinding(
                "entry",
                "No explicit early-entry issue was detected from the provided record.",
                "actual.entry_before_confirmation is false or absent",
                "info",
            )
        )

    if boolish(deep_get(record, "actual", "stop_moved", default=False)):
        severity = (
            "warning"
            if boolish(deep_get(record, "actual", "stop_move_planned", default=False))
            else "critical"
        )
        findings.append(
            ExecutionFinding(
                "stop",
                "Stop was moved after entry."
                if severity == "warning"
                else "Stop was moved without a documented pre-defined rule.",
                "actual.stop_moved is true",
                severity,
            )
        )

    if boolish(deep_get(record, "actual", "premature_exit", default=False)):
        findings.append(
            ExecutionFinding(
                "exit",
                "Exit appears to have occurred before planned invalidation or target rules.",
                "actual.premature_exit is true",
                "warning",
            )
        )

    return findings


def has_any(text: str, patterns: list[str]) -> bool:
    return any(re.search(pattern, text) for pattern in patterns)


def detect_behavioral_patterns(
    record: dict[str, Any], findings: list[Finding], notes: list[RiskNote]
) -> list[BehaviorTag]:
    text = collect_text(record)
    tags: list[BehaviorTag] = []

    def add(tag: str, confidence: str, evidence: str, question: str) -> None:
        if tag not in {t.tag for t in tags}:
            tags.append(BehaviorTag(tag, confidence, evidence, question))

    if boolish(deep_get(record, "actual", "entry_before_confirmation", default=False)) or has_any(
        text,
        [
            r"didn'?t want to miss",
            r"fomo",
            r"chase",
            r"miss the move",
            r"moving fast",
            # Crypto slang.
            r"\bap(e|ed|ing) in",
            r"\bpump(ing|ed)?\b",
            r"\bto the moon\b",
        ],
    ):
        add(
            "fomo_entry",
            "medium" if "fomo" not in text else "high",
            "Entry/journal evidence suggests fear of missing a move or entry before confirmation.",
            "What evidence did you have before entry that would not have been available after waiting for confirmation?",
        )

    if has_any(
        text,
        [r"revenge", r"make it back", r"win it back", r"get it back", r"after.*loss", r"\brekt\b"],
    ):
        add(
            "revenge_trade",
            "medium",
            "Journal language suggests a possible attempt to recover prior losses.",
            "Would you have taken this trade if the prior trade had been a winner?",
        )

    if boolish(deep_get(record, "actual", "premature_exit", default=False)) or has_any(
        text, [r"got scared", r"took it off early", r"couldn'?t hold"]
    ):
        add(
            "premature_exit",
            "medium",
            "Exit/journal evidence suggests the trade may have been closed before planned invalidation or target rules.",
            "What rule did the exit satisfy, or was it driven by discomfort?",
        )

    if has_any(text, [r"easy money", r"can'?t lose", r"sure thing", r"increased size after win"]):
        add(
            "overconfidence_after_winner",
            "medium",
            "Journal language suggests possible confidence escalation after a winner.",
            "Did a prior win change the size or quality threshold for this trade?",
        )

    if boolish(deep_get(record, "actual", "stop_moved", default=False)) and not boolish(
        deep_get(record, "actual", "stop_move_planned", default=False)
    ):
        add(
            "stop_moved",
            "high",
            "actual.stop_moved is true and no pre-planned stop-change rule was provided.",
            "Was the new stop part of the plan before entry?",
        )

    # size_creep must require actual evidence that actual.risk_r > reference_r,
    # not just any position_size warning (e.g. missing risk data also produces a warning,
    # but that is not "size creep" — see Blocker 2 from the 2026-05-24 PR-F review).
    actual_r = number(deep_get(record, "actual", "risk_r"))
    max_r = number(deep_get(record, "risk_plan", "max_risk_per_trade_r"))
    planned_r = number(deep_get(record, "planned", "risk_r"))
    reference_r = max_r if max_r is not None else planned_r
    if actual_r is not None and reference_r is not None and actual_r > reference_r:
        add(
            "size_creep",
            "high",
            f"Actual risk exceeded the planned or maximum risk (actual.risk_r={actual_r:g} > reference_r={reference_r:g}).",
            "What would this trade have looked like at the planned risk size?",
        )
    elif any(
        n.topic == "position_size" and n.severity in {"warning", "critical"} for n in notes
    ) and (actual_r is None or reference_r is None):
        add(
            "unknown_size_discipline",
            "medium",
            "Risk discipline could not be assessed because actual.risk_r or risk_plan/planned risk reference is missing.",
            "Can the risk plan or actual risk be recorded for the next trade so size discipline is verifiable?",
        )

    leverage_breach = any(n.topic == "leverage" and n.severity == "critical" for n in notes)
    if leverage_breach:
        add(
            "overleverage",
            "high",
            "Leverage exceeded the plan or put the liquidation price at or before the stop.",
            "At what leverage would the stop have been reached before the liquidation price?",
        )
    elif has_any(text, [r"\b[1-9]\d{1,2}x\b", r"max(imum)? leverage", r"\ball[- ]in\b"]):
        add(
            "overleverage",
            "medium",
            "Journal language mentions high leverage or an all-in position.",
            "What size and leverage did the written plan allow for this trade?",
        )

    if boolish(deep_get(record, "actual", "hesitated", default=False)) or has_any(
        text, [r"hesitat", r"froze", r"missed my entry"]
    ):
        add(
            "hesitation",
            "medium",
            "Journal/action evidence suggests planned execution may have been delayed or missed.",
            "What objective trigger would have removed the need for discretion?",
        )

    if len([f for f in findings if f.severity in {"warning", "critical"}]) >= 3:
        add(
            "rule_drift",
            "medium",
            "Multiple process findings suggest possible rule drift.",
            "Which single rule should be simplified and enforced next session?",
        )

    if not tags:
        tags.append(
            BehaviorTag(
                "no_pattern_detected",
                "low",
                "No behavior pattern was detected from the available evidence.",
                "Is there any additional journal context that should be added before finalizing this review?",
            )
        )

    return tags


def compute_score(findings: list[Any]) -> int:
    score = 100
    for item in findings:
        severity = getattr(item, "severity", "info")
        if severity == "critical":
            score -= 30
        elif severity == "warning":
            score -= 15
        elif severity == "info":
            score -= 0
    return max(0, min(100, score))


def determine_verdict(
    findings: list[Finding],
    notes: list[RiskNote],
    tags: list[BehaviorTag],
    record: dict[str, Any],
    execution: list[ExecutionFinding] | None = None,
) -> str:
    # Blocker 1 (2026-05-24 PR-F review): execution warnings/critical must also escalate
    # the verdict — previously a premature_exit produced an execution finding + behavior
    # tag but the verdict still came out OK because only process/risk were inspected.
    all_severities = [*findings, *notes, *(execution or [])]
    critical_count = sum(1 for x in all_severities if getattr(x, "severity", "") == "critical")
    revenge = any(t.tag == "revenge_trade" for t in tags)
    consecutive_losses = number(deep_get(record, "monthly", "consecutive_losses")) or 0
    if critical_count >= 2 or (revenge and consecutive_losses >= 2) or consecutive_losses >= 4:
        return "COOL_DOWN"
    if critical_count >= 1:
        return "RULE_VIOLATION"
    if any(getattr(x, "severity", "") == "warning" for x in all_severities):
        return "REVIEW_REQUIRED"
    return "OK"


def infer_root_cause(record: dict[str, Any], findings: list[Finding], notes: list[RiskNote]) -> str:
    provided = deep_get(record, "postmortem", "root_cause")
    if provided:
        return str(provided)
    if any(n.topic == "position_size" and n.severity in {"warning", "critical"} for n in notes):
        return "risk_sizing"
    if any(n.topic == "leverage" and n.severity == "critical" for n in notes):
        return "risk_sizing"
    if any(
        f.rule in {"pre_trade_gate", "circuit_breaker"} and f.severity == "critical"
        for f in findings
    ):
        return "rule_violation"
    if any(
        f.rule in {"setup_confirmation", "stop_change_rule"} and f.severity == "critical"
        for f in findings
    ):
        return "execution"
    if any(f.rule == "market_regime_gate" and f.severity == "critical" for f in findings):
        return "market_environment"
    return "unknown"


def next_session_rules(
    verdict: str,
    notes: list[RiskNote],
    tags: list[BehaviorTag],
    findings: list[Finding] | None = None,
) -> list[dict[str, str]]:
    rules: list[dict[str, str]] = []

    def add(rule: str, duration: str, trigger: str, reason: str) -> None:
        if rule not in {r["rule"] for r in rules}:
            rules.append({"rule": rule, "duration": duration, "trigger": trigger, "reason": reason})

    # Blocker 2 follow-up (2026-05-24 PR-F review): the cap-risk rule must
    # only fire when there is explicit evidence that actual risk exceeded the
    # plan (size_creep tag). The missing-risk-data case (unknown_size_discipline)
    # is "unverifiable", not "exceeded", so it gets a different rule asking the
    # trader to record planned/actual risk next time.
    if any(t.tag == "size_creep" for t in tags):
        add(
            "Cap risk at 0.5R for the next two trades unless the trader explicitly modifies the risk plan in the journal.",
            "next_two_trades",
            "size_creep tag",
            "Actual risk exceeded the stated risk plan.",
        )
    elif any(t.tag == "unknown_size_discipline" for t in tags):
        add(
            "On the next trade, record both planned risk_r and actual risk_r in the journal so risk discipline becomes verifiable.",
            "next_trade",
            "unknown_size_discipline tag",
            "Risk discipline could not be assessed because planned or actual risk was missing.",
        )
    if any(t.tag == "fomo_entry" for t in tags):
        add(
            "No new entry without a pre-entry thesis record, invalidation point, and setup-confirmation note.",
            "next_week",
            "possible FOMO entry pattern",
            "The review found evidence of entry before confirmation or fear of missing a move.",
        )
    if any(t.tag == "revenge_trade" for t in tags) or verdict == "COOL_DOWN":
        add(
            "Switch to review-only mode for the next session; do not add new risk until the rule review is journaled.",
            "next_session",
            "possible revenge/cool-down condition",
            "Repeated losses or revenge-trade evidence can escalate risk-taking.",
        )
    if any(t.tag == "stop_moved" for t in tags):
        add(
            "Any stop adjustment must be written before entry; unplanned stop changes require immediate post-trade review.",
            "next_month",
            "unplanned stop move",
            "Stop discipline protects the loss limit and keeps outcomes reviewable.",
        )
    if any(t.tag == "overleverage" for t in tags):
        add(
            "Size the next two trades from the stop with the crypto position sizer, keep leverage "
            "at or below the plan, and drop the order if the estimated liquidation comes before the stop.",
            "next_two_trades",
            "possible overleverage pattern",
            "Leverage beyond the plan lets a liquidation, not the stop, set the loss.",
        )
    if any(
        f.rule in {"pre_trade_gate", "circuit_breaker"} and f.status == "missed"
        for f in findings or []
    ):
        add(
            "Place the next order only after a GO from pre-trade-discipline-gate run on a fresh "
            "crypto regime report and a TRADING_ALLOWED circuit breaker.",
            "next_week",
            "order placed without a GO",
            "The gate and the breaker only protect the account when no order bypasses them.",
        )
    if not rules:
        add(
            "Keep the current process rules unchanged and continue journaling every trade outcome.",
            "next_session",
            "no material process issue detected",
            "The available evidence did not show a rule violation.",
        )
    return rules


def evaluate_crypto_input(record: dict[str, Any]) -> dict[str, Any]:
    """Require reproducible identity and unambiguous structured evidence in MCP."""
    if not isinstance(record, dict):
        raise ValueError("expected a trade record")
    identifier = record.get("review_id") or record.get("trade_id")
    if not isinstance(identifier, str) or not identifier.strip():
        raise ValueError("expected a review_id or trade_id")
    for section in ("planned", "actual", "risk_plan", "monthly", "journal", "postmortem", "summary"):
        if record.get(section) is not None and not isinstance(record[section], dict):
            raise ValueError(f"expected an object for {section}")
    for section, fields in (
        ("planned", ("thesis_recorded_before_entry", "setup_confirmed")),
        ("actual", ("entry_before_confirmation", "traded_against_regime", "stop_moved",
                    "stop_move_planned", "premature_exit", "hesitated")),
    ):
        for key in fields:
            value = deep_get(record, section, key)
            if value is not None and not isinstance(value, bool):
                raise ValueError(f"{section}.{key} must be a boolean")
    directions = {value.strip().upper() for value in (
        record.get("direction"), deep_get(record, "planned", "direction"),
        deep_get(record, "actual", "direction"),
    ) if isinstance(value, str)}
    if len(directions) > 1:
        raise ValueError("conflicting trade directions")
    return build_review(record, [])


def build_review(record: dict[str, Any], source_records: list[str]) -> dict[str, Any]:
    validate_numeric_inputs(record)
    process = evaluate_process_adherence(record)
    risk_notes = evaluate_risk_discipline(record)
    execution = evaluate_execution_quality(record)
    tags = detect_behavioral_patterns(record, process, risk_notes)
    verdict = determine_verdict(process, risk_notes, tags, record, execution=execution)
    root_cause = infer_root_cause(record, process, risk_notes)
    review_id = str(
        record.get("review_id")
        or record.get("trade_id")
        or f"review_{datetime.now(timezone.utc).strftime('%Y%m%d%H%M%S')}"
    )
    review_type = str(record.get("review_type") or "single_trade")
    outcome = str(
        record.get("outcome") or deep_get(record, "summary", "outcome", default="unknown")
    )

    # Crypto: name the direction when the record gives one or trades a perpetual swap.
    summary_extra: dict[str, Any] = {}
    has_direction = any(
        value is not None
        for value in (
            record.get("direction"),
            deep_get(record, "planned", "direction"),
            deep_get(record, "actual", "direction"),
        )
    )
    if has_direction or str(record.get("ticker") or "").upper().endswith("-SWAP"):
        summary_extra["direction"] = trade_direction(record) or "unknown"

    scores = {
        "process_score": compute_score(process),
        "risk_score": compute_score(risk_notes),
        "execution_score": compute_score(execution),
        "review_quality_score": review_quality_score(record),
    }

    return {
        "schema_version": 1,
        "review_type": review_type,
        "review_id": review_id,
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "source_records": source_records,
        "overall_verdict": verdict,
        "summary": {
            "outcome": outcome,
            "primary_root_cause": root_cause,
            "secondary_root_causes": infer_secondary_causes(process, risk_notes, tags),
            "confidence": infer_confidence(scores["review_quality_score"], process, risk_notes),
            **summary_extra,
        },
        "scores": scores,
        "process_adherence_findings": [f.to_dict() for f in process],
        "risk_manager_notes": [n.to_dict() for n in risk_notes],
        "execution_quality_assessment": [e.to_dict() for e in execution],
        "behavioral_pattern_tags": [t.to_dict() for t in tags],
        "next_session_operating_rules": next_session_rules(verdict, risk_notes, tags, process),
        "coach_questions": [t.reflection_question for t in tags[:4]],
        "human_decision_gate": {
            "question": "Do you accept these temporary operating rules, modify them, defer the decision, or journal this review only?",
            "allowed_actions": ALLOWED_ACTIONS,
            "default_action": "journal_only",
        },
        "disclaimer": DISCLAIMER,
    }


def review_quality_score(record: dict[str, Any]) -> int:
    expected = [
        ("planned", "risk_r"),
        ("actual", "risk_r"),
        ("risk_plan", "max_risk_per_trade_r"),
        ("postmortem", "root_cause"),
        ("journal", "reflection"),
    ]
    present = sum(1 for path in expected if deep_get(record, *path) is not None)
    return int(40 + 60 * (present / len(expected)))


def infer_secondary_causes(
    process: list[Finding], notes: list[RiskNote], tags: list[BehaviorTag]
) -> list[str]:
    causes: list[str] = []
    if any(f.rule == "market_regime_gate" and f.severity == "critical" for f in process):
        causes.append("market_environment")
    if any(n.topic == "position_size" and n.severity in {"warning", "critical"} for n in notes):
        causes.append("risk_sizing")
    if any(n.topic == "leverage" and n.severity == "critical" for n in notes):
        causes.append("risk_sizing")
    if any(
        f.rule in {"pre_trade_gate", "circuit_breaker"} and f.severity == "critical"
        for f in process
    ):
        causes.append("rule_violation")
    if any(t.tag in {"fomo_entry", "revenge_trade", "stop_moved", "overleverage"} for t in tags):
        causes.append("behavior_pattern")
    return list(dict.fromkeys(causes))


def infer_confidence(review_quality: int, process: list[Finding], notes: list[RiskNote]) -> str:
    if review_quality < 60:
        return "low"
    if review_quality >= 85 and (process or notes):
        return "high"
    return "medium"


def render_markdown(report: dict[str, Any]) -> str:
    lines = [
        f"# Trade Performance Coach Report: {report['review_id']}",
        "",
        f"**Verdict:** `{report['overall_verdict']}`",
        f"**Review type:** `{report['review_type']}`",
        f"**Primary root cause:** `{report['summary']['primary_root_cause']}`",
        *(
            [f"**Direction:** `{report['summary']['direction']}`"]
            if "direction" in report["summary"]
            else []
        ),
        "",
        "## Scores",
        "",
    ]
    for key, value in report["scores"].items():
        lines.append(f"- `{key}`: {value}")
    lines.extend(["", "## Process Adherence", ""])
    for item in report["process_adherence_findings"]:
        lines.append(
            f"- **{item['severity'].upper()}** `{item['rule']}` — {item['status']}: {item['evidence']}"
        )
    lines.extend(["", "## Risk Manager Notes", ""])
    for item in report["risk_manager_notes"]:
        lines.append(
            f"- **{item['severity'].upper()}** `{item['topic']}` — {item['finding']} Evidence: {item['evidence']}"
        )
    lines.extend(["", "## Execution Quality", ""])
    for item in report["execution_quality_assessment"]:
        lines.append(
            f"- **{item['severity'].upper()}** `{item['phase']}` — {item['finding']} Evidence: {item['evidence']}"
        )
    lines.extend(["", "## Possible Behavioral Patterns", ""])
    for item in report["behavioral_pattern_tags"]:
        lines.append(f"- `{item['tag']}` ({item['confidence']}): {item['evidence']}")
        lines.append(f"  - Reflection: {item['reflection_question']}")
    lines.extend(["", "## Next-Session Operating Rules", ""])
    for item in report["next_session_operating_rules"]:
        lines.append(f"- **{item['duration']}**: {item['rule']}")
        lines.append(f"  - Trigger: {item['trigger']}")
        lines.append(f"  - Reason: {item['reason']}")
    lines.extend(["", "## Coach Questions", ""])
    for question in report["coach_questions"]:
        lines.append(f"- {question}")
    gate = report["human_decision_gate"]
    lines.extend(
        [
            "",
            "## Human Decision Gate",
            "",
            gate["question"],
            "",
            f"Allowed actions: {', '.join(gate['allowed_actions'])}",
            f"Default action: `{gate['default_action']}`",
            "",
            "## Disclaimer",
            "",
            report["disclaimer"],
            "",
        ]
    )
    return "\n".join(lines)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Review trade performance records.")
    parser.add_argument(
        "--input",
        action="append",
        required=True,
        help="Input JSON/YAML record. Can be passed multiple times.",
    )
    parser.add_argument(
        "--output-dir",
        default="reports/trade-performance-coach",
        help="Directory for output reports.",
    )
    parser.add_argument("--json-name", default=None, help="Optional JSON output filename.")
    parser.add_argument("--markdown", action="store_true", help="Also write Markdown report.")
    parser.add_argument("--stdout", action="store_true", help="Print JSON report to stdout.")
    args = parser.parse_args(argv)

    input_paths = [Path(p) for p in args.input]
    try:
        records = [load_record(path) for path in input_paths]
        for source_record in records:
            validate_numeric_inputs(source_record)
    except ValueError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2
    if len(input_paths) == 1:
        record = records[0]
    else:
        # Medium 1 (2026-05-24 PR-F review): multi-input mode currently wraps records
        # without aggregating process/risk/text per trade — the analysis is therefore
        # shallow. Warn loudly so users supply a pre-aggregated monthly JSON when they
        # want accurate monthly analysis. A full aggregate_monthly_inputs() implementation
        # is tracked as follow-up.
        print(
            "warning: multi-input mode wraps records without aggregating process/risk/text per trade. "
            "Pass a single pre-aggregated monthly JSON (with monthly.trades_summary, etc.) for accurate "
            "monthly analysis. See follow-up: trade-performance-coach: implement multi-input aggregate logic.",
            file=sys.stderr,
        )
        # Monthly aggregate wrapper for multiple records.
        record = {
            "review_type": "monthly_aggregate",
            "trade_id": "monthly_aggregate",
            "outcome": "mixed",
            "monthly": {"trades": records},
            "journal": {"reflection": "Multiple records supplied for aggregate review."},
        }
    report = build_review(record, [p.as_posix() for p in input_paths])

    out_dir = Path(args.output_dir)
    out_dir.mkdir(parents=True, exist_ok=True)
    json_name = args.json_name or f"trade_performance_coach_{report['review_id']}.json"
    json_path = out_dir / json_name
    json_path.write_text(json.dumps(report, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    if args.markdown:
        md_path = out_dir / json_name.replace(".json", ".md")
        md_path.write_text(render_markdown(report), encoding="utf-8")
    if args.stdout:
        print(json.dumps(report, indent=2, sort_keys=True))
    else:
        print(json_path)
    return 0


if __name__ == "__main__":  # pragma: no cover
    raise SystemExit(main())
