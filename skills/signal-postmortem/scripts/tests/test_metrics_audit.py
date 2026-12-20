"""Independent five-day checks for complete, already classified observations."""

from itertools import permutations

import pytest
from postmortem_analyzer import calculate_crypto_metrics


def record(outcome="NEUTRAL", direction="LONG", bps=0):
    return dict(source_skill="example", outcome_category=outcome,
                predicted_direction=direction, realized_returns={"5d": bps / 10_000})


def test_denominators_and_short_sign():
    rows = [record("TRUE_POSITIVE", "short", -300),
            record("FALSE_POSITIVE", "LONG", -200),
            record("FALSE_POSITIVE_SEVERE", "SHORT", 600),
            record("REGIME_MISMATCH", "LONG", -800), record()]
    expected = dict(sample_size=5, true_positive=1, false_positive=2, false_positive_severe=1,
                    neutral=1, regime_mismatch=1, accuracy=1 / 3, false_positive_rate=2 / 5,
                    avg_return_5d=-140 / 10_000, avg_signal_return_5d=-260 / 10_000)
    for ordered in permutations(rows):
        assert calculate_crypto_metrics(ordered) == {"example": expected}


def test_cancellation_and_no_decisions():
    rows = [record(bps=n) for n in (10, 20, -30)]
    metrics = calculate_crypto_metrics(rows)["example"]
    assert metrics["avg_return_5d"] == metrics["avg_signal_return_5d"] == 0
    assert metrics["accuracy"] == 0


@pytest.mark.parametrize("field,bad", [
    ("source_skill", " "), ("outcome_category", "UNCLASSIFIED"),
    ("predicted_direction", "SIDEWAYS"), ("realized_returns", {}),
    ("realized_returns", {"5d": True}), ("realized_returns", {"5d": float("nan")}),
    ("realized_returns", {"5d": "0.01"}),
])
def test_incomplete_batch(field, bad):
    row = record()
    row[field] = bad
    with pytest.raises(ValueError):
        calculate_crypto_metrics([record(), row])
    del row[field]
    with pytest.raises(ValueError):
        calculate_crypto_metrics([row])
