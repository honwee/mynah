//go:build !unix

package session

import "time"

// Still exercise the visitors and report latency without getrusage.
func processCPU() time.Duration { return -1 }
