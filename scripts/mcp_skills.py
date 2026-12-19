"""One-shot, local JSON bridge. No command lines or file paths from the model."""

import json
import math
import os
import sys
from dataclasses import asdict
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CATALOG = json.loads((ROOT / "internal/mcpserver/skills.json").read_text(encoding="utf-8"))
SPECS = {spec["name"]: spec["example"] for spec in CATALOG}
OPTIONAL = {
    "drawdown-circuit-breaker": {"config"},
    "trade-hypothesis-ideator": {"hypotheses"},
    "backtest-expert": {
        "max_acceptable_drawdown_pct", "fee_pct", "funding_rate_8h_pct",
        "avg_holding_hours", "costs_included",
    },
}
READ_DIRS = [
    *(Path(d).resolve() for d in sys.path if d),
    ROOT / "skills", ROOT / "strategies", Path("/usr/share/zoneinfo"),
]


def guard(event, args):
    # Defense in depth for the fixed, trusted imports below, not a Python sandbox.
    if event.startswith(("socket.", "subprocess.", "os.exec", "os.spawn")) or event in (
        "os.system", "os.remove", "os.rename", "os.mkdir", "os.rmdir", "os.chdir",
    ):
        raise PermissionError("operation unavailable")
    if event == "open":
        if args[2] & (os.O_CREAT | os.O_TRUNC | os.O_RDWR | os.O_WRONLY | os.O_APPEND):
            raise PermissionError("writes disabled")
        if not isinstance(args[0], int):
            path = Path(os.fsdecode(args[0])).resolve()
            if not any(path.is_relative_to(root) for root in READ_DIRS):
                raise PermissionError("read outside module and runtime directories")


def records(rows):
    if not isinstance(rows, list) or not all(isinstance(row, dict) for row in rows):
        raise ValueError("expected array of records")
    return rows


def execute(name, data):
    if name not in SPECS or not isinstance(data, dict):
        raise ValueError("invalid request")
    # CryptoSizingInputs independently rejects unknown keyword arguments.
    if name != "position-sizer" and data.keys() - SPECS[name].keys() - OPTIONAL.get(name, set()):
        raise ValueError("unexpected input field")
    group = "strategies" if name in {
        "strategy-pivot-designer", "backtest-expert",
        "residual-edge-analyzer", "trade-hypothesis-ideator",
    } else "skills"
    # The identifier must also match a branch below before any project import.
    sys.path.insert(0, str(ROOT / group / name / "scripts"))
    if name == "crypto-regime-analyzer":
        from scorer import COMPONENT_WEIGHTS, calculate_composite_score

        for key, item in data["components"].items():
            if key not in COMPONENT_WEIGHTS or type(item.get("data_available")) is not bool:
                raise ValueError("unknown component")
            if item["data_available"] and not 0 <= item["score"] <= 100:
                raise ValueError("score out of range")
        return calculate_composite_score(data["components"])
    if name == "drawdown-circuit-breaker":
        import check_circuit_breaker as breaker

        if data["account_size"] <= 0:
            raise ValueError("invalid account size")
        return breaker.evaluate_circuit_breaker(
            records(data["theses"]), data["account_size"],
            breaker.parse_as_of(data["as_of"], "crypto"),
            breaker.CircuitConfig(**data.get("config", {})), calendar="crypto",
        )
    if name == "position-sizer":
        from crypto_position_sizer import CryptoSizingInputs, calculate

        return calculate(CryptoSizingInputs(**data))
    if name == "pre-trade-discipline-gate":
        import check_pre_trade_discipline as gate

        if not records(data["candidates"]):
            raise ValueError("empty checklist")
        result = gate.evaluate_pre_trade_gate(
            data["candidates"], as_of=gate.parse_as_of(data["as_of"], "crypto"),
            calendar="crypto", state_dir=None, revenge_window_hours=24,
            market_regime_decision=None, circuit_breaker_decision=None,
            output_dir=Path("."), json_only=True,
        )
        result.pop("artifact_paths", None)
        return result
    if name == "signal-postmortem":
        from postmortem_analyzer import calculate_skill_metrics

        return {"metrics": calculate_skill_metrics(records(data["postmortems"]))}
    if name == "technical-analyst":
        from weekly_price_action import run_weekly_price_action

        if data["direction"] not in ("CROWDED_LONG", "CROWDED_SHORT"):
            raise ValueError("invalid direction")
        return run_weekly_price_action(
            records(data["daily_bars"]), data["direction"], data["as_of"]
        )
    if name == "trade-performance-coach":
        from review_trade_performance import build_review

        return build_review(data["record"], [])
    if name == "trader-memory-core":
        from thesis_store import validate_thesis

        validate_thesis(data["thesis"])
        return {"valid": True, "thesis_id": data["thesis"]["thesis_id"]}
    if name == "weekly-performance-digest":
        from generate_weekly_digest import calculate_metrics

        return calculate_metrics(records(data["theses"]))
    if name == "backtest-expert":
        from evaluate_backtest import evaluate

        if data["market"] not in ("crypto-spot", "crypto-perp"):
            raise ValueError("invalid market")
        return evaluate(**data)
    if name == "residual-edge-analyzer":
        from analyze_residual_edge import fit_regression

        if len(data["factor_names"]) > 10 or len(data["factor_columns"]) > 10:
            raise ValueError("too many factors")
        return fit_regression(data["strategy_returns"], data["factor_columns"], data["factor_names"])
    if name == "strategy-pivot-designer":
        from detect_stagnation import run_all_triggers

        return run_all_triggers(data["history"])
    if name == "trade-hypothesis-ideator":
        from pipeline.normalize import normalize, validate_raw_hypotheses
        from pipeline.evidence_extractor import extract_evidence
        from pipeline.ranking import rank_hypotheses

        cards = data.pop("hypotheses", None)
        normalized, errors = normalize(data)
        if errors or data.get("market") != "crypto":
            raise ValueError("invalid crypto context")
        result = {"evidence": asdict(extract_evidence(normalized))}
        if cards is not None:
            if validate_raw_hypotheses({"hypotheses": cards}):
                raise ValueError("invalid hypotheses")
            result["ranked"] = rank_hypotheses(cards)
        return result
    raise ValueError("unknown skill")


def number(raw):
    value = float(raw)
    if not math.isfinite(value):
        raise ValueError("non-finite input")
    return value


if __name__ == "__main__":
    if sys.platform == "linux":
        import resource

        resource.setrlimit(resource.RLIMIT_AS, (512 << 20, 512 << 20))
        resource.setrlimit(resource.RLIMIT_CPU, (8, 8))
    sys.addaudithook(guard)
    payload = json.loads(sys.stdin.buffer.read(262145), parse_float=number, parse_constant=number)
    result = execute(sys.argv[1], payload)
    print(json.dumps(result, allow_nan=False))
