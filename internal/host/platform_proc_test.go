package host

import (
	"testing"
	"time"
)

func TestKillGroupTerminatesTheProcessTree(t *testing.T) {
	cmd := sleeperCommand()
	setProcAttr(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleeper: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	killGroup(cmd)
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("process tree survived killGroup (pid %d)", cmd.Process.Pid)
	}
}

func TestKillGroupWithoutProcessIsSafe(t *testing.T) {
	cmd := sleeperCommand()
	setProcAttr(cmd)
	killGroup(cmd)
}
