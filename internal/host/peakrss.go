package host

import (
	"bytes"
	"strconv"
)

type PeakRSS struct {
	PID       int    `json:"pid"`
	Name      string `json:"name"`
	Bytes     uint64 `json:"peak_rss_bytes"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

const PeakRSSWarnBytes = 4 << 30

func (h *Host) ChildPeakRSS() []PeakRSS {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	var roots []int
	if h.cmd != nil && h.running {
		if h.cmd.pid > 0 {
			roots = append(roots, h.cmd.pid)
		}
		if h.cmd.nodePID > 0 {
			roots = append(roots, h.cmd.nodePID)
		}
	}
	h.mu.Unlock()
	if len(roots) == 0 {
		return []PeakRSS{{Reason: "宿主当前没有运行中的子进程"}}
	}
	return childPeakRSS(roots)
}

func parseVmHWM(status []byte) (uint64, bool) {
	for _, line := range bytes.Split(status, []byte("\n")) {
		if !bytes.HasPrefix(line, []byte("VmHWM:")) {
			continue
		}
		fields := bytes.Fields(line[len("VmHWM:"):])
		if len(fields) < 2 || !bytes.Equal(fields[1], []byte("kB")) {
			return 0, false
		}
		kb, err := strconv.ParseUint(string(fields[0]), 10, 64)
		if err != nil {
			return 0, false
		}
		return kb * 1024, true
	}
	return 0, false
}

func parsePgrp(stat []byte) (int, bool) {
	close := bytes.LastIndexByte(stat, ')')
	if close < 0 {
		return 0, false
	}
	fields := bytes.Fields(stat[close+1:])
	if len(fields) < 3 {
		return 0, false
	}
	pgrp, err := strconv.Atoi(string(fields[2]))
	if err != nil || pgrp <= 0 {
		return 0, false
	}
	return pgrp, true
}
