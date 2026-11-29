package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"portkill/internal/config"
	"portkill/internal/ports"
	"portkill/internal/process"
)

type mockScanner struct {
	entries []ports.PortEntry
}

func (m *mockScanner) Scan(_ context.Context, _ ports.ScanOptions) ([]ports.PortEntry, error) {
	return m.entries, nil
}

type mockKillCall struct {
	pid  int32
	mode process.KillMode
}

type mockKiller struct {
	calls []mockKillCall
}

func (m *mockKiller) Kill(_ context.Context, pid int32, mode process.KillMode) process.KillResult {
	m.calls = append(m.calls, mockKillCall{pid: pid, mode: mode})
	return process.KillResult{PID: pid, KilledCount: 1}
}

func TestCLILaunchesTUIByDefault(t *testing.T) {
	var launched bool
	var gotFilter string
	var gotAll bool

	r := &Runner{
		Scanner: &mockScanner{},
		Killer:  &mockKiller{},
		Config:  config.Default(),
		Out:     &bytes.Buffer{},
		Err:     &bytes.Buffer{},
		LaunchTUI: func(initialFilter string, includeAll bool) error {
			launched = true
			gotFilter = initialFilter
			gotAll = includeAll
			return nil
		},
	}

	code := r.Run(context.Background(), []string{"--port", "3000", "--all"})
	if code != 0 || !launched || gotFilter != "3000" || !gotAll {
		t.Fatalf("unexpected TUI launch state: code=%d launched=%v filter=%q all=%v",
			code, launched, gotFilter, gotAll)
	}
}

func TestCLIQuickKillDeduplicatesPID(t *testing.T) {
	entries := []ports.PortEntry{
		{Port: 3000, Protocol: ports.ProtoTCP, LocalAddr: "0.0.0.0", PID: 5555, ProcessName: "node.exe"},
		{Port: 3000, Protocol: ports.ProtoTCP, LocalAddr: "::", PID: 5555, ProcessName: "node.exe"},
	}
	killer := &mockKiller{}
	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}

	r := &Runner{
		Scanner: &mockScanner{entries: entries},
		Killer:  killer,
		Config:  config.Default(),
		Out:     out,
		Err:     errOut,
	}

	code := r.Run(context.Background(), []string{"-t", "3000"})
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr: %s)", code, errOut.String())
	}
	if len(killer.calls) != 1 || killer.calls[0].pid != 5555 || killer.calls[0].mode != process.ModeTree {
		t.Fatalf("unexpected killer calls: %+v", killer.calls)
	}
	if !strings.Contains(out.String(), "Killed node.exe (PID 5555) on :3000") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestCLIListJSON(t *testing.T) {
	entries := []ports.PortEntry{
		{Port: 5173, Protocol: ports.ProtoTCP, LocalAddr: "127.0.0.1", PID: 4242, ProcessName: "node.exe", Tag: "Vite"},
	}
	out := &bytes.Buffer{}
	r := &Runner{
		Scanner: &mockScanner{entries: entries},
		Killer:  &mockKiller{},
		Config:  config.Default(),
		Out:     out,
		Err:     &bytes.Buffer{},
	}

	code := r.Run(context.Background(), []string{"ls", "--json"})
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	var decoded []ports.PortEntry
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, out.String())
	}
	if len(decoded) != 1 || decoded[0].Port != 5173 {
		t.Fatalf("unexpected decoded entries: %+v", decoded)
	}
}

func TestCLISystemProcessPromptsAndCancels(t *testing.T) {
	entries := []ports.PortEntry{
		{Port: 445, PID: 4, ProcessName: "System", IsSystem: true, SystemReason: "Windows Kernel"},
	}
	killer := &mockKiller{}
	out := &bytes.Buffer{}
	r := &Runner{
		Scanner: &mockScanner{entries: entries},
		Killer:  killer,
		Config:  config.Default(),
		Out:     out,
		Err:     &bytes.Buffer{},
		In:      strings.NewReader("n\n"),
	}

	code := r.Run(context.Background(), []string{"445"})
	if code != 0 {
		t.Fatalf("expected exit 0 on cancel, got %d", code)
	}
	if len(killer.calls) != 0 {
		t.Fatal("expected no kill call when user declined confirmation")
	}
	if !strings.Contains(out.String(), "Cancelled.") {
		t.Fatalf("expected Cancelled. in stdout, got %q", out.String())
	}
}
