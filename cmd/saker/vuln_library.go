package main

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/kksty/saker/internal/vulnlib"
)

type vulnQuarantine struct {
	Path   string    `json:"path"`
	Reason string    `json:"reason"`
	At     time.Time `json:"quarantined_at"`
}

func openVulnLibrary(dir string) (*vulnlib.Library, *vulnQuarantine, error) {
	lib, err := vulnlib.Open(dir)
	if err == nil {
		return lib, nil, nil
	}
	if !errors.Is(err, vulnlib.ErrCorrupt) {
		return nil, nil, err
	}
	moved, qerr := vulnlib.QuarantineCorruptIndex(dir)
	if qerr != nil {
		return nil, nil, fmt.Errorf("索引损坏（%v），另存失败，未覆盖原文件：%w", err, qerr)
	}
	log.Printf("漏洞库索引损坏，已另存为 %s，以空库继续启动：%v", moved, err)
	lib, oerr := vulnlib.Open(dir)
	if oerr != nil {
		return nil, nil, oerr
	}
	return lib, &vulnQuarantine{Path: moved, Reason: err.Error(), At: time.Now()}, nil
}
