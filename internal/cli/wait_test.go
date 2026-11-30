package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
)

type panicOnScanScanner struct {
	calls int
}

func (s *panicOnScanScanner) Scan(_ context.Context, _ ports.ScanOptions) ([]ports.PortEntry, error) {
	s.calls++
	return nil, errors.New("Scanner.Scan must not be called by portkill wait")
}

func TestCLIWaitUpAndDefault(t *testing.T) {
	t.Run("default waits for up and succeeds immediately", func(t *testing.T) {
		var calls atomic.Int32
		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		scanner := &panicOnScanScanner{}

		r := &Runner{
			Scanner: scanner,
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     errOut,
			WaitProbe: func(_ context.Context, host string, port uint32) (bool, error) {
				calls.Add(1)
				if host != "" || port != 3000 {
					t.Fatalf("unexpected probe target host=%q port=%d", host, port)
				}
				return true, nil
			},
		}

		code := r.Run(context.Background(), []string{"wait", "3000"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stderr: %s)", code, errOut.String())
		}
		if calls.Load() != 1 {
			t.Fatalf("expected immediate check to call probe once, got %d", calls.Load())
		}
		if scanner.calls != 0 {
			t.Fatalf("expected Scanner.Scan not to be called, got %d", scanner.calls)
		}
		if !strings.Contains(out.String(), ":3000 is up") {
			t.Fatalf("unexpected stdout: %q", out.String())
		}
	})

	t.Run("explicit --up succeeds after retries", func(t *testing.T) {
		var calls atomic.Int32
		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}

		r := &Runner{
			Scanner: &panicOnScanScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     errOut,
			WaitProbe: func(_ context.Context, host string, port uint32) (bool, error) {
				n := calls.Add(1)
				if host != "127.0.0.1" || port != 8080 {
					t.Fatalf("unexpected probe target host=%q port=%d", host, port)
				}
				return n >= 3, nil
			},
		}

		code := r.Run(context.Background(), []string{"wait", "--up", "--host", "127.0.0.1", "-p", ":8080", "-t", "1s", "-i", "5ms"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stderr: %s)", code, errOut.String())
		}
		if calls.Load() != 3 {
			t.Fatalf("expected 3 probe attempts, got %d", calls.Load())
		}
		if !strings.Contains(out.String(), "127.0.0.1:8080 is up") {
			t.Fatalf("unexpected stdout: %q", out.String())
		}
	})
}

func TestCLIWaitDown(t *testing.T) {
	t.Run("waits until port goes down", func(t *testing.T) {
		var calls atomic.Int32
		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}

		r := &Runner{
			Scanner: &panicOnScanScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     errOut,
			WaitProbe: func(_ context.Context, _ string, _ uint32) (bool, error) {
				n := calls.Add(1)
				return n < 3, nil
			},
		}

		code := r.Run(context.Background(), []string{"wait", "--down", "-i", "5ms", "-t", "1s", "3000"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stderr: %s)", code, errOut.String())
		}
		if calls.Load() != 3 {
			t.Fatalf("expected 3 probe attempts, got %d", calls.Load())
		}
		if !strings.Contains(out.String(), ":3000 is down") {
			t.Fatalf("unexpected stdout: %q", out.String())
		}
	})

	t.Run("connection refused error treated as down", func(t *testing.T) {
		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		r := &Runner{
			Scanner: &panicOnScanScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     errOut,
			WaitProbe: func(_ context.Context, _ string, _ uint32) (bool, error) {
				return false, syscall.ECONNREFUSED
			},
		}

		code := r.Run(context.Background(), []string{"wait", "--down", "3000"})
		if code != 0 {
			t.Fatalf("expected exit 0 when probe returns connection refused for --down, got %d (stderr: %s)", code, errOut.String())
		}
	})
}

func TestCLIWaitTimeout(t *testing.T) {
	t.Run("up timeout returns 124 with stderr message", func(t *testing.T) {
		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		r := &Runner{
			Scanner: &panicOnScanScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     errOut,
			WaitProbe: func(_ context.Context, _ string, _ uint32) (bool, error) {
				return false, nil
			},
		}

		code := r.Run(context.Background(), []string{"wait", "3000", "--timeout", "40ms", "--interval", "10ms"})
		if code != 124 {
			t.Fatalf("expected exit 124, got %d", code)
		}
		if out.Len() != 0 {
			t.Fatalf("expected empty stdout on timeout, got %q", out.String())
		}
		if !strings.Contains(errOut.String(), "Timed out") {
			t.Fatalf("expected timeout message on stderr, got %q", errOut.String())
		}
	})

	t.Run("quiet timeout suppresses stderr", func(t *testing.T) {
		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		r := &Runner{
			Scanner: &panicOnScanScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     errOut,
			WaitProbe: func(_ context.Context, _ string, _ uint32) (bool, error) {
				return true, nil
			},
		}

		code := r.Run(context.Background(), []string{"wait", "3000", "--down", "-q", "--timeout", "30ms", "--interval", "10ms"})
		if code != 124 {
			t.Fatalf("expected exit 124, got %d", code)
		}
		if out.Len() != 0 || errOut.Len() != 0 {
			t.Fatalf("expected silent output with -q, got stdout=%q stderr=%q", out.String(), errOut.String())
		}
	})
}

func TestCLIWaitValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "up and down together", args: []string{"wait", "--up", "--down", "3000"}},
		{name: "zero timeout", args: []string{"wait", "--timeout", "0", "3000"}},
		{name: "negative timeout", args: []string{"wait", "-t", "-1s", "3000"}},
		{name: "zero interval", args: []string{"wait", "--interval", "0", "3000"}},
		{name: "negative interval", args: []string{"wait", "3000", "--interval", "-1s"}},
		{name: "missing port", args: []string{"wait"}},
		{name: "non-numeric port", args: []string{"wait", "abc"}},
		{name: "zero port", args: []string{"wait", "0"}},
		{name: "out-of-range port", args: []string{"wait", "65536"}},
		{name: "both -p and positional port", args: []string{"wait", "-p", "3000", "3000"}},
		{name: "multiple positional ports", args: []string{"wait", "3000", "8080"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			errOut := &bytes.Buffer{}
			probeCalled := false
			scanner := &panicOnScanScanner{}

			r := &Runner{
				Scanner: scanner,
				Killer:  &mockKiller{},
				Config:  config.Default(),
				Out:     &bytes.Buffer{},
				Err:     errOut,
				WaitProbe: func(_ context.Context, _ string, _ uint32) (bool, error) {
					probeCalled = true
					return true, nil
				},
			}

			code := r.Run(context.Background(), tc.args)
			if code != 2 {
				t.Fatalf("args %v: expected exit 2, got %d (stderr: %s)", tc.args, code, errOut.String())
			}
			if errOut.Len() == 0 {
				t.Fatalf("args %v: expected error message in stderr", tc.args)
			}
			if probeCalled {
				t.Fatalf("args %v: probe should not be called on validation error", tc.args)
			}
			if scanner.calls != 0 {
				t.Fatalf("args %v: scanner should not be called", tc.args)
			}
		})
	}
}

func TestCLIWaitFlagsAfterPositional(t *testing.T) {
	var calls atomic.Int32
	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}

	r := &Runner{
		Scanner: &panicOnScanScanner{},
		Killer:  &mockKiller{},
		Config:  config.Default(),
		Out:     out,
		Err:     errOut,
		WaitProbe: func(_ context.Context, host string, port uint32) (bool, error) {
			if host != "" || port != 3000 {
				t.Fatalf("unexpected target host=%q port=%d", host, port)
			}
			n := calls.Add(1)
			return n < 2, nil
		},
	}

	code := r.Run(context.Background(), []string{"wait", "3000", "--down", "--timeout", "1s", "--interval", "50ms"})
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr: %s)", code, errOut.String())
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 probe attempts, got %d", calls.Load())
	}
}

func TestCLIWaitDoesNotCallScanner(t *testing.T) {
	scanner := &panicOnScanScanner{}
	r := &Runner{
		Scanner: scanner,
		Killer:  &mockKiller{},
		Config:  config.Default(),
		Out:     &bytes.Buffer{},
		Err:     &bytes.Buffer{},
		WaitProbe: func(_ context.Context, _ string, _ uint32) (bool, error) {
			return false, nil
		},
	}

	_ = r.Run(context.Background(), []string{"wait", "3000", "--timeout", "20ms", "--interval", "5ms"})
	if scanner.calls != 0 {
		t.Fatalf("expected Scanner.Scan calls == 0, got %d", scanner.calls)
	}
}

func TestCLIWaitContextCanceledAndFatalError(t *testing.T) {
	t.Run("parent context canceled returns 1", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var calls atomic.Int32
		r := &Runner{
			Scanner: &panicOnScanScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     &bytes.Buffer{},
			Err:     &bytes.Buffer{},
			WaitProbe: func(_ context.Context, _ string, _ uint32) (bool, error) {
				if calls.Add(1) == 1 {
					cancel()
				}
				return false, nil
			},
		}

		code := r.Run(ctx, []string{"wait", "3000", "--timeout", "1s", "--interval", "20ms"})
		if code != 1 {
			t.Fatalf("expected exit 1 on canceled context, got %d", code)
		}
	})

	t.Run("fatal probe error returns 1", func(t *testing.T) {
		errOut := &bytes.Buffer{}
		r := &Runner{
			Scanner: &panicOnScanScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     &bytes.Buffer{},
			Err:     errOut,
			WaitProbe: func(_ context.Context, _ string, _ uint32) (bool, error) {
				return false, errors.New("no such host")
			},
		}

		code := r.Run(context.Background(), []string{"wait", "--host", "bad.invalid", "3000"})
		if code != 1 {
			t.Fatalf("expected exit 1 on fatal probe error, got %d", code)
		}
		if !strings.Contains(errOut.String(), "no such host") {
			t.Fatalf("expected fatal error in stderr, got %q", errOut.String())
		}
	})

	t.Run("non-fatal probe timeout error continues polling", func(t *testing.T) {
		var calls atomic.Int32
		r := &Runner{
			Scanner: &panicOnScanScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     &bytes.Buffer{},
			Err:     &bytes.Buffer{},
			WaitProbe: func(_ context.Context, _ string, _ uint32) (bool, error) {
				if calls.Add(1) < 3 {
					return false, context.DeadlineExceeded
				}
				return true, nil
			},
		}

		code := r.Run(context.Background(), []string{"wait", "3000", "--timeout", "1s", "--interval", "5ms"})
		if code != 0 {
			t.Fatalf("expected exit 0 after transient probe timeouts, got %d", code)
		}
		if calls.Load() != 3 {
			t.Fatalf("expected 3 attempts, got %d", calls.Load())
		}
	})
}

func TestCLIWaitIntegrationRealTCPSocket(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to bind test listener: %v", err)
	}
	port := uint32(ln.Addr().(*net.TCPAddr).Port)
	portStr := strconv.FormatUint(uint64(port), 10)

	// Drain accepted connections cleanly while the listener is open.
	doneAccept := make(chan struct{})
	go func() {
		defer close(doneAccept)
		for {
			c, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			_ = c.Close()
		}
	}()

	t.Run("wait up with default host on live socket", func(t *testing.T) {
		scanner := &panicOnScanScanner{}
		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		r := &Runner{
			Scanner: scanner,
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     errOut,
		}

		code := r.Run(context.Background(), []string{"wait", portStr, "--timeout", "2s", "--interval", "20ms"})
		if code != 0 {
			t.Fatalf("expected exit 0 on live socket, got %d (stderr: %s)", code, errOut.String())
		}
		if scanner.calls != 0 {
			t.Fatalf("expected Scanner.Scan not to be called, got %d", scanner.calls)
		}
	})

	t.Run("wait down succeeds after listener closes", func(t *testing.T) {
		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		r := &Runner{
			Scanner: &panicOnScanScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     out,
			Err:     errOut,
		}

		closeErrCh := make(chan error, 1)
		go func() {
			time.Sleep(40 * time.Millisecond)
			closeErrCh <- ln.Close()
		}()

		code := r.Run(context.Background(), []string{
			"wait", portStr, "--down", "--host", "127.0.0.1", "--timeout", "3s", "--interval", "20ms",
		})
		if closeErr := <-closeErrCh; closeErr != nil {
			t.Fatalf("close listener: %v", closeErr)
		}
		<-doneAccept

		if code != 0 {
			t.Fatalf("expected exit 0 after listener closed, got %d (stderr: %s)", code, errOut.String())
		}
	})

	t.Run("wait up times out after listener is closed", func(t *testing.T) {
		errOut := &bytes.Buffer{}
		r := &Runner{
			Scanner: &panicOnScanScanner{},
			Killer:  &mockKiller{},
			Config:  config.Default(),
			Out:     &bytes.Buffer{},
			Err:     errOut,
		}

		code := r.Run(context.Background(), []string{
			"wait", portStr, "--host", "127.0.0.1", "--timeout", "120ms", "--interval", "20ms",
		})
		if code != 124 {
			t.Fatalf("expected exit 124 on closed port, got %d (stderr: %s)", code, errOut.String())
		}
	})
}

func TestCLIContainerHostProtection(t *testing.T) {
	dockerEntry := []ports.PortEntry{
		{
			Port:          8080,
			Protocol:      ports.ProtoTCP,
			LocalAddr:     "0.0.0.0",
			PID:           2020,
			ProcessName:   "com.docker.backend.exe",
			ContainerHost: true,
		},
	}

	t.Run("prompts and cancels on n", func(t *testing.T) {
		killer := &mockKiller{}
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: dockerEntry},
			Killer:  killer,
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
			In:      strings.NewReader("n\n"),
		}

		code := r.Run(context.Background(), []string{"8080"})
		if code != 0 {
			t.Fatalf("expected exit 0 on cancel, got %d", code)
		}
		if len(killer.calls) != 0 {
			t.Fatalf("expected 0 kill calls when user declined, got %+v", killer.calls)
		}
		wantWarn := fmt.Sprintf(
			"⚠ %s (PID %d on :%d) serves Docker containers (killing stops all containers). Kill anyway? [y/N]: ",
			"com.docker.backend.exe", 2020, 8080,
		)
		if !strings.Contains(out.String(), wantWarn) {
			t.Fatalf("expected Docker container warning %q in stdout, got %q", wantWarn, out.String())
		}
		if !strings.Contains(out.String(), "Cancelled.") {
			t.Fatalf("expected Cancelled. in stdout, got %q", out.String())
		}
	})

	t.Run("kills after y confirmation", func(t *testing.T) {
		killer := &mockKiller{}
		out := &bytes.Buffer{}
		errOut := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: dockerEntry},
			Killer:  killer,
			Config:  config.Default(),
			Out:     out,
			Err:     errOut,
			In:      strings.NewReader("y\n"),
		}

		code := r.Run(context.Background(), []string{"kill", "8080"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stderr: %s)", code, errOut.String())
		}
		if len(killer.calls) != 1 || killer.calls[0].pid != 2020 {
			t.Fatalf("expected 1 kill call for PID 2020, got %+v", killer.calls)
		}
	})

	t.Run("skips confirmation with -y", func(t *testing.T) {
		killer := &mockKiller{}
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: dockerEntry},
			Killer:  killer,
			Config:  config.Default(),
			Out:     out,
			Err:     &bytes.Buffer{},
			In:      strings.NewReader("n\n"),
		}

		code := r.Run(context.Background(), []string{"8080", "-y"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		if len(killer.calls) != 1 || killer.calls[0].pid != 2020 {
			t.Fatalf("expected 1 kill call with -y, got %+v", killer.calls)
		}
		if strings.Contains(out.String(), "serves Docker containers") {
			t.Fatalf("expected no confirmation prompt with -y, got %q", out.String())
		}
	})

	t.Run("skips confirmation when ConfirmOnSystem is false", func(t *testing.T) {
		cfg := config.Default()
		cfg.ConfirmOnSystem = false
		killer := &mockKiller{}
		out := &bytes.Buffer{}
		r := &Runner{
			Scanner: &mockScanner{entries: dockerEntry},
			Killer:  killer,
			Config:  cfg,
			Out:     out,
			Err:     &bytes.Buffer{},
		}

		code := r.Run(context.Background(), []string{"8080"})
		if code != 0 {
			t.Fatalf("expected exit 0, got %d", code)
		}
		if len(killer.calls) != 1 {
			t.Fatalf("expected 1 kill call when ConfirmOnSystem=false, got %+v", killer.calls)
		}
	})

	t.Run("system flag takes precedence in prompt wording", func(t *testing.T) {
		entries := []ports.PortEntry{
			{
				Port:          2375,
				PID:           999,
				ProcessName:   "dockerd",
				IsSystem:      true,
				SystemReason:  "Protected daemon",
				ContainerHost: true,
			},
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

		code := r.Run(context.Background(), []string{"2375"})
		if code != 0 || len(killer.calls) != 0 {
			t.Fatalf("expected cancel with 0 kills, code=%d calls=%+v", code, killer.calls)
		}
		if !strings.Contains(out.String(), "is protected (Protected daemon)") {
			t.Fatalf("expected system protected prompt, got %q", out.String())
		}
	})
}

func TestCLIUsageIncludesWaitAndTUIKeys(t *testing.T) {
	out := &bytes.Buffer{}
	r := &Runner{
		Scanner: &mockScanner{},
		Killer:  &mockKiller{},
		Config:  config.Default(),
		Out:     out,
		Err:     &bytes.Buffer{},
	}

	code := r.Run(context.Background(), []string{"help"})
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	usage := out.String()
	for _, want := range []string{
		"portkill wait [flags] <port>",
		"  o ",
		"  O ",
		"  y ",
		"  Y ",
	} {
		if !strings.Contains(usage, want) {
			t.Fatalf("expected %q in usage output:\n%s", want, usage)
		}
	}
}
