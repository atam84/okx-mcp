// Standalone protocol fixture, built only by the offline runner tests.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

var expectedID = "probe"

func main() {
	var req struct {
		ID, Protocol string
		Data         struct{ Mode string }
	}
	if json.NewDecoder(os.Stdin).Decode(&req) != nil || req.Protocol != "1.0" || req.ID != expectedID || os.Getenv("OKX_API_KEY") != "" || os.Getenv("OKX_CONFIG_DIR") != "" {
		os.Exit(2)
	}
	switch req.Data.Mode {
	case "sleep":
		time.Sleep(30 * time.Second)
	case "fail":
		fmt.Fprintln(os.Stderr, "private-diagnostic")
		os.Exit(1)
	case "overflow":
		fmt.Print(strings.Repeat("x", 1<<20+1))
	case "invalid":
		fmt.Print(`{"protocol":"1.0","id":"probe","result":{"value":false}}`)
	default:
		fmt.Printf(`{"protocol":"1.0","id":%q,"result":{"value":%q}}`, req.ID, req.Data.Mode)
	}
}
