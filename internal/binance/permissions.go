package binance

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// safeWhenTrue lists the only boolean flags of /sapi/v1/account/apiRestrictions
// that may be true on a key this program accepts.
var safeWhenTrue = map[string]bool{
	"enableReading":     true,
	"enableFixReadOnly": true,
	"ipRestrict":        true,
}

// KeyPermissions is the verdict on what the API key itself is allowed to do.
type KeyPermissions struct {
	ReadOnly            bool     `json:"read_only" jsonschema:"true when the key can read and has no trading, transfer, withdrawal or other write permission"`
	ReadingEnabled      bool     `json:"reading_enabled"`
	IPRestricted        bool     `json:"ip_restricted" jsonschema:"true when the key only works from an IP allowlist"`
	BlockingPermissions []string `json:"blocking_permissions" jsonschema:"permissions that must be disabled on Binance before this key is accepted"`
	KeyCreatedAt        string   `json:"key_created_at,omitempty"`
	Summary             string   `json:"summary"`
}

// EvaluateRestrictions fails closed: any boolean flag that is true and not in
// safeWhenTrue blocks the key, including flags Binance adds in the future.
func EvaluateRestrictions(raw map[string]json.RawMessage) KeyPermissions {
	p := KeyPermissions{BlockingPermissions: []string{}}
	for name, value := range raw {
		var enabled bool
		if json.Unmarshal(value, &enabled) != nil || !enabled {
			continue
		}
		switch {
		case name == "enableReading":
			p.ReadingEnabled = true
		case name == "ipRestrict":
			p.IPRestricted = true
		case !safeWhenTrue[name]:
			p.BlockingPermissions = append(p.BlockingPermissions, name)
		}
	}
	sort.Strings(p.BlockingPermissions)
	var created int64
	if json.Unmarshal(raw["createTime"], &created) == nil && created > 0 {
		p.KeyCreatedAt = time.UnixMilli(created).UTC().Format(time.RFC3339)
	}
	p.ReadOnly = p.ReadingEnabled && len(p.BlockingPermissions) == 0

	switch {
	case !p.ReadingEnabled:
		p.Summary = "the API key does not have Reading permission; enable \"Enable Reading\" on Binance"
	case !p.ReadOnly:
		p.Summary = fmt.Sprintf("the API key has write permissions enabled (%s); create a key with only \"Enable Reading\"",
			strings.Join(p.BlockingPermissions, ", "))
	case !p.IPRestricted:
		p.Summary = "read-only; consider restricting the key to your IP address on Binance"
	default:
		p.Summary = "read-only and restricted to trusted IPs"
	}
	return p
}
