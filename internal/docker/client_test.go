// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package docker

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/ports"
)

// pipeListener serves in-memory net.Pipe connections to an http.Server without opening TCP ports.
type pipeListener struct {
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		ch:     make(chan net.Conn, 16),
		closed: make(chan struct{}),
	}
}

func (l *pipeListener) Dial(ctx context.Context) (net.Conn, error) {
	clientConn, serverConn := net.Pipe()
	select {
	case <-l.closed:
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, errors.New("listener closed")
	case <-ctx.Done():
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, ctx.Err()
	case l.ch <- serverConn:
		return clientConn, nil
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	case conn := <-l.ch:
		return conn, nil
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() {
		close(l.closed)
	})
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return pipeTestAddr("in-memory-pipe")
}

type pipeTestAddr string

func (a pipeTestAddr) Network() string { return "pipe" }
func (a pipeTestAddr) String() string  { return string(a) }

func startTestHTTPServer(t *testing.T, handler http.Handler) (*pipeListener, *atomic.Int32) {
	t.Helper()
	ln := newPipeListener()
	srv := &http.Server{Handler: handler}
	go func() {
		_ = srv.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
	})

	var dialCount atomic.Int32
	return ln, &dialCount
}

func TestLookupPublishedPorts_ParsesContainersAndNormalizes(t *testing.T) {
	var seenMethod, seenPath string
	ln, dialCount := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod = r.Method
		seenPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{
				"Id": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
				"Names": ["/api-gateway", "/alias-ignored"],
				"Image": "ghcr.io/example/api:1.2.3",
				"Ports": [
					{"IP": "0.0.0.0", "PrivatePort": 8080, "PublicPort": 8080, "Type": "tcp"},
					{"IP": " :: ", "PrivatePort": 8443, "PublicPort": 8443, "Type": "TCP"},
					{"IP": " 127.0.0.1 ", "PrivatePort": 5353, "PublicPort": 5353, "Type": "udp"},
					{"PrivatePort": 9090, "Type": "tcp"}
				]
			},
			{
				"Id": "shortid9",
				"Names": [],
				"Image": "redis:7-alpine",
				"Ports": [
					{"IP": "", "PrivatePort": 6379, "PublicPort": 6379, "Type": ""}
				]
			},
			{
				"Id": "fedcba9876543210",
				"Names": ["/"],
				"Image": "nginx:latest",
				"Ports": [
					{"IP": "127.0.0.1", "PrivatePort": 80, "PublicPort": 8081, "Type": "tcp"}
				]
			}
		]`))
	}))

	now := time.Unix(1700000000, 0)
	client := NewClientWithDialer(func(ctx context.Context) (net.Conn, error) {
		dialCount.Add(1)
		return ln.Dial(ctx)
	}, func() time.Time { return now })

	got, err := client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("LookupPublishedPorts() error = %v", err)
	}

	if seenMethod != http.MethodGet || seenPath != "/containers/json" {
		t.Fatalf("unexpected request: %s %s", seenMethod, seenPath)
	}
	if dialCount.Load() != 1 {
		t.Fatalf("dialCount = %d, want 1", dialCount.Load())
	}

	want := map[ports.ContainerPortKey]ports.ContainerInfo{
		{Protocol: ports.ProtoTCP, Port: 8080, HostIP: "0.0.0.0"}: {
			ID:    "0123456789ab",
			Name:  "api-gateway",
			Image: "ghcr.io/example/api:1.2.3",
		},
		{Protocol: ports.ProtoTCP, Port: 8443, HostIP: "::"}: {
			ID:    "0123456789ab",
			Name:  "api-gateway",
			Image: "ghcr.io/example/api:1.2.3",
		},
		{Protocol: ports.ProtoUDP, Port: 5353, HostIP: "127.0.0.1"}: {
			ID:    "0123456789ab",
			Name:  "api-gateway",
			Image: "ghcr.io/example/api:1.2.3",
		},
		{Protocol: ports.ProtoTCP, Port: 6379, HostIP: ""}: {
			ID:    "shortid9",
			Name:  "shortid9",
			Image: "redis:7-alpine",
		},
		{Protocol: ports.ProtoTCP, Port: 8081, HostIP: "127.0.0.1"}: {
			ID:    "fedcba987654",
			Name:  "fedcba987654",
			Image: "nginx:latest",
		},
	}

	if len(got) != len(want) {
		t.Fatalf("len(got) = %d, want %d; got = %#v", len(got), len(want), got)
	}
	for k, wantVal := range want {
		gotVal, ok := got[k]
		if !ok {
			t.Errorf("missing key %+v", k)
			continue
		}
		if gotVal != wantVal {
			t.Errorf("key %+v = %+v, want %+v", k, gotVal, wantVal)
		}
	}

	// Mutating the returned map must not affect the cached snapshot.
	delete(got, ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 8080, HostIP: "0.0.0.0"})
	got2, err := client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("second LookupPublishedPorts() error = %v", err)
	}
	if _, ok := got2[ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 8080, HostIP: "0.0.0.0"}]; !ok {
		t.Fatal("cached map was mutated through returned map")
	}
}

func TestLookupPublishedPorts_EmptyResponseIsCached(t *testing.T) {
	ln, dialCount := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	}))

	now := time.Unix(1700000000, 0)
	client := NewClientWithDialer(func(ctx context.Context) (net.Conn, error) {
		dialCount.Add(1)
		return ln.Dial(ctx)
	}, func() time.Time { return now })

	got, err := client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("LookupPublishedPorts() error = %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("expected non-nil empty map, got %#v", got)
	}

	now = now.Add(2 * time.Second)
	got2, err := client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("cached LookupPublishedPorts() error = %v", err)
	}
	if len(got2) != 0 || dialCount.Load() != 1 {
		t.Fatalf("expected cache hit with dialCount=1, got dialCount=%d, len=%d", dialCount.Load(), len(got2))
	}
}

func TestLookupPublishedPorts_HTTPErrorAndInvalidJSON(t *testing.T) {
	t.Run("non-200 status", func(t *testing.T) {
		ln, _ := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "daemon unhealthy", http.StatusInternalServerError)
		}))
		client := NewClientWithDialer(ln.Dial, nil)
		if _, err := client.LookupPublishedPorts(context.Background()); err == nil {
			t.Fatal("expected error for HTTP 500")
		}
	})

	t.Run("invalid JSON", func(t *testing.T) {
		ln, _ := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{not-json`))
		}))
		client := NewClientWithDialer(ln.Dial, nil)
		if _, err := client.LookupPublishedPorts(context.Background()); err == nil {
			t.Fatal("expected error for invalid JSON")
		}
	})

	t.Run("redirect 302 is not followed", func(t *testing.T) {
		var targetHits atomic.Int32
		ln, _ := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/redirected" {
				targetHits.Add(1)
				_, _ = w.Write([]byte(`[]`))
				return
			}
			http.Redirect(w, r, "/redirected", http.StatusFound)
		}))
		client := NewClientWithDialer(ln.Dial, nil)
		_, err := client.LookupPublishedPorts(context.Background())
		if err == nil || !strings.Contains(err.Error(), "302") {
			t.Fatalf("expected HTTP 302 error without following redirect, got %v", err)
		}
		if targetHits.Load() != 0 {
			t.Fatalf("redirect target must not be fetched, hits=%d", targetHits.Load())
		}
	})

	t.Run("non-200 error snippet sanitized of ANSI/OSC/BiDi", func(t *testing.T) {
		ln, _ := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom\x1b[31m\x1b]0;EvilTitle\x07\u202Emsg"))
		}))
		client := NewClientWithDialer(ln.Dial, nil)
		_, err := client.LookupPublishedPorts(context.Background())
		if err == nil {
			t.Fatal("expected error for HTTP 500")
		}
		msg := err.Error()
		if strings.Contains(msg, "\x1b") || strings.Contains(msg, "EvilTitle") || strings.Contains(msg, "\u202E") {
			t.Fatalf("expected ANSI/OSC/BiDi stripped from error snippet, got %q", msg)
		}
		if !strings.Contains(msg, "boommsg") {
			t.Fatalf("expected sanitized snippet text preserved, got %q", msg)
		}
	})

	t.Run("response exceeding 4 MiB rejected", func(t *testing.T) {
		oversized := `[{"Id":"` + strings.Repeat("a", maxResponseBytes+1) + `"}]`
		ln, _ := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(oversized))
		}))
		client := NewClientWithDialer(ln.Dial, nil)
		if _, err := client.LookupPublishedPorts(context.Background()); err == nil {
			t.Fatal("expected response exceeding 4 MiB to be rejected")
		}
	})

	t.Run("empty array with trailing oversized body rejected", func(t *testing.T) {
		oversizedTail := "[]" + strings.Repeat(" ", maxResponseBytes+1)
		ln, _ := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(oversizedTail))
		}))
		client := NewClientWithDialer(ln.Dial, nil)
		if _, err := client.LookupPublishedPorts(context.Background()); err == nil {
			t.Fatal("expected [] with >4 MiB trailing body to be rejected")
		}
	})

	t.Run("unexpected trailing JSON token rejected", func(t *testing.T) {
		ln, _ := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[] {"extra":1}`))
		}))
		client := NewClientWithDialer(ln.Dial, nil)
		if _, err := client.LookupPublishedPorts(context.Background()); err == nil {
			t.Fatal("expected trailing JSON token after [] to be rejected")
		}
	})
}

func TestLookupPublishedPorts_Timeout400ms(t *testing.T) {
	t.Run("hung server response", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)

		client := NewClientWithDialer(func(ctx context.Context) (net.Conn, error) {
			clientConn, serverConn := net.Pipe()
			go func() {
				defer serverConn.Close()
				buf := make([]byte, 512)
				_, _ = serverConn.Read(buf)
				<-release
			}()
			return clientConn, nil
		}, nil)

		start := time.Now()
		_, err := client.LookupPublishedPorts(context.Background())
		elapsed := time.Since(start)

		if err == nil {
			t.Fatal("expected timeout error from hanging server")
		}
		if elapsed < 300*time.Millisecond || elapsed > 1500*time.Millisecond {
			t.Fatalf("elapsed = %v, want ~400ms", elapsed)
		}
	})

	t.Run("hung dialer", func(t *testing.T) {
		client := NewClientWithDialer(func(ctx context.Context) (net.Conn, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}, nil)

		start := time.Now()
		_, err := client.LookupPublishedPorts(context.Background())
		elapsed := time.Since(start)

		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", err)
		}
		if elapsed < 300*time.Millisecond || elapsed > 1500*time.Millisecond {
			t.Fatalf("elapsed = %v, want ~400ms", elapsed)
		}
	})
}

func TestLookupPublishedPorts_CacheTTL4s(t *testing.T) {
	var respPort atomic.Int32
	respPort.Store(8080)

	ln, dialCount := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `[{"Id":"aaaaaaaaaaaa","Names":["/svc"],"Image":"img","Ports":[{"IP":"0.0.0.0","PublicPort":%d,"Type":"tcp"}]}]`, respPort.Load())
	}))

	now := time.Unix(1700000100, 0)
	client := NewClientWithDialer(func(ctx context.Context) (net.Conn, error) {
		dialCount.Add(1)
		return ln.Dial(ctx)
	}, func() time.Time { return now })

	// t = 0s -> miss, dials #1
	got, err := client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("initial call failed: %v", err)
	}
	if dialCount.Load() != 1 {
		t.Fatalf("dialCount = %d, want 1", dialCount.Load())
	}
	if _, ok := got[ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 8080, HostIP: "0.0.0.0"}]; !ok {
		t.Fatalf("expected port 8080 in initial response: %#v", got)
	}

	// Change backend response; cached calls within 4s must still return 8080 without dialing.
	respPort.Store(9090)

	now = now.Add(2 * time.Second)
	got, err = client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("call at +2s failed: %v", err)
	}
	if dialCount.Load() != 1 {
		t.Fatalf("expected cache hit at +2s, dialCount = %d", dialCount.Load())
	}
	if _, ok := got[ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 8080, HostIP: "0.0.0.0"}]; !ok {
		t.Fatalf("expected cached port 8080 at +2s, got %#v", got)
	}

	now = now.Add(1999 * time.Millisecond) // +3.999s
	if _, err := client.LookupPublishedPorts(context.Background()); err != nil {
		t.Fatalf("call at +3.999s failed: %v", err)
	}
	if dialCount.Load() != 1 {
		t.Fatalf("expected cache hit at +3.999s, dialCount = %d", dialCount.Load())
	}

	// t = +4.000s -> TTL expired, dials #2 and returns updated port 9090.
	now = now.Add(1 * time.Millisecond)
	got, err = client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("call at +4s failed: %v", err)
	}
	if dialCount.Load() != 2 {
		t.Fatalf("expected refresh at +4s, dialCount = %d", dialCount.Load())
	}
	if _, ok := got[ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 9090, HostIP: "0.0.0.0"}]; !ok {
		t.Fatalf("expected updated port 9090 at +4s, got %#v", got)
	}
}

func TestLookupPublishedPorts_ExpiredContextPreservesCacheAndBackoff(t *testing.T) {
	ln, dialCount := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":"bbbbbbbbbbbb","Names":["/web"],"Image":"nginx","Ports":[{"IP":"0.0.0.0","PublicPort":80,"Type":"tcp"}]}]`))
	}))

	now := time.Unix(1700000200, 0)
	client := NewClientWithDialer(func(ctx context.Context) (net.Conn, error) {
		dialCount.Add(1)
		return ln.Dial(ctx)
	}, func() time.Time { return now })

	if _, err := client.LookupPublishedPorts(context.Background()); err != nil {
		t.Fatalf("initial call failed: %v", err)
	}
	if dialCount.Load() != 1 {
		t.Fatalf("dialCount = %d, want 1", dialCount.Load())
	}

	// Call while cache is valid using an already-canceled and already-expired context.
	now = now.Add(1 * time.Second)
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.LookupPublishedPorts(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	expiredCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	if _, err := client.LookupPublishedPorts(expiredCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}

	// Normal cache must still be intact and return without dialing.
	now = now.Add(1 * time.Second) // +2s total
	got, err := client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("subsequent valid call failed: %v", err)
	}
	if dialCount.Load() != 1 {
		t.Fatalf("expected normal cache preserved (dialCount=1), got %d", dialCount.Load())
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 cached entry, got %#v", got)
	}

	// After cache TTL expires, calling with an expired ctx must not trigger backoff cooldown.
	now = now.Add(3 * time.Second) // +5s total
	if _, err := client.LookupPublishedPorts(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled after TTL, got %v", err)
	}
	if dialCount.Load() != 1 {
		t.Fatalf("expired ctx should not dial, dialCount = %d", dialCount.Load())
	}

	if _, err := client.LookupPublishedPorts(context.Background()); err != nil {
		t.Fatalf("valid call after expired ctx should succeed without backoff, got %v", err)
	}
	if dialCount.Load() != 2 {
		t.Fatalf("dialCount = %d, want 2", dialCount.Load())
	}
}

func TestLookupPublishedPorts_ExponentialBackoffAndRecovery(t *testing.T) {
	ln, dialCount := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":"cccccccccccc","Names":["/db"],"Image":"postgres:16","Ports":[{"IP":"127.0.0.1","PublicPort":5432,"Type":"tcp"}]}]`))
	}))

	var shouldFail atomic.Bool
	shouldFail.Store(true)
	dialErr := errors.New("daemon unavailable")

	now := time.Unix(1700000300, 0)
	client := NewClientWithDialer(func(ctx context.Context) (net.Conn, error) {
		dialCount.Add(1)
		if shouldFail.Load() {
			return nil, dialErr
		}
		return ln.Dial(ctx)
	}, func() time.Time { return now })

	expectedBackoffs := []time.Duration{
		5 * time.Second,
		15 * time.Second,
		30 * time.Second,
		60 * time.Second,
		60 * time.Second, // capped at 60s
	}

	for step, wait := range expectedBackoffs {
		_, err := client.LookupPublishedPorts(context.Background())
		if !errors.Is(err, dialErr) {
			t.Fatalf("step %d: expected dialErr, got %v", step, err)
		}
		wantDials := int32(step + 1)
		if dialCount.Load() != wantDials {
			t.Fatalf("step %d: dialCount = %d, want %d", step, dialCount.Load(), wantDials)
		}

		// Right before cooldown ends, must immediately return last error with zero dials.
		now = now.Add(wait - time.Millisecond)
		_, err = client.LookupPublishedPorts(context.Background())
		if !errors.Is(err, dialErr) {
			t.Fatalf("step %d cooldown: expected cached dialErr, got %v", step, err)
		}
		if dialCount.Load() != wantDials {
			t.Fatalf("step %d cooldown: dialFn called during cooldown (dialCount=%d, want %d)", step, dialCount.Load(), wantDials)
		}

		// Advance to exact cooldown boundary for next attempt.
		now = now.Add(time.Millisecond)
	}

	// Daemon recovers once cooldown expires.
	shouldFail.Store(false)
	got, err := client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("recovery call failed: %v", err)
	}
	if dialCount.Load() != 6 {
		t.Fatalf("dialCount = %d, want 6", dialCount.Load())
	}
	if _, ok := got[ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 5432, HostIP: "127.0.0.1"}]; !ok {
		t.Fatalf("unexpected recovery result: %#v", got)
	}

	// After cache expires, a new failure must restart backoff from 5s (not 60s).
	now = now.Add(cacheTTL)
	shouldFail.Store(true)
	if _, err := client.LookupPublishedPorts(context.Background()); !errors.Is(err, dialErr) {
		t.Fatalf("expected dialErr after recovery, got %v", err)
	}
	if dialCount.Load() != 7 {
		t.Fatalf("dialCount = %d, want 7", dialCount.Load())
	}

	now = now.Add(4999 * time.Millisecond)
	if _, err := client.LookupPublishedPorts(context.Background()); !errors.Is(err, dialErr) {
		t.Fatalf("expected cooldown error at 4.999s, got %v", err)
	}
	if dialCount.Load() != 7 {
		t.Fatalf("expected zero dial during reset 5s cooldown, dialCount=%d", dialCount.Load())
	}

	now = now.Add(1 * time.Millisecond)
	shouldFail.Store(false)
	if _, err := client.LookupPublishedPorts(context.Background()); err != nil {
		t.Fatalf("expected success after 5s cooldown, got %v", err)
	}
	if dialCount.Load() != 8 {
		t.Fatalf("dialCount = %d, want 8", dialCount.Load())
	}
}

func TestLookupPublishedPorts_ConcurrentAccess(t *testing.T) {
	ln, _ := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":"dddddddddddd","Names":["/worker"],"Image":"busybox","Ports":[{"IP":"0.0.0.0","PublicPort":7000,"Type":"tcp"}]}]`))
	}))

	var mu sync.Mutex
	now := time.Unix(1700000400, 0)
	client := NewClientWithDialer(ln.Dial, func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	})

	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := range 10 {
				if idx%4 == 0 && j%3 == 0 {
					mu.Lock()
					now = now.Add(2 * time.Second)
					mu.Unlock()
				}
				got, err := client.LookupPublishedPorts(context.Background())
				if err != nil {
					t.Errorf("concurrent lookup error: %v", err)
					return
				}
				if len(got) != 1 {
					t.Errorf("expected 1 port, got %d", len(got))
					return
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestResolveDockerHost(t *testing.T) {
	unixCases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "empty default", input: "", want: "/var/run/docker.sock"},
		{name: "whitespace default", input: "   ", want: "/var/run/docker.sock"},
		{name: "standard unix", input: "unix:///var/run/docker.sock", want: "/var/run/docker.sock"},
		{name: "rootless unix", input: "unix:///run/user/1000/docker.sock", want: "/run/user/1000/docker.sock"},
		{name: "single slash unix", input: "unix:/tmp/docker.sock", want: "/tmp/docker.sock"},
		{name: "localhost unix", input: "unix://localhost/tmp/docker.sock", want: "/tmp/docker.sock"},
		{name: "tcp rejected", input: "tcp://127.0.0.1:2375", wantErr: true},
		{name: "ssh rejected", input: "ssh://user@host", wantErr: true},
		{name: "npipe rejected", input: "npipe:////./pipe/docker_engine", wantErr: true},
		{name: "empty unix path", input: "unix://", wantErr: true},
		{name: "root unix path", input: "unix:///", wantErr: true},
		{name: "relative unix path", input: "unix:relative/docker.sock", wantErr: true},
		{name: "dot-dot segment unix", input: "unix:///var/run/../docker.sock", wantErr: true},
		{name: "dot-dot root unix", input: "unix:///..", wantErr: true},
		{name: "encoded dot-dot unix", input: "unix:///var/run/%2e%2e/docker.sock", wantErr: true},
		{name: "null control char unix", input: "unix:///var/run/docker.sock\x00", wantErr: true},
		{name: "del control char unix", input: "unix:///var/run/docker\x7f.sock", wantErr: true},
		{name: "newline control char unix", input: "unix:///var/run/docker.sock\n", wantErr: true},
		{name: "encoded null char unix", input: "unix:///var/run/docker.sock%00", wantErr: true},
		{name: "unexpected unix host", input: "unix://remote/var/run/docker.sock", wantErr: true},
		{name: "missing scheme", input: "/var/run/docker.sock", wantErr: true},
	}

	for _, tc := range unixCases {
		t.Run("unix/"+tc.name, func(t *testing.T) {
			got, err := resolveUnixSocketPath(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("resolveUnixSocketPath(%q) expected error, got %q", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveUnixSocketPath(%q) unexpected error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("resolveUnixSocketPath(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}

	windowsCases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "empty default", input: "", want: `\\.\pipe\docker_engine`},
		{name: "whitespace default", input: "  ", want: `\\.\pipe\docker_engine`},
		{name: "four slashes", input: "npipe:////./pipe/docker_engine", want: `\\.\pipe\docker_engine`},
		{name: "two slashes", input: "npipe://./pipe/docker_engine", want: `\\.\pipe\docker_engine`},
		{name: "three slashes", input: "npipe:///pipe/docker_engine", want: `\\.\pipe\docker_engine`},
		{name: "desktop linux engine", input: "npipe:////./pipe/dockerDesktopLinuxEngine", want: `\\.\pipe\dockerDesktopLinuxEngine`},
		{name: "nested pipe name", input: "npipe:////./pipe/custom/sub", want: `\\.\pipe\custom\sub`},
		{name: "backslashes", input: `npipe://\\.\pipe\docker_engine`, want: `\\.\pipe\docker_engine`},
		{name: "tcp rejected", input: "tcp://127.0.0.1:2375", wantErr: true},
		{name: "ssh rejected", input: "ssh://user@host", wantErr: true},
		{name: "unix rejected", input: "unix:///var/run/docker.sock", wantErr: true},
		{name: "empty npipe", input: "npipe://", wantErr: true},
		{name: "missing pipe name", input: "npipe:////./pipe/", wantErr: true},
		{name: "non-pipe segment", input: "npipe://./share/docker_engine", wantErr: true},
		{name: "remote smb host rejected", input: "npipe:////evil/pipe/docker_engine", wantErr: true},
		{name: "localhost host rejected", input: "npipe://localhost/pipe/docker_engine", wantErr: true},
		{name: "ip host rejected", input: "npipe://127.0.0.1/pipe/docker_engine", wantErr: true},
		{name: "dot-dot root rejected", input: "npipe:////./pipe/..", wantErr: true},
		{name: "dot-dot segment rejected", input: "npipe:////./pipe/foo/../bar", wantErr: true},
		{name: "backslash dot-dot rejected", input: `npipe://\\.\pipe\foo\..\bar`, wantErr: true},
		{name: "dot segment rejected", input: "npipe:////./pipe/.", wantErr: true},
		{name: "empty segment rejected", input: "npipe:////./pipe/foo//bar", wantErr: true},
		{name: "colon rejected", input: "npipe:////./pipe/docker:stream", wantErr: true},
		{name: "question mark rejected", input: "npipe:////./pipe/docker?query=1", wantErr: true},
		{name: "asterisk rejected", input: "npipe:////./pipe/docker*", wantErr: true},
		{name: "percent rejected", input: "npipe:////./pipe/docker%2e%2e", wantErr: true},
		{name: "less than rejected", input: "npipe:////./pipe/docker<bad", wantErr: true},
		{name: "greater than rejected", input: "npipe:////./pipe/docker>bad", wantErr: true},
		{name: "double quote rejected", input: `npipe:////./pipe/docker"bad`, wantErr: true},
		{name: "pipe char rejected", input: "npipe:////./pipe/docker|bad", wantErr: true},
		{name: "null control char rejected", input: "npipe:////./pipe/docker\x00engine", wantErr: true},
		{name: "del control char rejected", input: "npipe:////./pipe/docker\x7fengine", wantErr: true},
		{name: "newline control char rejected", input: "npipe:////./pipe/docker\nengine", wantErr: true},
		{name: "c1 control char rejected", input: "npipe:////./pipe/docker\u0085engine", wantErr: true},
		{name: "bidi control char rejected", input: "npipe:////./pipe/docker\u202Eengine", wantErr: true},
		{name: "invalid utf8 rejected", input: "npipe:////./pipe/docker\xffengine", wantErr: true},
		{name: "missing scheme", input: `\\.\pipe\docker_engine`, wantErr: true},
	}

	for _, tc := range windowsCases {
		t.Run("npipe/"+tc.name, func(t *testing.T) {
			got, err := resolveWindowsPipePath(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("resolveWindowsPipePath(%q) expected error, got %q", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveWindowsPipePath(%q) unexpected error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("resolveWindowsPipePath(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestNewClient_PlatformDialFastFailAndUnixIntegration(t *testing.T) {
	for _, host := range []string{"tcp://127.0.0.1:2375", "ssh://example"} {
		t.Setenv("DOCKER_HOST", host)
		client := NewClient()
		start := time.Now()
		_, err := client.LookupPublishedPorts(context.Background())
		if err == nil {
			t.Fatalf("expected error for unsupported DOCKER_HOST=%s", host)
		}
		if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
			t.Fatalf("unsupported DOCKER_HOST=%s took %v to fail", host, elapsed)
		}
	}

	if runtime.GOOS == "windows" {
		t.Setenv("DOCKER_HOST", fmt.Sprintf("npipe:////./pipe/portkill-nonexistent-test-%d", time.Now().UnixNano()))
		client := NewClient()
		start := time.Now()
		_, err := client.LookupPublishedPorts(context.Background())
		if err == nil {
			t.Fatal("expected error for nonexistent Windows named pipe")
		}
		if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
			t.Fatalf("missing Windows pipe waited unexpectedly (%v): %v", elapsed, err)
		}
		return
	}

	sockPath := newShortUnixSocketPath(t, "", "/tmp")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix socket: %v", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":"eeeeeeeeeeee","Names":["/unix-test"],"Image":"alpine","Ports":[{"IP":"127.0.0.1","PublicPort":8090,"Type":"tcp"}]}]`))
	})}
	go func() {
		_ = srv.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
	})

	t.Setenv("DOCKER_HOST", "unix://"+sockPath)
	client := NewClient()
	got, err := client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("NewClient unix lookup error: %v", err)
	}
	info, ok := got[ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 8090, HostIP: "127.0.0.1"}]
	if !ok || info.Name != "unix-test" {
		t.Fatalf("unexpected unix lookup result: %#v", got)
	}
}

func newShortUnixSocketPath(t *testing.T, primaryBase, fallbackBase string) string {
	t.Helper()

	dir, err := os.MkdirTemp(primaryBase, "pkd-*")
	if err != nil {
		t.Fatalf("create primary unix socket temp dir: %v", err)
	}
	sockPath := filepath.Join(dir, "d.sock")
	if len(sockPath) >= 96 {
		_ = os.RemoveAll(dir)
		dir, err = os.MkdirTemp(fallbackBase, "pkd-*")
		if err != nil {
			t.Fatalf("create fallback unix socket temp dir: %v", err)
		}
		sockPath = filepath.Join(dir, "d.sock")
	}
	if len(sockPath) >= 96 {
		_ = os.RemoveAll(dir)
		t.Fatalf("unix socket path still too long (%d bytes): %s", len(sockPath), sockPath)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(dir)
	})
	return sockPath
}

func TestShortUnixSocketPathFallback(t *testing.T) {
	primaryBase := filepath.Join(t.TempDir(), strings.Repeat("a", 95))
	if err := os.MkdirAll(primaryBase, 0o755); err != nil {
		t.Fatalf("create long primaryBase: %v", err)
	}
	if len(primaryBase) < 100 {
		t.Fatalf("expected primaryBase length >= 100, got %d (%s)", len(primaryBase), primaryBase)
	}

	fallbackBase := "/tmp"
	if runtime.GOOS == "windows" {
		fallbackBase = ""
	}

	sockPath := newShortUnixSocketPath(t, primaryBase, fallbackBase)
	if len(sockPath) >= 96 {
		t.Fatalf("expected fallback sockPath length < 96, got %d (%s)", len(sockPath), sockPath)
	}
	if strings.HasPrefix(sockPath, primaryBase) {
		t.Fatalf("expected fallback away from primaryBase %q, got %q", primaryBase, sockPath)
	}

	entries, err := os.ReadDir(primaryBase)
	if err != nil {
		t.Fatalf("read primaryBase: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected primaryBase to have 0 leftover entries, got %d", len(entries))
	}
}

func TestLookupPublishedPorts_SingleFlight(t *testing.T) {
	t.Run("two concurrent callers share one dial", func(t *testing.T) {
		ln, dialCount := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`[{"Id":"111111111111","Names":["/shared"],"Image":"alpine","Ports":[{"IP":"0.0.0.0","PublicPort":8080,"Type":"tcp"}]}]`))
		}))

		dialStarted := make(chan struct{})
		releaseDial := make(chan struct{})
		var startOnce sync.Once

		client := NewClientWithDialer(func(ctx context.Context) (net.Conn, error) {
			dialCount.Add(1)
			startOnce.Do(func() { close(dialStarted) })
			select {
			case <-releaseDial:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return ln.Dial(ctx)
		}, nil)

		type res struct {
			got map[ports.ContainerPortKey]ports.ContainerInfo
			err error
		}
		ch1 := make(chan res, 1)
		ch2 := make(chan res, 1)

		go func() {
			got, err := client.LookupPublishedPorts(context.Background())
			ch1 <- res{got: got, err: err}
		}()

		<-dialStarted

		go func() {
			got, err := client.LookupPublishedPorts(context.Background())
			ch2 <- res{got: got, err: err}
		}()

		time.Sleep(30 * time.Millisecond)
		close(releaseDial)

		r1 := <-ch1
		r2 := <-ch2
		if r1.err != nil || r2.err != nil {
			t.Fatalf("unexpected errors: r1=%v, r2=%v", r1.err, r2.err)
		}
		if dialCount.Load() != 1 {
			t.Fatalf("dialCount = %d, want 1", dialCount.Load())
		}
		key := ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 8080, HostIP: "0.0.0.0"}
		if r1.got[key].Name != "shared" || r2.got[key].Name != "shared" {
			t.Fatalf("unexpected results: r1=%#v, r2=%#v", r1.got, r2.got)
		}

		// Returned maps must be independent clones.
		delete(r1.got, key)
		if _, ok := r2.got[key]; !ok {
			t.Fatal("mutating first caller map affected second caller map")
		}
	})

	t.Run("canceled follower does not poison leader", func(t *testing.T) {
		ln, dialCount := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`[{"Id":"222222222222","Names":["/leader"],"Image":"nginx","Ports":[{"IP":"127.0.0.1","PublicPort":8081,"Type":"tcp"}]}]`))
		}))

		dialStarted := make(chan struct{})
		releaseDial := make(chan struct{})
		var startOnce sync.Once

		client := NewClientWithDialer(func(ctx context.Context) (net.Conn, error) {
			dialCount.Add(1)
			startOnce.Do(func() { close(dialStarted) })
			select {
			case <-releaseDial:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return ln.Dial(ctx)
		}, nil)

		leaderCh := make(chan error, 1)
		followerCh := make(chan error, 1)

		go func() {
			got, err := client.LookupPublishedPorts(context.Background())
			if err == nil && len(got) != 1 {
				err = fmt.Errorf("expected 1 entry, got %#v", got)
			}
			leaderCh <- err
		}()

		<-dialStarted

		followerCtx, cancelFollower := context.WithCancel(context.Background())
		go func() {
			_, err := client.LookupPublishedPorts(followerCtx)
			followerCh <- err
		}()

		time.Sleep(30 * time.Millisecond)
		cancelFollower()

		select {
		case err := <-followerCh:
			if !errors.Is(err, context.Canceled) {
				close(releaseDial)
				t.Fatalf("follower err = %v, want context.Canceled", err)
			}
		case <-time.After(time.Second):
			close(releaseDial)
			t.Fatal("canceled follower did not unblock promptly")
		}

		close(releaseDial)
		if err := <-leaderCh; err != nil {
			t.Fatalf("leader failed after follower canceled: %v", err)
		}
		if dialCount.Load() != 1 {
			t.Fatalf("dialCount = %d, want 1", dialCount.Load())
		}
	})

	t.Run("canceled leader does not poison follower", func(t *testing.T) {
		ln, dialCount := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`[{"Id":"333333333333","Names":["/follower"],"Image":"redis","Ports":[{"IP":"127.0.0.1","PublicPort":6379,"Type":"tcp"}]}]`))
		}))

		dialStarted := make(chan struct{})
		releaseDial := make(chan struct{})
		var startOnce sync.Once

		client := NewClientWithDialer(func(ctx context.Context) (net.Conn, error) {
			dialCount.Add(1)
			startOnce.Do(func() { close(dialStarted) })
			select {
			case <-releaseDial:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return ln.Dial(ctx)
		}, nil)

		leaderCtx, cancelLeader := context.WithCancel(context.Background())
		leaderCh := make(chan error, 1)
		followerCh := make(chan error, 1)

		go func() {
			_, err := client.LookupPublishedPorts(leaderCtx)
			leaderCh <- err
		}()

		<-dialStarted

		go func() {
			got, err := client.LookupPublishedPorts(context.Background())
			if err == nil {
				info, ok := got[ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 6379, HostIP: "127.0.0.1"}]
				if !ok || info.Name != "follower" {
					err = fmt.Errorf("unexpected follower result: %#v", got)
				}
			}
			followerCh <- err
		}()

		time.Sleep(30 * time.Millisecond)
		cancelLeader()

		select {
		case err := <-leaderCh:
			if !errors.Is(err, context.Canceled) {
				close(releaseDial)
				t.Fatalf("leader err = %v, want context.Canceled", err)
			}
		case <-time.After(time.Second):
			close(releaseDial)
			t.Fatal("canceled leader did not unblock promptly")
		}

		close(releaseDial)
		if err := <-followerCh; err != nil {
			t.Fatalf("follower failed after leader canceled: %v", err)
		}
		if dialCount.Load() != 1 {
			t.Fatalf("dialCount = %d, want 1", dialCount.Load())
		}
	})
}

func TestLookupPublishedPorts_SanitizesContainerMetadata(t *testing.T) {
	ln, _ := startTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{
				"Id": "\u001b[31m0123456789abcdef\u001b[0m0123456789abcdef",
				"Names": ["/\u001b[31mweb-\u202eapp\u001b[0m\u0007"],
				"Image": "\u001b]0;evil\u0007ghcr.io/example/web:\u001b[32mlatest\u001b[0m",
				"Ports": [{"IP": " 127.0.0.1\u001b[0m ", "PublicPort": 8080, "Type": "tcp"}]
			},
			{
				"Id": "\u001b[33mfedcba9876543210\u001b[0m",
				"Names": ["/\u001b[31m\u001b[0m"],
				"Image": "busybox\n\u00001.36",
				"Ports": [{"IP": "0.0.0.0", "PublicPort": 9090, "Type": "tcp"}]
			}
		]`))
	}))

	client := NewClientWithDialer(ln.Dial, nil)
	got, err := client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("LookupPublishedPorts() error = %v", err)
	}

	info1, ok := got[ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 8080, HostIP: "127.0.0.1"}]
	if !ok {
		t.Fatalf("missing sanitized port 8080 entry in %#v", got)
	}
	if info1.ID != "0123456789ab" {
		t.Errorf("info1.ID = %q, want %q", info1.ID, "0123456789ab")
	}
	if info1.Name != "web-app" {
		t.Errorf("info1.Name = %q, want %q", info1.Name, "web-app")
	}
	if info1.Image != "ghcr.io/example/web:latest" {
		t.Errorf("info1.Image = %q, want %q", info1.Image, "ghcr.io/example/web:latest")
	}

	info2, ok := got[ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 9090, HostIP: "0.0.0.0"}]
	if !ok {
		t.Fatalf("missing sanitized port 9090 entry in %#v", got)
	}
	if info2.ID != "fedcba987654" {
		t.Errorf("info2.ID = %q, want %q", info2.ID, "fedcba987654")
	}
	if info2.Name != "fedcba987654" {
		t.Errorf("info2.Name = %q, want fallback %q", info2.Name, "fedcba987654")
	}
	if info2.Image != "busybox 1.36" {
		t.Errorf("info2.Image = %q, want %q", info2.Image, "busybox 1.36")
	}
}
