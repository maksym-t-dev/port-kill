// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/buildinfo"
	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"
	"github.com/maksym-t-dev/port-kill/internal/testutil"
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

func TestCLIVersion(t *testing.T) {
	if buildinfo.Version != "0.2.2" {
		t.Fatalf("expected Version 0.2.2, got %q", buildinfo.Version)
	}
	for _, arg := range []string{"version", "-v", "--version"} {
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
		}
		code := r.Run(context.Background(), []string{arg})
		if code != 0 {
			t.Fatalf("arg %q: expected exit 0, got %d", arg, code)
		}
		got := strings.TrimSpace(out.String())
		lines := strings.Split(got, "\n")
		if len(lines) == 0 || lines[0] != "portkill v0.2.2" {
			t.Fatalf("arg %q: unexpected first line in %q", arg, out.String())
		}
		for _, want := range []string{buildinfo.Copyright, buildinfo.License, buildinfo.SourceURL} {
			if !strings.Contains(got, want) {
				t.Fatalf("arg %q: expected %q in output %q", arg, want, got)
			}
		}
	}
}

func TestCLIFlagsAfterPositionalArgs(t *testing.T) {
	entries := []ports.PortEntry{
		{Port: 3000, Protocol: ports.ProtoTCP, LocalAddr: "0.0.0.0", PID: 5555, ProcessName: "node.exe"},
		{Port: 8080, Protocol: ports.ProtoTCP, LocalAddr: "127.0.0.1", PID: 6666, ProcessName: "go.exe"},
		{Port: 445, Protocol: ports.ProtoTCP, LocalAddr: "0.0.0.0", PID: 4, ProcessName: "System", IsSystem: true, SystemReason: "Windows Kernel"},
	}

	tests := []struct {
		name      string
		args      []string
		wantPIDs  []int32
		wantModes []process.KillMode
	}{
		{
			name:      "port then -t",
			args:      []string{"3000", "-t"},
			wantPIDs:  []int32{5555},
			wantModes: []process.KillMode{process.ModeTree},
		},
		{
			name:      "system port then -f -y",
			args:      []string{"445", "-f", "-y"},
			wantPIDs:  []int32{4},
			wantModes: []process.KillMode{process.ModeForce},
		},
		{
			name:      "multiple ports then -t",
			args:      []string{"3000", "8080", "-t"},
			wantPIDs:  []int32{5555, 6666},
			wantModes: []process.KillMode{process.ModeTree, process.ModeTree},
		},
		{
			name:      "kill subcommand with flags after port",
			args:      []string{"kill", "3000", "-f"},
			wantPIDs:  []int32{5555},
			wantModes: []process.KillMode{process.ModeForce},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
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

			code := r.Run(context.Background(), tc.args)
			if code != 0 {
				t.Fatalf("expected exit 0, got %d (stderr: %s)", code, errOut.String())
			}
			if len(killer.calls) != len(tc.wantPIDs) {
				t.Fatalf("expected %d kill calls, got %+v", len(tc.wantPIDs), killer.calls)
			}
			for i := range tc.wantPIDs {
				if killer.calls[i].pid != tc.wantPIDs[i] || killer.calls[i].mode != tc.wantModes[i] {
					t.Fatalf("call %d: expected pid=%d mode=%v, got %+v", i, tc.wantPIDs[i], tc.wantModes[i], killer.calls[i])
				}
			}
		})
	}
}

func TestCLIPortFlagWithKillFlags(t *testing.T) {
	entries := []ports.PortEntry{
		{Port: 3000, Protocol: ports.ProtoTCP, LocalAddr: "0.0.0.0", PID: 5555, ProcessName: "node.exe"},
		{Port: 8080, Protocol: ports.ProtoTCP, LocalAddr: "127.0.0.1", PID: 6666, ProcessName: "go.exe"},
	}

	tests := []struct {
		name      string
		args      []string
		wantPIDs  []int32
		wantModes []process.KillMode
	}{
		{
			name:      "-p 3000 -t",
			args:      []string{"-p", "3000", "-t"},
			wantPIDs:  []int32{5555},
			wantModes: []process.KillMode{process.ModeTree},
		},
		{
			name:      "-p 3000 -f",
			args:      []string{"-p", "3000", "-f"},
			wantPIDs:  []int32{5555},
			wantModes: []process.KillMode{process.ModeForce},
		},
		{
			name:      "kill -p 3000 -p 8080 -t",
			args:      []string{"kill", "-p", "3000", "-p", "8080", "-t"},
			wantPIDs:  []int32{5555, 6666},
			wantModes: []process.KillMode{process.ModeTree, process.ModeTree},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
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

			code := r.Run(context.Background(), tc.args)
			if code != 0 {
				t.Fatalf("expected exit 0, got %d (stderr: %s)", code, errOut.String())
			}
			if len(killer.calls) != len(tc.wantPIDs) {
				t.Fatalf("expected %d kill calls, got %+v", len(tc.wantPIDs), killer.calls)
			}
			for i := range tc.wantPIDs {
				if killer.calls[i].pid != tc.wantPIDs[i] || killer.calls[i].mode != tc.wantModes[i] {
					t.Fatalf("call %d: expected pid=%d mode=%v, got %+v", i, tc.wantPIDs[i], tc.wantModes[i], killer.calls[i])
				}
			}
		})
	}
}

func TestCLIMultipleSystemConfirmationsPiped(t *testing.T) {
	entries := []ports.PortEntry{
		{Port: 135, PID: 100, ProcessName: "svchost.exe", IsSystem: true, SystemReason: "RPC"},
		{Port: 445, PID: 4, ProcessName: "System", IsSystem: true, SystemReason: "Windows Kernel"},
	}

	t.Run("both confirmed via piped input", func(t *testing.T) {
		killer := &mockKiller{}
		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: entries},
			Killer:  killer,
			Config:  config.Default(),
			Out:     out,
			Err:     errOut,
			In:      strings.NewReader("y\ny\n"),
		}

		code := r.Run(context.Background(), []string{"135", "445"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stderr: %s)", code, errOut.String())
		}
		if len(killer.calls) != 2 {
			t.Fatalf("expected 2 kill calls after y\\ny\\n, got %+v (stdout: %s)", killer.calls, out.String())
		}
	})

	t.Run("second declined cancels all", func(t *testing.T) {
		killer := &mockKiller{}
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: entries},
			Killer:  killer,
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
			In:      strings.NewReader("y\nn\n"),
		}

		code := r.Run(context.Background(), []string{"135", "445"})
		if code != 0 {
			t.Fatalf("expected exit 0 on cancel, got %d", code)
		}
		if len(killer.calls) != 0 {
			t.Fatalf("expected 0 kill calls when second prompt declined, got %+v", killer.calls)
		}
		if !strings.Contains(out.String(), "Cancelled.") {
			t.Fatalf("expected Cancelled. in stdout, got %q", out.String())
		}
	})
}

func TestCLIListCPUColumn(t *testing.T) {
	t.Run("single-shot zero CPU displays dash", func(t *testing.T) {
		entries := []ports.PortEntry{
			{Port: 3000, Protocol: ports.ProtoTCP, LocalAddr: "127.0.0.1", PID: 1001, ProcessName: "node.exe", CPUPercent: 0},
		}
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: entries},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
		}

		code := r.Run(context.Background(), []string{"ls"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		got := out.String()
		if strings.Contains(got, "0.0%") {
			t.Fatalf("expected single-shot ls not to show 0.0%%, got:\n%s", got)
		}
		if !strings.Contains(got, " - ") {
			t.Fatalf("expected dash placeholder in CPU column, got:\n%s", got)
		}
	})

	t.Run("non-zero CPU sample renders percentages", func(t *testing.T) {
		entries := []ports.PortEntry{
			{Port: 3000, Protocol: ports.ProtoTCP, LocalAddr: "127.0.0.1", PID: 1001, ProcessName: "node.exe", CPUPercent: 12.5},
		}
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: entries},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
		}

		code := r.Run(context.Background(), []string{"ls"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		if !strings.Contains(out.String(), "12.5%") {
			t.Fatalf("expected 12.5%% in ls output, got:\n%s", out.String())
		}
	})

	t.Run("ls accepts flags after filter positional", func(t *testing.T) {
		entries := []ports.PortEntry{
			{Port: 5173, Protocol: ports.ProtoTCP, LocalAddr: "127.0.0.1", PID: 4242, ProcessName: "node.exe", Tag: "Vite"},
			{Port: 3000, Protocol: ports.ProtoTCP, LocalAddr: "127.0.0.1", PID: 1001, ProcessName: "node.exe", Tag: "Next.js"},
		}
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: entries},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
		}

		code := r.Run(context.Background(), []string{"ls", "5173", "--json"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		var decoded []ports.PortEntry
		if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out.String())
		}
		if len(decoded) != 1 || decoded[0].Port != 5173 {
			t.Fatalf("expected only port 5173, got %+v", decoded)
		}
	})
}

func TestReorderFlagsDoubleDash(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		valueFlags map[string]bool
		want       []string
	}{
		{
			name:       "flag after positional moves ahead",
			args:       []string{"3000", "-t"},
			valueFlags: portValueFlags,
			want:       []string{"-t", "3000"},
		},
		{
			name:       "double dash stops flag reordering",
			args:       []string{"3000", "--", "-t"},
			valueFlags: portValueFlags,
			want:       []string{"3000", "--", "-t"},
		},
		{
			name:       "listen before double dash vs after double dash",
			args:       []string{"3000", "--listen", "--", "--all", "-f"},
			valueFlags: portValueFlags,
			want:       []string{"--listen", "3000", "--", "--all", "-f"},
		},
		{
			name:       "listen after double dash stays after double dash",
			args:       []string{"3000", "--", "--listen"},
			valueFlags: portValueFlags,
			want:       []string{"3000", "--", "--listen"},
		},
		{
			name:       "leading double dash preserves all trailing flags",
			args:       []string{"--", "--listen", "-p", "3000"},
			valueFlags: portValueFlags,
			want:       []string{"--", "--listen", "-p", "3000"},
		},
		{
			name:       "value flag does not swallow double dash",
			args:       []string{"-p", "--", "3000", "--listen"},
			valueFlags: portValueFlags,
			want:       []string{"-p", "--", "3000", "--listen"},
		},
		{
			name:       "wait value flag does not swallow double dash",
			args:       []string{"--host", "--", "--up", "3000"},
			valueFlags: waitValueFlags,
			want:       []string{"--host", "--", "--up", "3000"},
		},
		{
			name:       "positional before value flag followed by double dash",
			args:       []string{"3000", "-p", "--", "-t"},
			valueFlags: portValueFlags,
			want:       []string{"-p", "3000", "--", "-t"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := reorderFlags(tc.args, tc.valueFlags)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("reorderFlags(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestCLISubcommandHelpAndInvalidFlags(t *testing.T) {
	helpCases := []struct {
		name     string
		args     []string
		wantText string
	}{
		{name: "ls --help", args: []string{"ls", "--help"}, wantText: "-show-secrets"},
		{name: "ls -h", args: []string{"ls", "-h"}, wantText: "Usage of ls:"},
		{name: "kill --help", args: []string{"kill", "--help"}, wantText: "Usage of kill:"},
		{name: "kill -h", args: []string{"kill", "-h"}, wantText: "-tree"},
		{name: "wait --help", args: []string{"wait", "--help"}, wantText: "Usage of wait:"},
		{name: "wait -h", args: []string{"wait", "-h"}, wantText: "-down"},
		{name: "quick kill --help", args: []string{"3000", "--help"}, wantText: "Usage of kill:"},
	}

	for _, tc := range helpCases {
		t.Run(tc.name, func(t *testing.T) {
			out := &bytes.Buffer{}
			errOut := &bytes.Buffer{}
			r := &Runner{
				Scanner: &mockScanner{},
				Killer:  &mockKiller{},
				Config:  config.Default(),
				Out:     out,
				Err:     errOut,
			}

			code := r.Run(context.Background(), tc.args)
			if code != 0 {
				t.Fatalf("%v: expected exit 0, got %d (stderr: %s)", tc.args, code, errOut.String())
			}
			if errOut.Len() != 0 {
				t.Fatalf("%v: expected empty stderr on help, got %q", tc.args, errOut.String())
			}
			if !strings.Contains(out.String(), tc.wantText) {
				t.Fatalf("%v: expected %q in stdout, got %q", tc.args, tc.wantText, out.String())
			}
		})
	}

	for _, badArgs := range [][]string{
		{"ls", "--definitely-unknown"},
		{"kill", "--definitely-unknown"},
		{"wait", "--definitely-unknown"},
	} {
		t.Run("invalid_"+badArgs[0], func(t *testing.T) {
			out := &bytes.Buffer{}
			errOut := &bytes.Buffer{}
			r := &Runner{
				Scanner: &mockScanner{},
				Killer:  &mockKiller{},
				Config:  config.Default(),
				Out:     out,
				Err:     errOut,
			}

			code := r.Run(context.Background(), badArgs)
			if code != 2 {
				t.Fatalf("%v: expected exit 2, got %d", badArgs, code)
			}
			if out.Len() != 0 {
				t.Fatalf("%v: expected empty stdout on flag error, got %q", badArgs, out.String())
			}
			if errOut.Len() == 0 {
				t.Fatalf("%v: expected error output on stderr", badArgs)
			}
		})
	}
}

type failingErrKiller struct {
	err error
}

func (f *failingErrKiller) Kill(_ context.Context, pid int32, _ process.KillMode) process.KillResult {
	return process.KillResult{PID: pid, Err: f.err}
}

func TestCLIListShowSecretsAndSanitization(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1\x1b[31m\u202E",
			PID:         4242,
			ProcessName: "node\x1b[2J\x1b[31m.exe",
			Tag:         "Vite\x1b]0;EvilTitle\x07",
			Cmdline:     "node server.js --token=supersecret99 --database-url postgres://admin:dbpass42@127.0.0.1:5432/db --port=3000",
		},
	}

	t.Run("ls --json masks secrets by default", func(t *testing.T) {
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
			t.Fatalf("invalid json: %v", err)
		}
		if len(decoded) != 1 {
			t.Fatalf("expected 1 entry, got %d", len(decoded))
		}
		cmd := decoded[0].Cmdline
		if strings.Contains(cmd, "supersecret99") || strings.Contains(cmd, "dbpass42") {
			t.Fatalf("expected secrets masked by default in ls --json, got %q", cmd)
		}
		if !strings.Contains(cmd, "--token=***") || !strings.Contains(cmd, "postgres://admin:***@127.0.0.1:5432/db") || !strings.Contains(cmd, "--port=3000") {
			t.Fatalf("unexpected masked cmdline: %q", cmd)
		}
	})

	t.Run("ls --json --show-secrets outputs unmasked cmdline", func(t *testing.T) {
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: entries},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
		}

		code := r.Run(context.Background(), []string{"ls", "--json", "--show-secrets"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		var decoded []ports.PortEntry
		if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if decoded[0].Cmdline != entries[0].Cmdline {
			t.Fatalf("expected unmasked cmdline %q, got %q", entries[0].Cmdline, decoded[0].Cmdline)
		}
	})

	t.Run("ls table output strips ANSI and bidi overrides even with --show-secrets", func(t *testing.T) {
		for _, args := range [][]string{{"ls"}, {"ls", "--show-secrets"}} {
			out := &bytes.Buffer{}
			r := &Runner{
				Scanner: &mockScanner{entries: entries},
				Killer:  &mockKiller{},
				Config:  config.Default(),
				Out:     out,
				Err:     &bytes.Buffer{},
			}
			code := r.Run(context.Background(), args)
			if code != 0 {
				t.Fatalf("%v: expected exit 0, got %d", args, code)
			}
			got := out.String()
			if strings.Contains(got, "\x1b") || strings.Contains(got, "EvilTitle") || strings.Contains(got, "\u202E") {
				t.Fatalf("%v: expected ANSI/OSC/bidi stripped from table output, got:\n%s", args, got)
			}
			if !strings.Contains(got, "node.exe") || !strings.Contains(got, "[Vite] 127.0.0.1") {
				t.Fatalf("%v: expected clean process and tag/addr in output, got:\n%s", args, got)
			}
		}
	})

	t.Run("kill output sanitizes process name, system reason, and error text", func(t *testing.T) {
		sysEntries := []ports.PortEntry{
			{
				Port:         445,
				PID:          4,
				ProcessName:  "sys\x1b[31m.exe",
				IsSystem:     true,
				SystemReason: "Kernel\x1b]0;EvilTitle\x07",
			},
		}
		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: sysEntries},
			Killer:  &failingErrKiller{err: errors.New("denied\x1b[2J")},
			Config:  config.Default(),
			Out:     out,
			Err:     errOut,
			In:      strings.NewReader("y\n"),
		}
		code := r.Run(context.Background(), []string{"kill", "445"})
		if code != 1 {
			t.Fatalf("expected exit 1 on kill error, got %d", code)
		}
		combined := out.String() + errOut.String()
		if strings.Contains(combined, "\x1b") || strings.Contains(combined, "EvilTitle") {
			t.Fatalf("expected ANSI stripped from kill output, got %q", combined)
		}
		if !strings.Contains(out.String(), "sys.exe") || !strings.Contains(out.String(), "Kernel") {
			t.Fatalf("expected sanitized prompt in stdout, got %q", out.String())
		}
		if !strings.Contains(errOut.String(), "denied") {
			t.Fatalf("expected sanitized error in stderr, got %q", errOut.String())
		}
	})
}

func TestCLIListFilterStrictPortAndRanking(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:        443,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			PID:         testutil.SafePID(1),
			ProcessName: "proxy.exe",
			Cmdline:     "proxy --upstream=127.0.0.1:3000",
		},
		{
			Port:        80,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			PID:         3000,
			ProcessName: "nginx.exe",
		},
		{
			Port:        13000,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			PID:         testutil.SafePID(2),
			ProcessName: "worker.exe",
		},
		{
			Port:        30002,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			PID:         testutil.SafePID(3),
			ProcessName: "api.exe",
		},
		{
			Port:        30001,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			PID:         testutil.SafePID(4),
			ProcessName: "vite.exe",
		},
		{
			Port:        8080,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			PID:         testutil.SafePID(5),
			ProcessName: "gateway.exe",
			Tag:         "app-3000",
		},
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			PID:         testutil.SafePID(6),
			ProcessName: "node.exe",
			Tag:         "Next.js",
		},
	}

	t.Run("-f :3000 matches exact and prefix ports only, excluding PID, cmdline, and substring port", func(t *testing.T) {
		for _, args := range [][]string{
			{"ls", "-f", ":3000", "--json"},
			{"ls", "--json", "--filter", ":3000"},
			{"ls", "-f", "port:3000", "--json"},
		} {
			out := &bytes.Buffer{}
			errOut := &bytes.Buffer{}
			r := &Runner{
				Scanner: &mockScanner{entries: entries},
				Killer:  &mockKiller{},
				Config:  config.Default(),
				Out:     out,
				Err:     errOut,
			}

			code := r.Run(context.Background(), args)
			if code != 0 {
				t.Fatalf("%v: expected exit 0, got %d (stderr: %s)", args, code, errOut.String())
			}
			var decoded []ports.PortEntry
			if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
				t.Fatalf("%v: invalid json: %v\n%s", args, err, out.String())
			}
			gotPorts := make([]uint32, len(decoded))
			for i, e := range decoded {
				gotPorts[i] = e.Port
			}
			wantPorts := []uint32{3000, 30001, 30002}
			if !reflect.DeepEqual(gotPorts, wantPorts) {
				t.Fatalf("%v: got ports %v, want %v", args, gotPorts, wantPorts)
			}
		}

		// Also verify human-readable table excludes PID 3000, cmdline match, and substring port 13000.
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: entries},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
		}
		if code := r.Run(context.Background(), []string{"ls", "-f", ":3000"}); code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		got := out.String()
		for _, forbidden := range []string{"nginx.exe", "proxy.exe", "worker.exe", "gateway.exe"} {
			if strings.Contains(got, forbidden) {
				t.Fatalf("expected strict port filter to exclude %q, got:\n%s", forbidden, got)
			}
		}
		idx3000 := strings.Index(got, ":3000 ")
		idx30001 := strings.Index(got, ":30001 ")
		idx30002 := strings.Index(got, ":30002 ")
		if idx3000 < 0 || idx30001 < 0 || idx30002 < 0 || !(idx3000 < idx30001 && idx30001 < idx30002) {
			t.Fatalf("expected :3000 before :30001 before :30002 in table output, got:\n%s", got)
		}
	})

	t.Run("-f 3000 ranks exact port before prefix before tag before PID before cmdline/substring", func(t *testing.T) {
		for _, args := range [][]string{
			{"ls", "-f", "3000", "--json"},
			{"ls", "--filter", "3000", "--json"},
			{"ls", "-p", "3000", "--json"},
			{"ls", "3000", "--json"},
		} {
			out := &bytes.Buffer{}
			errOut := &bytes.Buffer{}
			r := &Runner{
				Scanner: &mockScanner{entries: entries},
				Killer:  &mockKiller{},
				Config:  config.Default(),
				Out:     out,
				Err:     errOut,
			}

			code := r.Run(context.Background(), args)
			if code != 0 {
				t.Fatalf("%v: expected exit 0, got %d (stderr: %s)", args, code, errOut.String())
			}
			var decoded []ports.PortEntry
			if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
				t.Fatalf("%v: invalid json: %v\n%s", args, err, out.String())
			}
			gotPorts := make([]uint32, len(decoded))
			for i, e := range decoded {
				gotPorts[i] = e.Port
			}
			// Tier 1: 3000 (exact port)
			// Tier 2: 30001, 30002 (port prefix, tie-broken by Port ascending)
			// Tier 3: 8080 (tag match)
			// Tier 4: 80 (PID 3000)
			// Tier 5: 443 (cmdline), 13000 (port substring), tie-broken by Port ascending
			wantPorts := []uint32{3000, 30001, 30002, 8080, 80, 443, 13000}
			if !reflect.DeepEqual(gotPorts, wantPorts) {
				t.Fatalf("%v: got ranked ports %v, want %v", args, gotPorts, wantPorts)
			}
		}

		// Verify human-readable table respects the same ranked order.
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: entries},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
		}
		if code := r.Run(context.Background(), []string{"ls", "-f", "3000"}); code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		// 1 header line + 7 data lines
		if len(lines) != 8 {
			t.Fatalf("expected 8 output lines (header + 7 rows), got %d:\n%s", len(lines), out.String())
		}
		wantPrefixes := []string{":3000 ", ":30001 ", ":30002 ", ":8080 ", ":80 ", ":443 ", ":13000 "}
		for i, prefix := range wantPrefixes {
			if !strings.HasPrefix(lines[i+1], prefix) {
				t.Fatalf("row %d: expected prefix %q, got line %q\nfull output:\n%s", i, prefix, lines[i+1], out.String())
			}
		}
	})
}

func TestCLIListEmptyStateHints(t *testing.T) {
	entries := []ports.PortEntry{
		{Port: 5173, Protocol: ports.ProtoTCP, LocalAddr: "127.0.0.1", PID: testutil.SafePID(10), ProcessName: "vite.exe"},
	}

	t.Run("port filter without -a suggests portkill ls -a -p <port>", func(t *testing.T) {
		for _, args := range [][]string{
			{"ls", "-p", "3000"},
			{"ls", "-f", ":3000"},
			{"ls", "--filter", "port:3000"},
			{"ls", "3000"},
		} {
			out := &bytes.Buffer{}
			errOut := &bytes.Buffer{}
			r := &Runner{
				Scanner: &mockScanner{entries: entries},
				Killer:  &mockKiller{},
				Config:  config.Default(),
				Out:     out,
				Err:     errOut,
			}
			code := r.Run(context.Background(), args)
			if code != 0 {
				t.Fatalf("%v: expected exit 0, got %d (stderr: %s)", args, code, errOut.String())
			}
			got := out.String()
			if !strings.Contains(got, "portkill ls -a -p 3000") {
				t.Fatalf("%v: expected hint 'portkill ls -a -p 3000', got %q", args, got)
			}
		}
	})

	t.Run("non-port filter without -a suggests portkill ls -a", func(t *testing.T) {
		for _, args := range [][]string{
			{"ls", "-f", "postgres"},
			{"ls", "-p", "proc:redis"},
		} {
			out := &bytes.Buffer{}
			r := &Runner{
				Scanner: &mockScanner{entries: entries},
				Killer:  &mockKiller{},
				Config:  config.Default(),
				Out:     out,
				Err:     &bytes.Buffer{},
			}
			code := r.Run(context.Background(), args)
			if code != 0 {
				t.Fatalf("%v: expected exit 0, got %d", args, code)
			}
			got := out.String()
			if !strings.Contains(got, "portkill ls -a") {
				t.Fatalf("%v: expected hint 'portkill ls -a', got %q", args, got)
			}
			if strings.Contains(got, "portkill ls -a -p") {
				t.Fatalf("%v: did not expect port-specific hint for non-port filter, got %q", args, got)
			}
		}
	})

	t.Run("filter with -a does not suggest -a again", func(t *testing.T) {
		for _, args := range [][]string{
			{"ls", "-a", "-p", "3000"},
			{"ls", "-a", "-f", "postgres"},
		} {
			out := &bytes.Buffer{}
			r := &Runner{
				Scanner: &mockScanner{entries: entries},
				Killer:  &mockKiller{},
				Config:  config.Default(),
				Out:     out,
				Err:     &bytes.Buffer{},
			}
			code := r.Run(context.Background(), args)
			if code != 0 {
				t.Fatalf("%v: expected exit 0, got %d", args, code)
			}
			got := out.String()
			if !strings.Contains(got, "No sockets matched") {
				t.Fatalf("%v: expected 'No sockets matched', got %q", args, got)
			}
			if strings.Contains(got, "portkill ls -a") {
				t.Fatalf("%v: unexpected -a hint when -a is already set: %q", args, got)
			}
		}
	})

	t.Run("unfiltered empty output prints default message", func(t *testing.T) {
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
		}
		if code := r.Run(context.Background(), []string{"ls"}); code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		if strings.TrimSpace(out.String()) != "No active ports found." {
			t.Fatalf("unexpected empty output: %q", out.String())
		}
	})

	t.Run("unmatched filter ANSI sequences are sanitized in hint", func(t *testing.T) {
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: entries},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
		}
		if code := r.Run(context.Background(), []string{"ls", "-f", "redis\x1b[31m"}); code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		if strings.Contains(out.String(), "\x1b") {
			t.Fatalf("expected ANSI sequences stripped from hint, got %q", out.String())
		}
	})
}

func TestCLIListJSONEmptyRemainsStrictJSON(t *testing.T) {
	entries := []ports.PortEntry{
		{Port: 5173, Protocol: ports.ProtoTCP, LocalAddr: "127.0.0.1", PID: testutil.SafePID(20), ProcessName: "vite.exe"},
	}

	for _, args := range [][]string{
		{"ls", "--json"},
		{"ls", "--json", "-p", "3000"},
		{"ls", "--json", "-f", ":3000"},
		{"ls", "--json", "-f", "postgres"},
		{"ls", "-a", "--json", "-p", "3000"},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			scanner := &mockScanner{entries: entries}
			if len(args) == 2 {
				scanner = &mockScanner{}
			}
			out := &bytes.Buffer{}
			errOut := &bytes.Buffer{}
			r := &Runner{
				Scanner: scanner,
				Killer:  &mockKiller{},
				Config:  config.Default(),
				Out:     out,
				Err:     errOut,
			}

			code := r.Run(context.Background(), args)
			if code != 0 {
				t.Fatalf("%v: expected exit 0, got %d (stderr: %s)", args, code, errOut.String())
			}
			if errOut.Len() != 0 {
				t.Fatalf("%v: expected empty stderr, got %q", args, errOut.String())
			}
			if strings.TrimSpace(out.String()) != "[]" {
				t.Fatalf("%v: expected strict '[]' JSON output without hints, got %q", args, out.String())
			}
			var decoded []ports.PortEntry
			if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
				t.Fatalf("%v: invalid json: %v\n%s", args, err, out.String())
			}
			if len(decoded) != 0 {
				t.Fatalf("%v: expected 0 entries, got %+v", args, decoded)
			}
		})
	}
}

func TestCLIUsageDocumentsFilterSyntax(t *testing.T) {
	out := &bytes.Buffer{}
	r := &Runner{
		Scanner: &mockScanner{},
		Killer:  &mockKiller{},
		Config:  config.Default(),
		Out:     out,
		Err:     &bytes.Buffer{},
	}

	if code := r.Run(context.Background(), []string{"help"}); code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	usage := out.String()
	for _, token := range []string{":3000", "port:", "pid:", "proc:", "tag:", "cmd:", "addr:", "container:"} {
		if !strings.Contains(usage, token) {
			t.Fatalf("expected filter syntax token %q in usage output:\n%s", token, usage)
		}
	}
}

type mockSafeKillCall struct {
	pid  int32
	opts process.KillOptions
}

type mockSafeKiller struct {
	mockKiller
	safeCalls []mockSafeKillCall
}

func (m *mockSafeKiller) KillWithOptions(_ context.Context, pid int32, opts process.KillOptions) process.KillResult {
	m.safeCalls = append(m.safeCalls, mockSafeKillCall{pid: pid, opts: opts})
	return process.KillResult{PID: pid, KilledCount: 1}
}

func TestCLIRunKill_ForwardsExpectedCreateTimeAndMergesFlags(t *testing.T) {
	t.Run("forwards ExpectedCreateTime to SafeKiller", func(t *testing.T) {
		entries := []ports.PortEntry{
			{Port: 3000, Protocol: ports.ProtoTCP, PID: testutil.SafePID(101), ProcessName: "node.exe", CreateTime: 1700000123456},
		}
		killer := &mockSafeKiller{}
		r := &Runner{
			Scanner: &mockScanner{entries: entries},
			Killer:  killer,
			Config:  config.Default(),
			Out:     &bytes.Buffer{},
			Err:     &bytes.Buffer{},
		}
		if code := r.Run(context.Background(), []string{"kill", "-f", "3000"}); code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		if len(killer.calls) != 0 {
			t.Fatalf("expected KillWithOptions instead of Kill, got %+v", killer.calls)
		}
		if len(killer.safeCalls) != 1 || killer.safeCalls[0].opts.ExpectedCreateTime != 1700000123456 || killer.safeCalls[0].opts.Mode != process.ModeForce {
			t.Fatalf("unexpected safeCalls: %+v", killer.safeCalls)
		}
	})

	t.Run("OR-merges IsSystem and ContainerHost across duplicate PID entries", func(t *testing.T) {
		dupPID := testutil.SafePID(102)
		entries := []ports.PortEntry{
			{Port: 3000, Protocol: ports.ProtoTCP, PID: dupPID, ProcessName: "svc", IsSystem: false, ContainerHost: false, CreateTime: 0},
			{Port: 3000, Protocol: ports.ProtoTCP, PID: dupPID, ProcessName: "svc", IsSystem: true, SystemReason: "OS Core", ContainerHost: true, CreateTime: 1700000999000},
		}
		killer := &mockSafeKiller{}
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: entries},
			Killer:  killer,
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
			In:      strings.NewReader("n\n"),
		}
		if code := r.Run(context.Background(), []string{"kill", "3000"}); code != 0 {
			t.Fatalf("expected exit 0 on cancel, got %d", code)
		}
		if len(killer.safeCalls) != 0 {
			t.Fatalf("expected prompt and cancel after merging IsSystem=true, got safeCalls=%+v", killer.safeCalls)
		}
		if !strings.Contains(out.String(), "is protected (OS Core)") {
			t.Fatalf("expected merged system prompt, got %q", out.String())
		}

		// Also verify ContainerHost-only merge triggers Docker confirmation.
		entries[1].IsSystem = false
		entries[1].SystemReason = ""
		out.Reset()
		r.In = strings.NewReader("n\n")
		if code := r.Run(context.Background(), []string{"kill", "3000"}); code != 0 {
			t.Fatalf("expected exit 0 on cancel, got %d", code)
		}
		if len(killer.safeCalls) != 0 {
			t.Fatalf("expected prompt and cancel after merging ContainerHost=true, got safeCalls=%+v", killer.safeCalls)
		}
		if !strings.Contains(out.String(), "serves Docker containers") {
			t.Fatalf("expected merged container host prompt, got %q", out.String())
		}

		// Confirmed with -y merges CreateTime from second entry.
		r.In = nil
		if code := r.Run(context.Background(), []string{"kill", "-y", "3000"}); code != 0 {
			t.Fatalf("expected exit 0 with -y, got %d", code)
		}
		if len(killer.safeCalls) != 1 || killer.safeCalls[0].opts.ExpectedCreateTime != 1700000999000 {
			t.Fatalf("expected merged CreateTime=1700000999000, got %+v", killer.safeCalls)
		}
	})
}

func TestCLIInvalidPortSanitizesANSIAndBiDiAndWaitClampsInterval(t *testing.T) {
	badPort := "abc\x1b[31m\x1b]0;EvilTitle\x07\u202E"
	for _, args := range [][]string{
		{"kill", badPort},
		{"wait", badPort},
	} {
		t.Run("sanitize_invalid_port_"+args[0], func(t *testing.T) {
			errOut := &bytes.Buffer{}
			r := &Runner{
				Scanner: &mockScanner{},
				Killer:  &mockKiller{},
				Config:  config.Default(),
				Out:     &bytes.Buffer{},
				Err:     errOut,
			}
			if code := r.Run(context.Background(), args); code != 2 {
				t.Fatalf("%v: expected exit 2, got %d", args, code)
			}
			msg := errOut.String()
			if strings.Contains(msg, "\x1b") || strings.Contains(msg, "EvilTitle") || strings.Contains(msg, "\u202E") {
				t.Fatalf("%v: expected ANSI/OSC/BiDi stripped from error, got %q", args, msg)
			}
		})
	}

	t.Run("wait clamps --interval 1ns to >= 1ms", func(t *testing.T) {
		probes := 0
		r := &Runner{
			Scanner: &mockScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     &bytes.Buffer{},
			Err:     &bytes.Buffer{},
			WaitProbe: func(_ context.Context, _ string, _ uint32) (bool, error) {
				probes++
				return false, nil
			},
		}
		code := r.Run(context.Background(), []string{"wait", "--interval", "1ns", "--timeout", "15ms", "-q", "3000"})
		if code != 124 {
			t.Fatalf("expected timeout exit 124, got %d", code)
		}
		// With a 1ms minimum clamp over 15ms timeout, probes cannot spin thousands of times.
		if probes > 20 {
			t.Fatalf("expected --interval 1ns clamped to >= 1ms (<=20 probes in 15ms), got %d", probes)
		}
		_ = time.Millisecond
	})
}
