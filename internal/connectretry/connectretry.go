package connectretry

import (
	"context"
	"errors"
	"net"
	"os"
	"syscall"
	"time"
)

var Delays = []time.Duration{
	300 * time.Millisecond,
	time.Second,
	2 * time.Second,
	4 * time.Second,
}

const Window = 8 * time.Second

const wsaeTimedout = syscall.Errno(10060)

func IsTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == wsaeTimedout || errors.Is(errno, syscall.ETIMEDOUT)
	}
	return false
}

func Label() string {
	out := ""
	for i, d := range Delays {
		if i > 0 {
			out += "/"
		}
		out += d.String()
	}
	return out + "，整段上限 " + Window.String()
}

func WaitForNext(attempt int, deadline time.Time) time.Duration {
	remaining := time.Until(deadline)
	if remaining <= 0 || attempt < 1 || attempt > len(Delays) {
		return 0
	}
	if d := Delays[attempt-1]; d < remaining {
		return d
	}
	return remaining
}
