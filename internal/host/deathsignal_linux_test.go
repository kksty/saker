//go:build linux

package host

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestSetProcAttrArmsTheParentDeathSignal(t *testing.T) {
	cmd := exec.Command("true")
	setProcAttr(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatal("setProcAttr left SysProcAttr nil")
	}
	if !cmd.SysProcAttr.Setpgid {
		t.Fatalf("Setpgid = false, want the host in its own group")
	}
	if cmd.SysProcAttr.Pdeathsig != syscall.SIGKILL {
		t.Fatalf("Pdeathsig = %v, want SIGKILL", cmd.SysProcAttr.Pdeathsig)
	}
}

func TestSetProcAttrKeepsOnlyTheGroupAndTheDeathSignal(t *testing.T) {
	cmd := exec.Command("true")
	setProcAttr(cmd)
	if cmd.SysProcAttr.Setsid {
		t.Fatal("Setsid must stay false: the child would leave saker's terminal and the group")
	}
	if cmd.SysProcAttr.Credential != nil {
		t.Fatalf("Credential = %+v, want nil (no account switch)", cmd.SysProcAttr.Credential)
	}
}
