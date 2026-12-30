package main

import (
	"fmt"
	"io"
	"strings"
	"time"
)

type cliTimeResponse struct {
	Now              time.Time `json:"now"`
	Timezone         string    `json:"timezone"`
	Zone             string    `json:"zone,omitempty"`
	UnixMS           int64     `json:"unix_ms"`
	UTCOffsetSeconds int       `json:"utc_offset_seconds"`
}

func cliTimeCmd(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("time")
	if ok, code := cliParse(fs, args, stdout, stderr); !ok {
		return code
	}
	conn, err := cfg.resolve(getenv)
	if err != nil {
		return cliConfigFail(stderr, err)
	}
	body, err := conn.get("/time", nil)
	if err != nil {
		return cliFail(stderr, err)
	}
	var out cliTimeResponse
	if err := cliDecode(body, &out); err != nil {
		return cliFail(stderr, err)
	}
	if out.Now.IsZero() || strings.TrimSpace(out.Timezone) == "" || out.UnixMS == 0 {
		return cliFail(stderr, fmt.Errorf("时间响应缺少 now/timezone/unix_ms"))
	}
	fmt.Fprintln(stdout, strings.TrimSpace(string(body)))
	return 0
}
