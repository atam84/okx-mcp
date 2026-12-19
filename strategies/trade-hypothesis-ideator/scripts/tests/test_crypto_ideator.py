"""Crypto bundles (okx-mcp adaptation): market structure in the prompt, no export to the
US-equity pipeline, an opening-gap warning, and next actions on the crypto tools."""

from __future__ import annotations

import inspect
import json
from copy import deepcopy
from pathlib import Path

import pytest
import run_hypothesis_ideator as runner
from pipeline import evidence_extractor, normalize, strategy_exporter
from pipeline.evidence_extractor import extract_evidence, format_evidence_for_prompt
from pipeline.strategy_exporter import can_export, export_candidate

SKILL_DIR = Path(__file__).resolve().parents[2]
EXAMPLES = SKILL_DIR / "examples"


@pytest.fixture()
def crypto_input() -> dict:
    return json.loads((EXAMPLES / "crypto_example_input.json").read_text())


@pytest.fixture()
def crypto_hypotheses() -> dict:
    return json.loads((EXAMPLES / "crypto_raw_hypotheses.json").read_text())


def run_pass2(tmp_path: Path, bundle: dict, hypotheses: dict, *extra: str) -> dict:
    source, raw = tmp_path / "input.json", tmp_path / "raw.json"
    source.write_text(json.dumps(bundle), encoding="utf-8")
    raw.write_text(json.dumps(hypotheses), encoding="utf-8")
    out = tmp_path / "out"
    args = ["--input", str(source), "--hypotheses", str(raw), "--output-dir", str(out), *extra]
    assert runner.main(args) == 0
    return json.loads((out / "output_bundle.json").read_text())


def test_examples_match_the_schemas(crypto_input, crypto_hypotheses):
    jsonschema = pytest.importorskip("jsonschema")
    schema = json.loads((SKILL_DIR / "schemas" / "input_bundle.schema.json").read_text())
    jsonschema.Draft7Validator(schema).validate(crypto_input)
    assert normalize.validate_input(crypto_input) == []
    assert normalize.validate_raw_hypotheses(crypto_hypotheses) == []


def test_market_must_be_stock_or_crypto(crypto_input):
    assert normalize.market_of(crypto_input) == "crypto"
    assert normalize.market_of({}) == "stock"
    errors = normalize.validate_input({**crypto_input, "market": "forex"})
    assert errors == ["market must be one of: stock, crypto"]


def test_crypto_market_structure_reaches_the_prompt(crypto_input, example_input):
    crypto = extract_evidence(crypto_input)
    assert crypto.market == "crypto"
    assert crypto.market_structure == evidence_extractor.CRYPTO_MARKET_STRUCTURE
    text = format_evidence_for_prompt(crypto)
    assert "## Market structure (crypto)" in text
    assert "no opening gap" in text and "funding" in text and "BTC beta" in text
    # The structure is context next to the evidence, not evidence.
    assert "## Winning patterns\n- Funding above 0.08%/8h" in text

    stock = extract_evidence(example_input)
    assert stock.market == "stock" and stock.market_structure == []
    assert "Market structure" not in format_evidence_for_prompt(stock)


def test_crypto_cards_are_never_exported_to_the_stock_pipeline(base_hypothesis_card, tmp_path):
    # H-001 is an exportable stock card (gap-up continuation, pursue).
    assert can_export(base_hypothesis_card)
    assert not can_export(base_hypothesis_card, "crypto")
    assert export_candidate(base_hypothesis_card, tmp_path, market="crypto") is None
    assert list(tmp_path.iterdir()) == []


def test_crypto_pass2_points_to_the_crypto_validation_tools(
    tmp_path, crypto_input, crypto_hypotheses, capsys
):
    bundle = run_pass2(tmp_path, crypto_input, crypto_hypotheses, "--export-strategies")
    assert bundle["market"] == "crypto" and bundle["warnings"] == []
    assert [card["hypothesis_id"] for card in bundle["hypotheses"]] == ["C-001", "C-002"]
    assert bundle["selected_next_actions"][-1] == runner.CRYPTO_VALIDATION_ACTION
    manifest = json.loads((tmp_path / "out" / "strategy_exports.json").read_text())
    assert manifest["count"] == 0
    assert manifest["skipped_reason"] == strategy_exporter.CRYPTO_EXPORT_REFUSAL
    assert not (tmp_path / "out" / "strategies").exists()
    assert "crypto hypotheses are not exported" in capsys.readouterr().out


@pytest.mark.parametrize(
    "title, warned",
    [
        ("Gap-up continuation at the open", True),
        ("Fade the opening gap on ETH", True),
        ("Trade the CME gap fill on BTC", False),
        ("Fade funding extremes after open interest rolls over", False),
    ],
)
def test_opening_gap_entries_are_flagged(tmp_path, crypto_input, crypto_hypotheses, title, warned):
    hypotheses = deepcopy(crypto_hypotheses)
    hypotheses["hypotheses"][0]["title"] = title
    bundle = run_pass2(tmp_path, crypto_input, hypotheses)
    flagged = [w for w in bundle["warnings"] if w.startswith("C-001:")]
    assert bool(flagged) is warned
    if warned:
        assert "24/7 crypto market" in flagged[0]


def test_stock_bundles_are_unchanged(tmp_path, example_input, raw_hypotheses_payload):
    bundle = run_pass2(tmp_path, example_input, raw_hypotheses_payload, "--export-strategies")
    assert "market" not in bundle and bundle["warnings"] == []
    assert runner.CRYPTO_VALIDATION_ACTION not in bundle["selected_next_actions"]
    manifest = json.loads((tmp_path / "out" / "strategy_exports.json").read_text())
    assert manifest["count"] == 1 and "skipped_reason" not in manifest


def test_the_pipeline_is_offline():
    for module in (runner, evidence_extractor, normalize, strategy_exporter):
        source = inspect.getsource(module)
        for forbidden in ("urllib", "requests", "http.client", "socket", "place_order"):
            assert forbidden not in source, (module.__name__, forbidden)
