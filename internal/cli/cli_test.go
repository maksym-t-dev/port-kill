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

	"github.com/maksym-t-dev/port-kill/internal/buildinfo"
	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"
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
	if buildinfo.Version != "0.3.0" {
		t.Fatalf("expected Version 0.3.0, got %q", buildinfo.Version)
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
		if len(lines) == 0 || lines[0] != "portkill v0.3.0" {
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
