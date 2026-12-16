//go:build windows

package store

// Windows helper for the batch 7 storage measurement: report the test process's
// peak working set. This is an OS-level observation used only to compare before
// and after a read operation; production code never calls it.

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	batch7PSAPI                    = windows.NewLazySystemDLL("psapi.dll")
	batch7ProcGetProcessMemoryInfo = batch7PSAPI.NewProc("GetProcessMemoryInfo")
)

// processMemoryCounters mirrors PROCESS_MEMORY_COUNTERS (winnt.h). Only the peak
// working set is read, but the full layout is required so the OS writes inside
// the buffer.
type processMemoryCounters struct {
	Cb                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

func batch7PeakWorkingSetBytes() uint64 {
	var counters processMemoryCounters
	counters.Cb = uint32(unsafe.Sizeof(counters))
	proc, err := windows.GetCurrentProcess()
	if err != nil {
		return 0
	}
	ok, _, _ := batch7ProcGetProcessMemoryInfo.Call(uintptr(proc), uintptr(unsafe.Pointer(&counters)), uintptr(counters.Cb))
	if ok == 0 {
		return 0
	}
	return uint64(counters.PeakWorkingSetSize)
}

func batch7HeapSysBytes() uint64 {
	var stats runtimeMemStats
	readRuntimeMemStats(&stats)
	return stats.sys
}
