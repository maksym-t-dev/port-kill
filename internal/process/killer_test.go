package process

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("PORTKILL_HELPER_SLEEP") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func TestKillerRefusesSelfAndSystemPID(t *testing.T) {
	k := NewKiller()
	ctx := context.Background()

	if res := k.Kill(ctx, 0, ModeGraceful); res.Err == nil {
		t.Fatal("expected error when attempting to kill PID 0")
	}
	if res := k.Kill(ctx, int32(os.Getpid()), ModeForce); res.Err == nil {
		t.Fatal("expected error when attempting to kill self PID")
	}
}

func TestKillerTerminatesSubprocess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	cmd := exec.Command(exe, "-test.run=^TestHelperProcess$")
	cmd.Env = append(os.Environ(), "PORTKILL_HELPER_SLEEP=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper process: %v", err)
	}

	pid := int32(cmd.Process.Pid)
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	k := NewKiller()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	res := k.Kill(ctx, pid, ModeGraceful)
	if res.Err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("Kill failed: %v", res.Err)
	}

	select {
	case <-waitDone:
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("helper process did not exit after Kill")
	}
}
