//go:build !windows

package host

import (
	"os/exec"
	"syscall"
	"testing"
)

func sleeperCommand() *exec.Cmd {
	return exec.Command("sleep", "60")
}

func TestSetProcAttrPreparesPOSIXGroup(t *testing.T) {
	cmd := sleeperCommand()
	setProcAttr(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
		t.Fatalf("SysProcAttr = %+v, want Setpgid", cmd.SysProcAttr)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	pgid, err := syscall.Getpgid(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("Getpgid: %v", err)
	}
	if pgid != cmd.Process.Pid {
		t.Fatalf("pgid = %d, want the child's own pid %d", pgid, cmd.Process.Pid)
	}
}
