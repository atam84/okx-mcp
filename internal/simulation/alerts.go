package simulation

import "strings"

// Alert points back to the precise replay event. Coalesce the cancellation
// of entry remainders with the incident that triggered it.
type Alert struct {
	AtMS     int64  `json:"at_ms"`
	EventID  string `json:"event_id"`
	Severity string `json:"severity"`
	Reason   string `json:"reason"`
	Note     string `json:"note,omitempty"`
}

func alerts(log []RiskEvent) []Alert {
	out := []Alert{}
	seen := map[[2]string]bool{}
	for _, e := range log {
		level := "warning"
		switch e.Action {
		case "suspend":
			level = "critical"
		case "verified", "resume":
			continue
		}
		reason := e.Reason
		if strings.HasPrefix(reason, "balance_mismatch:") {
			reason = "balance_mismatch"
		}
		key := [2]string{e.EventID, reason}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, Alert{AtMS: e.AtMS, EventID: e.EventID, Severity: level, Reason: e.Reason, Note: e.Note})
	}
	return out
}
