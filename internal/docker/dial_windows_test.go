//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/ports"
	"golang.org/x/sys/windows"
)

var testPipeSeq atomic.Uint64

func uniqueTestPipe(t *testing.T) (pipePath, dockerHost string) {
	t.Helper()
	name := fmt.Sprintf("portkill-test-%d-%d-%d", os.Getpid(), time.Now().UnixNano(), testPipeSeq.Add(1))
	return `\\.\pipe\` + name, "npipe:////./pipe/" + name
}

type winPipeListener struct {
	pipePath   string
	pathPtr    *uint16
	stopEvent  windows.Handle
	closed     atomic.Bool
	closeOnce  sync.Once
	mu         sync.Mutex
	nextHandle windows.Handle
}

func newWinPipeListener(t *testing.T, pipePath string) *winPipeListener {
	t.Helper()
	pathPtr, err := windows.UTF16PtrFromString(pipePath)
	if err != nil {
		t.Fatalf("UTF16PtrFromString(%q): %v", pipePath, err)
	}
	stopEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatalf("CreateEvent(stopEvent): %v", err)
	}
	l := &winPipeListener{
		pipePath:   pipePath,
		pathPtr:    pathPtr,
		stopEvent:  stopEvent,
		nextHandle: windows.InvalidHandle,
	}
	h, err := l.createInstance()
	if err != nil {
		_ = windows.CloseHandle(stopEvent)
		t.Fatalf("CreateNamedPipe(%s): %v", pipePath, err)
	}
	l.nextHandle = h
	return l
}

func (l *winPipeListener) createInstance() (windows.Handle, error) {
	return windows.CreateNamedPipe(
		l.pathPtr,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		windows.PIPE_UNLIMITED_INSTANCES,
		65536,
		65536,
		0,
		nil,
	)
}

func (l *winPipeListener) Accept() (net.Conn, error) {
	if l.closed.Load() {
		return nil, net.ErrClosed
	}

	l.mu.Lock()
	handle := l.nextHandle
	l.nextHandle = windows.InvalidHandle
	l.mu.Unlock()

	var err error
	if handle == windows.InvalidHandle {
		handle, err = l.createInstance()
		if err != nil {
			return nil, fmt.Errorf("CreateNamedPipe(%s): %w", l.pipePath, err)
		}
	}

	connectEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(handle)
		return nil, fmt.Errorf("CreateEvent(connectEvent): %w", err)
	}
	defer func() {
		_ = windows.CloseHandle(connectEvent)
	}()

	ensureNextInstance := func() {
		if l.closed.Load() {
			return
		}
		if next, nextErr := l.createInstance(); nextErr == nil {
			l.mu.Lock()
			if l.closed.Load() || l.nextHandle != windows.InvalidHandle {
				l.mu.Unlock()
				_ = windows.CloseHandle(next)
				return
			}
			l.nextHandle = next
			l.mu.Unlock()
		}
	}

	ov := &windows.Overlapped{HEvent: connectEvent}
	err = windows.ConnectNamedPipe(handle, ov)
	switch {
	case err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED):
		if l.closed.Load() {
			_ = windows.CloseHandle(handle)
			return nil, net.ErrClosed
		}
		ensureNextInstance()
		return newPipeConn(handle, l.pipePath)

	case errors.Is(err, windows.ERROR_IO_PENDING):
		handles := []windows.Handle{connectEvent, l.stopEvent}
		event, waitErr := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		switch event {
		case windows.WAIT_OBJECT_0:
			var transferred uint32
			resErr := windows.GetOverlappedResult(handle, ov, &transferred, true)
			if resErr != nil && !errors.Is(resErr, windows.ERROR_PIPE_CONNECTED) {
				_ = windows.CloseHandle(handle)
				return nil, fmt.Errorf("GetOverlappedResult(ConnectNamedPipe): %w", resErr)
			}
			if l.closed.Load() {
				_ = windows.CloseHandle(handle)
				return nil, net.ErrClosed
			}
			ensureNextInstance()
			return newPipeConn(handle, l.pipePath)

		case windows.WAIT_OBJECT_0 + 1:
			_ = windows.CancelIoEx(handle, ov)
			var transferred uint32
			_ = windows.GetOverlappedResult(handle, ov, &transferred, true)
			_ = windows.CloseHandle(handle)
			return nil, net.ErrClosed

		default:
			_ = windows.CancelIoEx(handle, ov)
			var transferred uint32
			_ = windows.GetOverlappedResult(handle, ov, &transferred, true)
			_ = windows.CloseHandle(handle)
			if waitErr == nil {
				waitErr = fmt.Errorf("WaitForMultipleObjects returned %d", event)
			}
			return nil, waitErr
		}

	default:
		_ = windows.CloseHandle(handle)
		return nil, fmt.Errorf("ConnectNamedPipe(%s): %w", l.pipePath, err)
	}
}

func (l *winPipeListener) Close() error {
	l.closeOnce.Do(func() {
		l.closed.Store(true)
		_ = windows.SetEvent(l.stopEvent)
		l.mu.Lock()
		h := l.nextHandle
		l.nextHandle = windows.InvalidHandle
		l.mu.Unlock()
		if h != 0 && h != windows.InvalidHandle {
			_ = windows.CloseHandle(h)
		}
	})
	return nil
}

func (l *winPipeListener) Addr() net.Addr {
	return pipeAddr(l.pipePath)
}

func (l *winPipeListener) Destroy() {
	_ = l.Close()
	if l.stopEvent != 0 && l.stopEvent != windows.InvalidHandle {
		_ = windows.CloseHandle(l.stopEvent)
		l.stopEvent = 0
	}
}

func connectPipeOverlapped(handle windows.Handle, stopEvent windows.Handle) error {
	connectEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer func() {
		_ = windows.CloseHandle(connectEvent)
	}()

	ov := &windows.Overlapped{HEvent: connectEvent}
	err = windows.ConnectNamedPipe(handle, ov)
	if err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		return nil
	}
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return err
	}

	handles := []windows.Handle{connectEvent, stopEvent}
	event, waitErr := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
	if event == windows.WAIT_OBJECT_0 {
		var transferred uint32
		resErr := windows.GetOverlappedResult(handle, ov, &transferred, true)
		if resErr == nil || errors.Is(resErr, windows.ERROR_PIPE_CONNECTED) {
			return nil
		}
		return resErr
	}

	_ = windows.CancelIoEx(handle, ov)
	var transferred uint32
	_ = windows.GetOverlappedResult(handle, ov, &transferred, true)
	if event == windows.WAIT_OBJECT_0+1 {
		return net.ErrClosed
	}
	if waitErr != nil {
		return waitErr
	}
	return fmt.Errorf("WaitForMultipleObjects returned %d", event)
}

func TestDialNamedPipe_HTTPExchange(t *testing.T) {
	pipePath, dockerHost := uniqueTestPipe(t)
	ln := newWinPipeListener(t, pipePath)

	var reqCount atomic.Int32
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqCount.Add(1)
			if r.URL.Path != "/containers/json" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"Id":"1234567890abcdef","Names":["/winpipe-api"],"Image":"nginx:alpine","Ports":[{"IP":"127.0.0.1","PublicPort":8088,"Type":"tcp"}]}]`))
		}),
	}

	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		_ = srv.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
		<-serveDone
		ln.Destroy()
	})

	// 1. Direct dialNamedPipe + net.Conn check + HTTP exchange.
	var dialedAddr net.Addr
	httpClient := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				conn, err := dialNamedPipe(ctx, pipePath)
				if err == nil {
					dialedAddr = conn.RemoteAddr()
				}
				return conn, err
			},
			DisableKeepAlives: true,
		},
	}

	resp, err := httpClient.Get(dockerContainersURL)
	if err != nil {
		t.Fatalf("HTTP GET over dialNamedPipe failed: %v", err)
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		t.Fatalf("read HTTP body: %v", readErr)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", resp.StatusCode, string(body))
	}
	if dialedAddr == nil || dialedAddr.Network() != "npipe" || dialedAddr.String() != pipePath {
		t.Fatalf("unexpected dialedAddr = %#v, want npipe %q", dialedAddr, pipePath)
	}

	// 2. Full NewClient() integration via DOCKER_HOST over the real named pipe.
	t.Setenv("DOCKER_HOST", dockerHost)
	client := NewClient()
	got, err := client.LookupPublishedPorts(context.Background())
	if err != nil {
		t.Fatalf("NewClient().LookupPublishedPorts() error = %v", err)
	}
	info, ok := got[ports.ContainerPortKey{Protocol: ports.ProtoTCP, Port: 8088, HostIP: "127.0.0.1"}]
	if !ok {
		t.Fatalf("missing port 8088 in %#v", got)
	}
	if info.ID != "1234567890ab" || info.Name != "winpipe-api" || info.Image != "nginx:alpine" {
		t.Fatalf("unexpected ContainerInfo = %+v", info)
	}
	if reqCount.Load() != 2 {
		t.Fatalf("server request count = %d, want 2", reqCount.Load())
	}
}

func TestDialNamedPipe_PipeBusyRetry(t *testing.T) {
	pipePath, _ := uniqueTestPipe(t)
	pathPtr, err := windows.UTF16PtrFromString(pipePath)
	if err != nil {
		t.Fatalf("UTF16PtrFromString: %v", err)
	}

	// Single-instance pipe guarantees ERROR_PIPE_BUSY while the first client holds it.
	srvHandle, err := windows.CreateNamedPipe(
		pathPtr,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		1,
		4096,
		4096,
		0,
		nil,
	)
	if err != nil {
		t.Fatalf("CreateNamedPipe: %v", err)
	}

	stopEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(srvHandle)
		t.Fatalf("CreateEvent: %v", err)
	}

	blocker, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		0,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION,
		0,
	)
	if err != nil {
		_ = windows.CloseHandle(stopEvent)
		_ = windows.CloseHandle(srvHandle)
		t.Fatalf("CreateFile(blocker): %v", err)
	}

	if err := connectPipeOverlapped(srvHandle, stopEvent); err != nil {
		_ = windows.CloseHandle(blocker)
		_ = windows.CloseHandle(stopEvent)
		_ = windows.CloseHandle(srvHandle)
		t.Fatalf("initial ConnectNamedPipe: %v", err)
	}

	type dialRes struct {
		conn net.Conn
		err  error
	}
	dialCh := make(chan dialRes, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	go func() {
		conn, dialErr := dialNamedPipe(ctx, pipePath)
		dialCh <- dialRes{conn: conn, err: dialErr}
	}()

	// Wait > maxPipeBusyWait (200ms) so WaitNamedPipe hits ERROR_SEM_TIMEOUT at least once
	// and retries instead of failing prematurely.
	time.Sleep(250 * time.Millisecond)

	_ = windows.CloseHandle(blocker)
	blocker = windows.InvalidHandle
	if err := windows.DisconnectNamedPipe(srvHandle); err != nil {
		_ = windows.SetEvent(stopEvent)
		_ = windows.CloseHandle(stopEvent)
		_ = windows.CloseHandle(srvHandle)
		t.Fatalf("DisconnectNamedPipe: %v", err)
	}

	srvErrCh := make(chan error, 1)
	var srvWG sync.WaitGroup
	srvWG.Add(1)
	go func() {
		defer srvWG.Done()
		if err := connectPipeOverlapped(srvHandle, stopEvent); err != nil {
			_ = windows.CloseHandle(srvHandle)
			srvErrCh <- err
			return
		}
		srvConn, err := newPipeConn(srvHandle, pipePath)
		if err != nil {
			srvErrCh <- err
			return
		}
		defer srvConn.Close()

		buf := make([]byte, 16)
		n, err := srvConn.Read(buf)
		if err != nil {
			srvErrCh <- err
			return
		}
		if string(buf[:n]) != "ping" {
			srvErrCh <- fmt.Errorf("server got %q, want ping", string(buf[:n]))
			return
		}
		_, err = srvConn.Write([]byte("pong"))
		srvErrCh <- err
	}()

	t.Cleanup(func() {
		_ = windows.SetEvent(stopEvent)
		if blocker != windows.InvalidHandle {
			_ = windows.CloseHandle(blocker)
		}
		srvWG.Wait()
		_ = windows.CloseHandle(stopEvent)
	})

	res := <-dialCh
	if res.err != nil {
		t.Fatalf("dialNamedPipe retry failed: %v", res.err)
	}
	defer res.conn.Close()

	if _, err := res.conn.Write([]byte("ping")); err != nil {
		t.Fatalf("client Write: %v", err)
	}
	reply := make([]byte, 16)
	n, err := res.conn.Read(reply)
	if err != nil {
		t.Fatalf("client Read: %v", err)
	}
	if string(reply[:n]) != "pong" {
		t.Fatalf("client got %q, want pong", string(reply[:n]))
	}
	if err := <-srvErrCh; err != nil {
		t.Fatalf("server exchange error: %v", err)
	}
}

func TestDialNamedPipe_DeadlineCancellationAndClose(t *testing.T) {
	t.Run("deadline exceeded while pipe stays busy", func(t *testing.T) {
		pipePath, _ := uniqueTestPipe(t)
		pathPtr, err := windows.UTF16PtrFromString(pipePath)
		if err != nil {
			t.Fatalf("UTF16PtrFromString: %v", err)
		}

		srvHandle, err := windows.CreateNamedPipe(
			pathPtr,
			windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED,
			windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
			1,
			4096,
			4096,
			0,
			nil,
		)
		if err != nil {
			t.Fatalf("CreateNamedPipe: %v", err)
		}
		defer windows.CloseHandle(srvHandle)

		blocker, err := windows.CreateFile(
			pathPtr,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION,
			0,
		)
		if err != nil {
			t.Fatalf("CreateFile(blocker): %v", err)
		}
		defer windows.CloseHandle(blocker)

		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()

		start := time.Now()
		conn, dialErr := dialNamedPipe(ctx, pipePath)
		elapsed := time.Since(start)
		if conn != nil {
			_ = conn.Close()
			t.Fatal("expected nil conn when pipe remains busy past deadline")
		}
		if !errors.Is(dialErr, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", dialErr)
		}
		if elapsed > 1500*time.Millisecond {
			t.Fatalf("dialNamedPipe took too long to abort: %v", elapsed)
		}
	})

	t.Run("pre-canceled context aborts immediately", func(t *testing.T) {
		pipePath, _ := uniqueTestPipe(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		conn, err := dialNamedPipe(ctx, pipePath)
		if conn != nil {
			_ = conn.Close()
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})

	t.Run("read deadline and Close unblock pending read", func(t *testing.T) {
		pipePath, _ := uniqueTestPipe(t)
		ln := newWinPipeListener(t, pipePath)

		srvConnCh := make(chan net.Conn, 1)
		srvErrCh := make(chan error, 1)
		go func() {
			c, err := ln.Accept()
			if err != nil {
				srvErrCh <- err
				return
			}
			srvConnCh <- c
		}()

		conn, err := dialNamedPipe(context.Background(), pipePath)
		if err != nil {
			_ = ln.Close()
			ln.Destroy()
			t.Fatalf("dialNamedPipe: %v", err)
		}

		var srvConn net.Conn
		select {
		case srvConn = <-srvConnCh:
		case err := <-srvErrCh:
			_ = conn.Close()
			ln.Destroy()
			t.Fatalf("Accept failed: %v", err)
		}
		t.Cleanup(func() {
			_ = srvConn.Close()
			ln.Destroy()
		})

		// Short read deadline must abort with os.ErrDeadlineExceeded.
		if err := conn.SetReadDeadline(time.Now().Add(30 * time.Millisecond)); err != nil {
			_ = conn.Close()
			t.Fatalf("SetReadDeadline: %v", err)
		}
		buf := make([]byte, 32)
		if _, err := conn.Read(buf); !errors.Is(err, os.ErrDeadlineExceeded) {
			_ = conn.Close()
			t.Fatalf("expected os.ErrDeadlineExceeded, got %v", err)
		}

		// Clear deadline, block in Read, and ensure Close() cancels I/O cleanly.
		if err := conn.SetReadDeadline(time.Time{}); err != nil {
			_ = conn.Close()
			t.Fatalf("clear SetReadDeadline: %v", err)
		}
		readDone := make(chan error, 1)
		go func() {
			_, rErr := conn.Read(buf)
			readDone <- rErr
		}()

		time.Sleep(25 * time.Millisecond)
		if err := conn.Close(); err != nil {
			t.Fatalf("conn.Close() error = %v", err)
		}
		if err := conn.Close(); err != nil {
			t.Fatalf("second conn.Close() error = %v", err)
		}
		if err := conn.SetDeadline(time.Now().Add(time.Second)); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("SetDeadline after Close = %v, want net.ErrClosed", err)
		}

		select {
		case rErr := <-readDone:
			if !errors.Is(rErr, net.ErrClosed) {
				t.Fatalf("blocked Read after Close = %v, want net.ErrClosed", rErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("blocked Read did not unblock after Close()")
		}
	})
}
