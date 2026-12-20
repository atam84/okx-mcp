package plugin

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// ValidObject checks a UTF-8 JSON object, rejecting duplicate keys and deep nesting. For
// protocol objects also disallow case aliases of top-level struct fields.
func ValidObject(raw []byte, protocolObject bool) bool {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var visit func(int) bool
	visit = func(depth int) bool {
		if depth > 64 {
			return false
		}
		tok, err := dec.Token()
		if err != nil || depth == 0 && tok != json.Delim('{') {
			return false
		}
		switch tok {
		case json.Delim('{'):
			seen := make(map[string]bool)
			for dec.More() {
				k, err := dec.Token()
				key, ok := k.(string)
				if err != nil || !ok || seen[key] || protocolObject && depth == 0 && strings.ToLower(key) != key {
					return false
				}
				seen[key] = true
				if !visit(depth + 1) {
					return false
				}
			}
		case json.Delim('['):
			for dec.More() {
				if !visit(depth + 1) {
					return false
				}
			}
		default:
			return true
		}
		_, err = dec.Token()
		return err == nil
	}
	return visit(0)
}
