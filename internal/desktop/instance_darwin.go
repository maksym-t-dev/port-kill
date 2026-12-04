//go:build darwin

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package desktop

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	instanceLockFileName = "tray.lock"
	instanceSockFileName = "tray.sock"
)

// InstanceLock holds an acquired exclusive flock file descriptor and optional
// Unix domain socket listener for single-instance wakeups on macOS.
type InstanceLock struct {
	file     *os.File
	sockPath string

	mu       sync.Mutex
	listener net.Listener
	released bool
}

func instanceSocketPath(stateDir string) string {
	candidate := filepath.Join(stateDir, instanceSockFileName)
	// macOS sockaddr_un.sun_path is limited to 104 bytes including NUL terminator.
	if len(candidate) < 100 {
		return candidate
	}
	return filepath.Join("/tmp", fmt.Sprintf("portkill-tray-%d.sock", os.Getuid()))
}

func instanceStateDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "portkill")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create portkill cache directory: %w", err)
	}
	return dir, nil
}

// AcquireSingleInstance acquires an exclusive non-blocking flock so only one
// PortKill tray instance runs per user session on macOS.
func AcquireSingleInstance() (lock *InstanceLock, acquired bool, err error) {
	dir, err := instanceStateDir()
	if err != nil {
		return nil, false, err
	}

	lockPath := filepath.Join(dir, instanceLockFileName)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open single-instance lock file: %w", err)
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("flock single-instance lock: %w", err)
	}

	return &InstanceLock{
		file:     f,
		sockPath: instanceSocketPath(dir),
	}, true, nil
}

// ListenForShowRequests binds a local Unix domain socket so subsequent launches
// can ask the running instance to show its popover.
func (l *InstanceLock) ListenForShowRequests(onShow func()) error {
	if l == nil || onShow == nil {
		return nil
	}

	l.mu.Lock()
	if l.released {
		l.mu.Unlock()
		return errors.New("instance lock already released")
	}
	if l.listener != nil {
		l.mu.Unlock()
		return nil
	}
	sockPath := l.sockPath
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		l.mu.Unlock()
		return fmt.Errorf("listen on instance socket: %w", err)
	}
	_ = os.Chmod(sockPath, 0o600)
	l.listener = ln
	l.mu.Unlock()

	go func() {
		buf := make([]byte, 32)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			n, _ := conn.Read(buf)
			_ = conn.Close()
			if strings.TrimSpace(string(buf[:n])) == "show" {
				onShow()
			}
		}
	}()

	return nil
}

// NotifyExistingInstance signals an already-running PortKill tray instance to
// show its popover window.
func NotifyExistingInstance() bool {
	dir, err := instanceStateDir()
	if err != nil {
		return false
	}
	sockPath := instanceSocketPath(dir)
	conn, err := net.DialTimeout("unix", sockPath, 500*time.Millisecond)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	_, err = conn.Write([]byte("show\n"))
	return err == nil
}

// Release closes the listener socket and releases the flock file handle.
func (l *InstanceLock) Release() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.released {
		l.mu.Unlock()
		return
	}
	l.released = true
	ln := l.listener
	l.listener = nil
	sockPath := l.sockPath
	f := l.file
	l.file = nil
	l.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
		if sockPath != "" {
			_ = os.Remove(sockPath)
		}
	}
	if f != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
}
