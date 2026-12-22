//go:build !race

package marketdata

import "time"

// warmLimit is the acceptance of PL-01: 50 pairs of 60 days from a warm
// store in under 5 seconds.
const warmLimit = 5 * time.Second
