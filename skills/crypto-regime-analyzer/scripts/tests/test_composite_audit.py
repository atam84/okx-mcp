"""Independent integer reference for the MCP composite, with scores in hundredths."""

from itertools import product

import pytest
from scorer import calculate_composite_score


WEIGHTS = {
    "btc_trend": 25, "alt_breadth": 20, "dominance": 15,
    "funding": 15, "drawdown_vol": 15, "momentum_thrust": 10,
}


def nearest_even(numerator, denominator):
    whole, remainder = divmod(numerator, denominator)
    if 2 * remainder > denominator or (2 * remainder == denominator and whole % 2):
        whole += 1
    return whole


def test_every_coverage_and_zone_boundary():
    for flags in product((False, True), repeat=6):
        keys = [k for k, enabled in zip(WEIGHTS, flags) if enabled]
        weight = sum(WEIGHTS[k] for k in keys)
        vectors = [[n] * 6 for n in (0, 3994, 3995, 4005, 7994, 7995, 8005, 10000)]
        vectors.append([1, 502, 2999, 6500, 7424, 10000])
        for values in vectors:
            scores = dict(zip(WEIGHTS, values))
            data = {
                k: {"data_available": k in keys, "score": v / 100}
                for k, v in scores.items()
            }
            got = calculate_composite_score(data)
            assert got == calculate_composite_score(dict(reversed(data.items())))
            assert got["available_weight"] == weight / 100
            assert got["components_available"] == len(keys)
            if len(keys) < 4 or weight < 65:
                assert (got["zone"], got["score"], got["effective_weights"]) == ("UNKNOWN", None, {})
                continue
            tenths = nearest_even(sum(scores[k] * WEIGHTS[k] for k in keys), 10 * weight)
            assert got["score"] == tenths / 10
            assert got["zone"] == ("RISK_ON" if tenths >= 800 else "NEUTRAL" if tenths >= 400 else "RISK_OFF")
            assert got["effective_weights"] == {
                k: nearest_even(WEIGHTS[k] * 10000, weight) / 10000 for k in keys
            }


@pytest.mark.parametrize("bad", [False, True, None, "80", -1, 101, float("nan"), float("inf")])
def test_invalid_available_score_rejected_even_with_low_coverage(bad):
    with pytest.raises(ValueError):
        calculate_composite_score({"funding": {"data_available": True, "score": bad}})
