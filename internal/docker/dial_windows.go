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
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const maxPipeBusyWait = 200 * time.Millisecond

var (
	modKernel32        = windows.NewLazySystemDLL("kernel32.dll")
	procWaitNamedPipeW = modKernel32.NewProc("WaitNamedPipeW")
)

func dialDocker(ctx context.Context) (net.Conn, error) {
	pipePath, err := resolveWindowsPipePath(os.Getenv("DOCKER_HOST"))
	if err != nil {
		return nil, err
	}
	return dialNamedPipe(ctx, pipePath)
}

func dialNamedPipe(ctx context.Context, pipePath string) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	pathPtr, err := windows.UTF16PtrFromString(pipePath)
	if err != nil {
		return nil, fmt.Errorf("invalid docker pipe path %q: %w", pipePath, err)
	}

	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		deadline = time.Now().Add(requestTimeout)
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		handle, err := windows.CreateFile(
			pathPtr,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION,
			0,
		)
		if err == nil {
			return newPipeConn(handle, pipePath)
		}

		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return nil, fmt.Errorf("docker pipe %s not found: %w", pipePath, err)
		}

		if !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return nil, fmt.Errorf("open docker pipe %s: %w", pipePath, err)
		}

		rem := time.Until(deadline)
		if rem < 2*time.Millisecond {
			return nil, fmt.Errorf("docker pipe %s busy: %w", pipePath, context.DeadlineExceeded)
		}

		waitDur := rem
		if waitDur > maxPipeBusyWait {
			waitDur = maxPipeBusyWait
		}
		// WaitNamedPipe treats 0 as NMPWAIT_USE_DEFAULT_WAIT and 1 as NMPWAIT_NOWAIT.
		waitMs := uint32(waitDur / time.Millisecond)
		if waitMs < 2 {
			waitMs = 2
		}

		if waitErr := waitNamedPipe(pathPtr, waitMs); waitErr != nil {
			if errors.Is(waitErr, windows.ERROR_SEM_TIMEOUT) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if !time.Now().Before(deadline) {
					return nil, fmt.Errorf("docker pipe %s busy: %w", pipePath, context.DeadlineExceeded)
				}
				continue
			}
			if errors.Is(waitErr, windows.ERROR_FILE_NOT_FOUND) {
				// WaitNamedPipeW can return ERROR_FILE_NOT_FOUND on existing busy pipes in
				// low-integrity sandboxes (or if the last instance closed concurrently).
				// Retry briefly so CreateFile either connects or confirms absence.
				pause := 10 * time.Millisecond
				if remNow := time.Until(deadline); remNow < pause {
					pause = remNow
				}
				if pause <= 0 {
					return nil, fmt.Errorf("docker pipe %s busy: %w", pipePath, context.DeadlineExceeded)
				}
				timer := time.NewTimer(pause)
				select {
				case <-ctx.Done():
					timer.Stop()
					return nil, ctx.Err()
				case <-timer.C:
				}
				if !time.Now().Before(deadline) {
					return nil, fmt.Errorf("docker pipe %s busy: %w", pipePath, context.DeadlineExceeded)
				}
				continue
			}
			return nil, fmt.Errorf("wait docker pipe %s: %w", pipePath, waitErr)
		}
	}
}

func waitNamedPipe(name *uint16, timeoutMs uint32) error {
	r1, _, e1 := procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(name)), uintptr(timeoutMs))
	if r1 == 0 {
		if e1 != nil && e1 != windows.ERROR_SUCCESS {
			return e1
		}
		return syscall.EINVAL
	}
	return nil
}

type pipeAddr string

func (a pipeAddr) Network() string { return "npipe" }
func (a pipeAddr) String() string  { return string(a) }

// pipeConn wraps a Windows named pipe handle opened with FILE_FLAG_OVERLAPPED
// so reads and writes honor net.Conn deadlines and cancellation via CancelIoEx.
type pipeConn struct {
	addr pipeAddr

	readMu  sync.Mutex
	writeMu sync.Mutex

	stateMu       sync.Mutex
	handle        windows.Handle
	closed        bool
	activeOps     int
	allOpsDone    chan struct{}
	readDeadline  time.Time
	writeDeadline time.Time

	readEvent   windows.Handle
	writeEvent  windows.Handle
	readSignal  windows.Handle
	writeSignal windows.Handle

	// Heap-allocated OVERLAPPED structs stay pinned across goroutine stack growth.
	readOv  *windows.Overlapped
	writeOv *windows.Overlapped
}

func newPipeConn(handle windows.Handle, addr string) (*pipeConn, error) {
	readEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		closeHandles(handle)
		return nil, fmt.Errorf("create read event: %w", err)
	}
	writeEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		closeHandles(handle, readEvent)
		return nil, fmt.Errorf("create write event: %w", err)
	}
	readSignal, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		closeHandles(handle, readEvent, writeEvent)
		return nil, fmt.Errorf("create read signal: %w", err)
	}
	writeSignal, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		closeHandles(handle, readEvent, writeEvent, readSignal)
		return nil, fmt.Errorf("create write signal: %w", err)
	}

	return &pipeConn{
		addr:        pipeAddr(addr),
		handle:      handle,
		allOpsDone:  make(chan struct{}),
		readEvent:   readEvent,
		writeEvent:  writeEvent,
		readSignal:  readSignal,
		writeSignal: writeSignal,
		readOv:      new(windows.Overlapped),
		writeOv:     new(windows.Overlapped),
	}, nil
}

func (c *pipeConn) Read(b []byte) (int, error) {
	return c.execIO(false, b)
}

func (c *pipeConn) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return c.execIO(true, nil)
	}
	total := 0
	for total < len(b) {
		n, err := c.execIO(true, b[total:])
		total += n
		if err != nil {
			return total, err
		}
		if n == 0 {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}

func (c *pipeConn) Close() error {
	c.stateMu.Lock()
	if c.closed {
		c.stateMu.Unlock()
		return nil
	}
	c.closed = true
	h := c.handle
	needWait := c.activeOps > 0
	_ = windows.SetEvent(c.readSignal)
	_ = windows.SetEvent(c.writeSignal)
	c.stateMu.Unlock()

	if h != 0 && h != windows.InvalidHandle {
		_ = windows.CancelIoEx(h, nil)
	}
	if needWait {
		<-c.allOpsDone
	}

	closeHandles(h, c.readEvent, c.writeEvent, c.readSignal, c.writeSignal)
	return nil
}

func (c *pipeConn) LocalAddr() net.Addr  { return c.addr }
func (c *pipeConn) RemoteAddr() net.Addr { return c.addr }

func (c *pipeConn) SetDeadline(t time.Time) error {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	c.readDeadline = t
	c.writeDeadline = t
	_ = windows.SetEvent(c.readSignal)
	_ = windows.SetEvent(c.writeSignal)
	return nil
}

func (c *pipeConn) SetReadDeadline(t time.Time) error {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	c.readDeadline = t
	_ = windows.SetEvent(c.readSignal)
	return nil
}

func (c *pipeConn) SetWriteDeadline(t time.Time) error {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	c.writeDeadline = t
	_ = windows.SetEvent(c.writeSignal)
	return nil
}

func (c *pipeConn) execIO(isWrite bool, buf []byte) (int, error) {
	opMu := &c.readMu
	ioEvent := c.readEvent
	signalEvent := c.readSignal
	ov := c.readOv
	if isWrite {
		opMu = &c.writeMu
		ioEvent = c.writeEvent
		signalEvent = c.writeSignal
		ov = c.writeOv
	}

	opMu.Lock()
	defer opMu.Unlock()

	h, err := c.beginOp()
	if err != nil {
		return 0, err
	}
	defer c.endOp()

	closed, deadline := c.snapshotAndResetSignal(isWrite, signalEvent)
	if closed {
		return 0, net.ErrClosed
	}
	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return 0, os.ErrDeadlineExceeded
	}
	if len(buf) == 0 {
		return 0, nil
	}

	if err := windows.ResetEvent(ioEvent); err != nil {
		return 0, err
	}
	*ov = windows.Overlapped{HEvent: ioEvent}

	var done uint32
	var ioErr error
	if isWrite {
		ioErr = windows.WriteFile(h, buf, nil, ov)
	} else {
		ioErr = windows.ReadFile(h, buf, nil, ov)
	}

	if ioErr == nil || errors.Is(ioErr, windows.ERROR_MORE_DATA) {
		resErr := windows.GetOverlappedResult(h, ov, &done, false)
		runtime.KeepAlive(buf)
		runtime.KeepAlive(ov)
		return c.finishOverlapped(isWrite, done, resErr)
	}
	if !errors.Is(ioErr, windows.ERROR_IO_PENDING) {
		runtime.KeepAlive(buf)
		runtime.KeepAlive(ov)
		return 0, normalizePipeErr(isWrite, ioErr, c.isClosed())
	}

	handles := []windows.Handle{ioEvent, signalEvent}
	for {
		closed, deadline = c.snapshotAndResetSignal(isWrite, signalEvent)
		if closed {
			return c.cancelAndWait(h, ov, buf, isWrite, net.ErrClosed)
		}

		waitMs, expired := timeoutMillis(deadline)
		if expired {
			return c.cancelAndWait(h, ov, buf, isWrite, os.ErrDeadlineExceeded)
		}

		event, waitErr := windows.WaitForMultipleObjects(handles, false, waitMs)
		switch event {
		case windows.WAIT_OBJECT_0:
			resErr := windows.GetOverlappedResult(h, ov, &done, true)
			runtime.KeepAlive(buf)
			runtime.KeepAlive(ov)
			return c.finishOverlapped(isWrite, done, resErr)
		case windows.WAIT_OBJECT_0 + 1:
			// Close or deadline update signaled; re-check deadline and closed state.
			continue
		case uint32(windows.WAIT_TIMEOUT):
			return c.cancelAndWait(h, ov, buf, isWrite, os.ErrDeadlineExceeded)
		default:
			if waitErr == nil {
				waitErr = fmt.Errorf("wait for pipe I/O returned status %d", event)
			}
			return c.cancelAndWait(h, ov, buf, isWrite, waitErr)
		}
	}
}

func (c *pipeConn) beginOp() (windows.Handle, error) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.closed {
		return 0, net.ErrClosed
	}
	c.activeOps++
	return c.handle, nil
}

func (c *pipeConn) endOp() {
	c.stateMu.Lock()
	c.activeOps--
	done := c.closed && c.activeOps == 0
	c.stateMu.Unlock()
	if done {
		close(c.allOpsDone)
	}
}

func (c *pipeConn) isClosed() bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.closed
}

func (c *pipeConn) snapshotAndResetSignal(isWrite bool, signalEvent windows.Handle) (bool, time.Time) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	deadline := c.readDeadline
	if isWrite {
		deadline = c.writeDeadline
	}
	if !c.closed {
		_ = windows.ResetEvent(signalEvent)
	}
	return c.closed, deadline
}

func (c *pipeConn) cancelAndWait(h windows.Handle, ov *windows.Overlapped, buf []byte, isWrite bool, reason error) (int, error) {
	_ = windows.CancelIoEx(h, ov)
	var done uint32
	resErr := windows.GetOverlappedResult(h, ov, &done, true)
	runtime.KeepAlive(buf)
	runtime.KeepAlive(ov)
	if resErr == nil {
		if !isWrite && done == 0 {
			return 0, io.EOF
		}
		return int(done), nil
	}
	if !isWrite && errors.Is(resErr, windows.ERROR_MORE_DATA) && done > 0 {
		return int(done), nil
	}
	if errors.Is(resErr, windows.ERROR_OPERATION_ABORTED) {
		if c.isClosed() {
			return 0, net.ErrClosed
		}
		return 0, reason
	}
	return 0, normalizePipeErr(isWrite, resErr, c.isClosed())
}

func (c *pipeConn) finishOverlapped(isWrite bool, done uint32, resErr error) (int, error) {
	if resErr == nil {
		if !isWrite && done == 0 {
			return 0, io.EOF
		}
		return int(done), nil
	}
	if !isWrite && errors.Is(resErr, windows.ERROR_MORE_DATA) && done > 0 {
		return int(done), nil
	}
	return 0, normalizePipeErr(isWrite, resErr, c.isClosed())
}

func normalizePipeErr(isWrite bool, err error, closed bool) error {
	if closed {
		return net.ErrClosed
	}
	if !isWrite && (errors.Is(err, windows.ERROR_BROKEN_PIPE) ||
		errors.Is(err, windows.ERROR_HANDLE_EOF) ||
		errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED)) {
		return io.EOF
	}
	if isWrite && (errors.Is(err, windows.ERROR_NO_DATA) ||
		errors.Is(err, windows.ERROR_BROKEN_PIPE) ||
		errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED)) {
		return io.ErrClosedPipe
	}
	if errors.Is(err, windows.ERROR_OPERATION_ABORTED) {
		return os.ErrDeadlineExceeded
	}
	return err
}

func timeoutMillis(deadline time.Time) (uint32, bool) {
	if deadline.IsZero() {
		return windows.INFINITE, false
	}
	rem := time.Until(deadline)
	if rem <= 0 {
		return 0, true
	}
	ms := uint64((rem + time.Millisecond - 1) / time.Millisecond)
	if ms >= uint64(windows.INFINITE) {
		return windows.INFINITE - 1, false
	}
	return uint32(ms), false
}

func closeHandles(handles ...windows.Handle) {
	for _, h := range handles {
		if h != 0 && h != windows.InvalidHandle {
			_ = windows.CloseHandle(h)
		}
	}
}
