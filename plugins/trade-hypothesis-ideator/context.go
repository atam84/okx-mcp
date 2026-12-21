package main

// Fixed statements from the audited evidence_extractor.py, not live observations.
var structure = []string{
	"OKX trades 24/7: there is no session open and no opening gap (CME futures gaps and exchange outages excepted); daily bars are UTC days (OKX 1Dutc).",
	"Perpetual swaps exchange funding every 8 hours, every 4 hours on many contracts; extreme funding marks crowded positioning and is a cost for the crowded side.",
	"OKX publishes open interest, funding history and liquidation orders as public data; a hypothesis that uses them needs them in the feature inventory.",
	"Most altcoin moves are largely BTC's move: an edge must hold beyond BTC beta (residual-edge-analyzer with a BTC baseline).",
	"Costs per round trip: OKX taker fees (0.10% Spot, 0.05% perpetual per side), slippage, and funding while a perpetual is held (backtest-expert --market crypto-spot or crypto-perp).",
	"Spot cannot be shorted; shorts use perpetual swaps. Leverage adds liquidation risk that can come before the stop.",
	"Liquidity thins at weekends and varies across the Asia, Europe and US sessions.",
}

// Card fields required by the original schema. priority_score is optional
// because rank recomputes it from score_components.
var fields = []string{
	"hypothesis_id",
	"title",
	"thesis",
	"problem_target",
	"mechanism",
	"evidence_basis",
	"proposed_rule_changes",
	"expected_impact",
	"key_risks",
	"kill_criteria",
	"minimum_viable_experiment",
	"score_components",
	"priority_score",
	"recommendation",
	"rationale",
	"confidence",
	"assumptions",
	"dependencies",
}
