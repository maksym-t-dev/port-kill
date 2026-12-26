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

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("directory path is not a regular directory")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Getuid()) {
		return errors.New("directory is not owned by current user")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	return nil
}

func instanceSocketPath(stateDir string) string {
	candidate := filepath.Join(stateDir, instanceSockFileName)
	// macOS sockaddr_un.sun_path is limited to 104 bytes including NUL terminator.
	if len(candidate) < 100 {
		return candidate
	}
	fallbackDir := filepath.Join("/tmp", fmt.Sprintf("pk-%d", os.Getuid()))
	if err := ensurePrivateDir(fallbackDir); err != nil {
		return ""
	}
	return filepath.Join(fallbackDir, instanceSockFileName)
}

func instanceStateDir() (string, error) {
	var dir string
	base, err := os.UserCacheDir()
	if err != nil {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("portkill-%d", os.Getuid()))
	} else {
		dir = filepath.Join(base, "portkill")
	}
	if err := ensurePrivateDir(dir); err != nil {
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
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open single-instance lock file: %w", err)
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, false, fmt.Errorf("stat single-instance lock file: %w", err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || st.Uid != uint32(os.Getuid()) {
		_ = f.Close()
		return nil, false, errors.New("single-instance lock file is not a regular file owned by current user")
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("flock single-instance lock: %w", err)
	}

	sockPath := instanceSocketPath(dir)
	if sockPath == "" {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
		return nil, false, errors.New("prepare single-instance socket directory failed")
	}

	return &InstanceLock{
		file:     f,
		sockPath: sockPath,
	}, true, nil
}

func (l *InstanceLock) isReleased() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.released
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
	if sockPath == "" {
		l.mu.Unlock()
		return errors.New("instance socket path is empty")
	}
	if info, err := os.Lstat(sockPath); err == nil {
		st, ok := info.Sys().(*syscall.Stat_t)
		if info.Mode()&os.ModeSocket == 0 || !ok || st.Uid != uint32(os.Getuid()) {
			l.mu.Unlock()
			return errors.New("existing instance socket path is not a socket owned by current user")
		}
		if err := os.Remove(sockPath); err != nil {
			l.mu.Unlock()
			return fmt.Errorf("remove stale instance socket: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		l.mu.Unlock()
		return fmt.Errorf("stat instance socket: %w", err)
	}
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		l.mu.Unlock()
		return fmt.Errorf("listen on instance socket: %w", err)
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(sockPath)
		l.mu.Unlock()
		return fmt.Errorf("chmod instance socket: %w", err)
	}
	l.listener = ln
	l.mu.Unlock()

	trigger := make(chan struct{}, 1)
	go func() {
		for range trigger {
			onShow()
		}
	}()

	go func() {
		defer close(trigger)
		buf := make([]byte, 32)
		for {
			conn, err := ln.Accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) || l.isReleased() {
					return
				}
				time.Sleep(50 * time.Millisecond)
				continue
			}
			_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			n, _ := conn.Read(buf)
			_ = conn.Close()
			if strings.TrimSpace(string(buf[:n])) == "show" {
				select {
				case trigger <- struct{}{}:
				default:
				}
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
	if sockPath == "" {
		return false
	}
	info, err := os.Lstat(sockPath)
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if info.Mode()&os.ModeSocket == 0 || !ok || st.Uid != uint32(os.Getuid()) {
		return false
	}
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
