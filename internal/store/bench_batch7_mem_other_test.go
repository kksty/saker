//go:build !windows

package store

func batch7PeakWorkingSetBytes() uint64 { return batch7HeapSysBytes() }

func batch7HeapSysBytes() uint64 {
	var stats runtimeMemStats
	readRuntimeMemStats(&stats)
	return stats.sys
}
