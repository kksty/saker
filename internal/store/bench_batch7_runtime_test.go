package store

import "runtime"

type runtimeMemStats struct {
	sys uint64
}

func readRuntimeMemStats(stats *runtimeMemStats) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	stats.sys = m.Sys
}
