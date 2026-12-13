//go:build !windows

package store

// Non-Windows fallback for the batch 7 storage measurement: no process peak
// working set API is used, so the caller falls back to the Go heap size.

func batch7PeakWorkingSetBytes() uint64 { return batch7HeapSysBytes() }

func batch7HeapSysBytes() uint64 {
	var stats runtimeMemStats
	readRuntimeMemStats(&stats)
	return stats.sys
}
