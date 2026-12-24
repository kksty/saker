//go:build windows

package host

import (
	"os/exec"
	"testing"
)

func sleeperCommand() *exec.Cmd {
	return exec.Command("cmd", "/c", "ping", "-n", "60", "127.0.0.1")
}

func TestSetProcAttrPreparesWindowsTree(t *testing.T) {
	cmd := sleeperCommand()
	setProcAttr(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow {
		t.Fatalf("SysProcAttr = %+v, want HideWindow", cmd.SysProcAttr)
	}
}
