// Package config embeds the offline CLI configuration template.
package config

import _ "embed"

// Example is the complete demo configuration printed by config example.
//
//go:embed okx.json
var Example string
