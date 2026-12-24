//go:build !windows && !linux

package host

import "os/exec"

func setDeathSignal(*exec.Cmd) {}
