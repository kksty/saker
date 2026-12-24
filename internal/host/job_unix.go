//go:build !windows

package host

import "os/exec"

func guardChild(*exec.Cmd) error { return nil }
