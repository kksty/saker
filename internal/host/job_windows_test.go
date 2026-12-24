//go:build windows

package host

import (
	"os"
	"os/exec"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestClosingTheJobKillsAssignedChildren(t *testing.T) {
	if os.Getenv("SAKER_JOB_HELPER") == "1" {
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}

	job, err := newJobHandle()
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = windows.CloseHandle(job)
		}
	}()

	cmd := exec.Command(os.Args[0], "-test.run=TestClosingTheJobKillsAssignedChildren")
	cmd.Env = append(os.Environ(), "SAKER_JOB_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	if err := assignToJob(job, cmd.Process.Pid); err != nil {
		_ = cmd.Process.Kill()
		t.Fatal(err)
	}

	select {
	case <-done:
		t.Fatal("child exited before the job was closed")
	case <-time.After(300 * time.Millisecond):
	}

	if err := windows.CloseHandle(job); err != nil {
		t.Fatal(err)
	}
	closed = true

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("child survived the job handle close")
	}
}

func TestGuardChildAssignsIntoTheProcessJob(t *testing.T) {
	if os.Getenv("SAKER_JOB_HELPER") == "1" {
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestGuardChildAssignsIntoTheProcessJob")
	cmd.Env = append(os.Environ(), "SAKER_JOB_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()
	if err := guardChild(cmd); err != nil {
		t.Fatalf("guardChild: %v", err)
	}

	job, err := childJob()
	if err != nil {
		t.Fatal(err)
	}
	info := jobBasicAccounting{}
	var ret uint32
	if err := windows.QueryInformationJobObject(job, jobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), &ret); err != nil {
		t.Skipf("cannot query the job on this Windows build: %v", err)
	}
	if info.ActiveProcesses == 0 {
		t.Fatal("the child was not assigned to the process job")
	}
}

type jobBasicAccounting struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
}

const jobObjectBasicAccountingInformation = 1
