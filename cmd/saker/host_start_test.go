package main

import (
	"context"
	"errors"
	"testing"

	"github.com/kksty/saker/internal/host"
)

func TestStartInterrupted(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"stop signal during the readiness wait", canceled, context.Canceled, true},
		{"host not ready, nobody stopped saker", context.Background(), host.ErrNotReady, false},
		{"a launch failure with nobody stopping saker", context.Background(), errors.New("本地宿主启动失败：permission denied"), false},
		{"readiness failure racing the stop signal", canceled, errors.New("本地宿主没就绪：模型不可用"), false},
	}
	for _, c := range cases {
		if got := startInterrupted(c.ctx, c.err); got != c.want {
			t.Errorf("%s: startInterrupted = %v, want %v", c.name, got, c.want)
		}
	}
}
