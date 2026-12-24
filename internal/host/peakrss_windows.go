//go:build windows

package host

import (
	"encoding/binary"
	"fmt"
	"path/filepath"
	"sort"
	"unsafe"

	"golang.org/x/sys/windows"
)

func childPeakRSS(roots []int) []PeakRSS {
	pids := map[int]bool{}
	for _, pid := range roots {
		if pid > 0 {
			pids[pid] = true
		}
	}
	var unavailable []PeakRSS
	job, err := childJob()
	switch {
	case err != nil:
		unavailable = append(unavailable, PeakRSS{Reason: "进程作业不可用：" + err.Error()})
	default:
		inJob, listErr := jobProcessIDs(job)
		if listErr != nil {
			unavailable = append(unavailable, PeakRSS{Reason: "枚举作业进程失败：" + listErr.Error()})
		}
		for _, pid := range inJob {
			pids[pid] = true
		}
	}
	order := make([]int, 0, len(pids))
	for pid := range pids {
		order = append(order, pid)
	}
	sort.Ints(order)
	out := make([]PeakRSS, 0, len(unavailable)+len(order))
	out = append(out, unavailable...)
	for _, pid := range order {
		out = append(out, windowsPeakRSS(pid))
	}
	return out
}

func jobProcessIDs(job windows.Handle) ([]int, error) {
	const header = 8
	ptrSize := int(unsafe.Sizeof(uintptr(0)))
	size := header + 64*ptrSize
	for attempt := 0; attempt < 3; attempt++ {
		buf := make([]byte, size)
		var ret uint32
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicProcessIdList,
			uintptr(unsafe.Pointer(&buf[0])), uint32(len(buf)), &ret)
		if err == windows.ERROR_MORE_DATA {
			assigned := int(binary.LittleEndian.Uint32(buf[0:4]))
			size = header + (assigned+1)*ptrSize
			continue
		}
		if err != nil {
			return nil, err
		}
		return decodeJobPIDs(buf), nil
	}
	return nil, fmt.Errorf("作业进程列表在三次查询内没有稳定下来")
}

func decodeJobPIDs(buf []byte) []int {
	if len(buf) < 8 {
		return nil
	}
	count := int(binary.LittleEndian.Uint32(buf[4:8]))
	ptrSize := int(unsafe.Sizeof(uintptr(0)))
	out := make([]int, 0, count)
	for i := 0; i < count; i++ {
		off := 8 + i*ptrSize
		if off+ptrSize > len(buf) {
			break
		}
		var pid uintptr
		if ptrSize == 8 {
			pid = uintptr(binary.LittleEndian.Uint64(buf[off : off+8]))
		} else {
			pid = uintptr(binary.LittleEndian.Uint32(buf[off : off+4]))
		}
		if pid > 0 {
			out = append(out, int(pid))
		}
	}
	return out
}

type processMemoryCountersEX struct {
	cb                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

var procGetProcessMemoryInfo = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")

func windowsPeakRSS(pid int) PeakRSS {
	out := PeakRSS{PID: pid}
	if pid <= 0 {
		out.Reason = "无效 PID"
		return out
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ, false, uint32(pid))
	if err != nil {
		out.Reason = "打开进程失败（可能已退出）：" + err.Error()
		return out
	}
	defer windows.CloseHandle(h)
	out.Name = processImageName(h)
	var counters processMemoryCountersEX
	counters.cb = uint32(unsafe.Sizeof(counters))
	ok, _, callErr := procGetProcessMemoryInfo.Call(uintptr(h),
		uintptr(unsafe.Pointer(&counters)), uintptr(counters.cb))
	if ok == 0 {
		out.Reason = "读取峰值内存失败：" + callErr.Error()
		return out
	}
	out.Bytes, out.Available = uint64(counters.PeakWorkingSetSize), true
	return out
}

func processImageName(h windows.Handle) string {
	buf := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(buf[:size]))
}
