package api

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/kksty/saker/internal/host"
)

type procPeakEntry struct {
	PID       int    `json:"pid"`
	Name      string `json:"name"`
	PeakBytes uint64 `json:"peak_rss_bytes"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

type procPeakEvent struct {
	Kind      string          `json:"kind"`
	At        time.Time       `json:"at"`
	Processes []procPeakEntry `json:"processes"`
	V         int             `json:"v,omitempty"`
}

func (s *Server) recordChildPeaks(runID string) {
	if s == nil || s.ChildPeaks == nil || strings.TrimSpace(runID) == "" {
		return
	}
	peaks := s.ChildPeaks()
	if len(peaks) == 0 {
		return
	}
	ev := procPeakEvent{Kind: "proc_peak", At: time.Now(), Processes: make([]procPeakEntry, 0, len(peaks))}
	for _, p := range peaks {
		ev.Processes = append(ev.Processes, procPeakEntry{
			PID: p.PID, Name: p.Name, PeakBytes: p.Bytes, Available: p.Available, Reason: p.Reason,
		})
	}
	if err := s.appendEvent(runID, ev); err != nil && !errors.Is(err, errNoJournal) {
		log.Printf("run %s：记录子进程峰值内存失败：%v", runID, err)
	}
	for _, p := range peaks {
		if !p.Available || p.Bytes <= host.PeakRSSWarnBytes {
			continue
		}
		s.addRunWarning(runID, fmt.Sprintf(
			"子进程峰值内存 %.1f GiB 超过 %d GiB 记账阈值：pid=%d name=%s（只记录，未设上限、未终止进程）",
			float64(p.Bytes)/(1<<30), host.PeakRSSWarnBytes>>30, p.PID, peakProcessName(p.Name)))
	}
}

func peakProcessName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "未知"
	}
	return name
}
