//go:build windows

package store

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	batch7PSAPI                    = windows.NewLazySystemDLL("psapi.dll")
	batch7ProcGetProcessMemoryInfo = batch7PSAPI.NewProc("GetProcessMemoryInfo")
)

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
