package store

// Shared runtime counters for the batch 7 measurement helpers. Both platform
// variants of the peak-memory helper read through this small wrapper so the
// measurement code does not depend on a platform-specific signature.

import "runtime"

type runtimeMemStats struct {
	sys uint64
}

func readRuntimeMemStats(stats *runtimeMemStats) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	stats.sys = m.Sys
}
