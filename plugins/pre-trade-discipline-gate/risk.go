package main

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// Preserve the supplied decimal precision in the reasons. Compare the
// exponent and significand directly, without allocating powers of ten.
type risk struct {
	digits   string
	adjusted int64
	text     string
}

var decimal = regexp.MustCompile(`^([+-]?)([0-9]*)(?:\.([0-9]*))?(?:[Ee]([+-]?[0-9]+))?$`)

func parseRisk(value any) *risk {
	var text string
	switch v := value.(type) {
	case string:
		text = strings.TrimSpace(v)
	case json.Number:
		text = v.String()
	default:
		return nil
	}
	parts := decimal.FindStringSubmatch(strings.ReplaceAll(text, "_", ""))
	if parts == nil || parts[2]+parts[3] == "" {
		return nil
	}
	var exp int64
	if parts[4] != "" {
		n, err := strconv.ParseInt(parts[4], 10, 61)
		if err != nil {
			return nil
		}
		exp = n
	}
	exp -= int64(len(parts[3]))
	digits := strings.TrimLeft(parts[2]+parts[3], "0")
	if digits == "" {
		digits = "0"
	} else if parts[1] == "-" {
		return nil
	}
	power := exp + int64(len(digits)) - 1
	switch {
	case exp > 0 || power < -6:
		text = digits[:1]
		if len(digits) > 1 {
			text += "." + digits[1:]
		}
		text += "E"
		if power >= 0 {
			text += "+"
		}
		text += strconv.FormatInt(power, 10)
	case exp == 0:
		text = digits
	case power >= 0:
		text = digits[:power+1] + "." + digits[power+1:]
	default:
		text = "0." + strings.Repeat("0", int(-power-1)) + digits
	}
	if parts[1] == "-" {
		text = "-" + text
	}
	return &risk{strings.TrimRight(digits, "0"), power, text}
}
func (v *risk) exceeds(limit *risk) bool {
	if v.digits == "" {
		return false
	}
	if limit.digits == "" {
		return true
	}
	if v.adjusted != limit.adjusted {
		return v.adjusted > limit.adjusted
	}
	return v.digits > limit.digits
}
