//go:build race

package marketdata

import "time"

// The race detector slows this path by an order of magnitude, more so on a
// loaded machine: the test then only catches a stall.
const warmLimit = time.Minute
