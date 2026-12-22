package okx

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Account modes (acctLv).
const (
	AcctSpot          = "1"
	AcctFutures       = "2"
	AcctMultiCurrency = "3"
	AcctPortfolio     = "4"
)

var accountModeNames = map[string]string{
	AcctSpot: "spot", AcctFutures: "futures", AcctMultiCurrency: "multi_currency_margin", AcctPortfolio: "portfolio_margin",
}

// KeyPermissions is the verdict on the API key itself, for this server's mode.
type KeyPermissions struct {
	Accepted            bool     `json:"accepted" jsonschema:"true when this server accepts the key in its current mode"`
	Read                bool     `json:"read"`
	Trade               bool     `json:"trade"`
	Withdraw            bool     `json:"withdraw"`
	TradingEnabled      bool     `json:"trading_enabled" jsonschema:"true when this server was started with the trading tools turned on"`
	DemoTrading         bool     `json:"demo_trading" jsonschema:"true when the server uses OKX demo trading (simulated funds)"`
	IPRestricted        bool     `json:"ip_restricted" jsonschema:"true when the key only works from an IP allowlist"`
	BlockingPermissions []string `json:"blocking_permissions" jsonschema:"permissions that must be removed on OKX (or, for trade, allowed by starting the server with trading enabled) before this key is accepted"`
	KeyLabel            string   `json:"key_label,omitempty"`
	AccountMode         string   `json:"account_mode" jsonschema:"spot, futures, multi_currency_margin or portfolio_margin"`
	PositionMode        string   `json:"position_mode" jsonschema:"net or long_short, for perpetual swaps and futures"`
	Summary             string   `json:"summary"`
	// Activity is filled by callers that keep a local record of key use.
	Activity *KeyActivity `json:"key_activity,omitempty" jsonschema:"local estimate of when OKX may delete an unused key"`
}

// KeyActivity estimates inactivity expiry from a local record.
type KeyActivity struct {
	LastPrivateCall *time.Time `json:"last_private_call,omitempty" jsonschema:"last successful signed request recorded before this check"`
	EstimatedExpiry *time.Time `json:"estimated_expiry,omitempty" jsonschema:"14 days after that request, for a Trade key without IP allowlist"`
	Event           string     `json:"event,omitempty" jsonschema:"key-expiry-soon within 3 days of the estimate, key-expired-estimate after it"`
	Note            string     `json:"note,omitempty"`
	Basis           string     `json:"basis"`
}

// EvaluatePermissions fails closed: Withdraw, and any permission OKX adds that
// this program does not know, always block the key; Trade blocks it unless
// trading is enabled, so a read-only server never holds a key that can trade.
func EvaluatePermissions(cfg AccountConfig, tradingEnabled, demo bool) KeyPermissions {
	p := KeyPermissions{TradingEnabled: tradingEnabled, DemoTrading: demo, BlockingPermissions: []string{},
		IPRestricted: strings.TrimSpace(cfg.IP) != "", KeyLabel: cfg.Label, AccountMode: accountModeNames[cfg.AcctLv]}
	if p.AccountMode == "" {
		p.AccountMode = "unknown (" + cfg.AcctLv + ")"
	}
	switch cfg.PosMode {
	case "long_short_mode":
		p.PositionMode = "long_short"
	case "net_mode":
		p.PositionMode = "net"
	default:
		p.PositionMode = cfg.PosMode
	}
	var unknown []string
	for _, perm := range strings.Split(cfg.Perm, ",") {
		switch perm = strings.ToLower(strings.TrimSpace(perm)); perm {
		case "":
		case "read_only", "read":
			p.Read = true
		case "trade":
			p.Trade = true
		case "withdraw":
			p.Withdraw = true
		default:
			unknown = append(unknown, perm)
		}
	}
	if p.Withdraw {
		p.BlockingPermissions = append(p.BlockingPermissions, "withdraw")
	}
	if p.Trade && !tradingEnabled {
		p.BlockingPermissions = append(p.BlockingPermissions, "trade")
	}
	p.BlockingPermissions = append(p.BlockingPermissions, unknown...)
	sort.Strings(p.BlockingPermissions)
	p.Accepted = p.Read && len(p.BlockingPermissions) == 0

	switch {
	case !p.Read:
		p.Summary = "the API key does not have Read permission; create a key with Read (and Trade only if you want to trade)"
	case p.Withdraw:
		p.Summary = "the API key has Withdraw permission, which this server never accepts; create a new key without Withdraw"
	case len(unknown) > 0:
		p.Summary = fmt.Sprintf("the API key has permissions this server does not recognise (%s); create a key with only Read, and Trade if you want to trade",
			strings.Join(unknown, ", "))
	case p.Trade && !tradingEnabled:
		p.Summary = "the API key has Trade permission but trading is turned off in this server; use a Read-only key, " +
			"or start the server with trading enabled (-enable-trading or OKX_ENABLE_TRADING=true)"
	case p.Trade:
		p.Summary = "accepted for reading and trading"
	case tradingEnabled:
		p.Summary = "read-only: account tools work, but OKX will refuse orders until the key also has Trade permission"
	default:
		p.Summary = "read-only"
	}
	if p.Accepted && !p.IPRestricted {
		p.Summary += "; consider binding the key to your IP address on OKX"
		if p.Trade && !demo {
			p.Summary += " (OKX expires keys with Trade permission and no IP after 14 days of inactivity)"
		}
	}
	return p
}
