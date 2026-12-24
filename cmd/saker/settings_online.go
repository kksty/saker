package main

import (
	"context"
	"log"

	"github.com/kksty/saker/internal/settings"
)

func (h *hub) settingsOnlineLink() (base, token, agent string, ok bool) {
	local := h.cfg.LocalHost
	if local == nil {
		return "", "", "", false
	}
	if !local.Status().Online {
		return "", "", "", false
	}
	return local.Endpoint(), local.Token(), local.Agent(), true
}

func (h *hub) checkModel(ctx context.Context, m settings.Model, includeModels bool) settings.ModelProbe {
	if h.settings == nil {
		return settings.ModelProbe{Error: "设置存储未初始化"}
	}
	if base, token, _, ok := h.settingsOnlineLink(); ok {
		probe, err := h.settings.CheckModelOnline(ctx, base, token, m, includeModels)
		if err == nil {
			return probe
		}
		if ctx.Err() != nil {
			return settings.ModelProbe{Error: ctx.Err().Error(), Source: "host"}
		}
		log.Printf("settings: 宿主连通性检测失败，回退自探测：%s", h.settings.ProbeError(m, err.Error()))
	}
	probe := h.settings.CheckModel(ctx, m)
	probe.Source = "self"
	return probe
}
