// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/sanitize"
)

const (
	defaultUnixSocketPath  = "/var/run/docker.sock"
	defaultWindowsPipePath = `\\.\pipe\docker_engine`

	dockerContainersURL = "http://docker/containers/json"
	requestTimeout      = 400 * time.Millisecond
	cacheTTL            = 4 * time.Second
	maxResponseBytes    = 4 << 20 // 4 MiB safety bound for /containers/json
	maxContainers       = 2048
	maxPortMappings     = 8192
	maxFieldRunes       = 256
)

var backoffSchedule = []time.Duration{
	5 * time.Second,
	15 * time.Second,
	30 * time.Second,
	60 * time.Second,
}

var _ ports.ContainerEnricher = (*Client)(nil)

type inFlight struct {
	done       chan struct{}
	containers map[ports.ContainerPortKey]ports.ContainerInfo
	err        error
}

// Client queries a local Docker Engine daemon over its Unix socket or Windows named pipe
// to resolve published container host ports.
type Client struct {
	httpClient *http.Client
	now        func() time.Time

	mu             sync.Mutex
	cache          map[ports.ContainerPortKey]ports.ContainerInfo
	cacheExpiresAt time.Time
	failureCount   int
	cooldownUntil  time.Time
	lastErr        error
	flight         *inFlight
}

// NewClient creates a Docker enricher client configured with the platform default socket/pipe dialer.
func NewClient() *Client {
	return NewClientWithDialer(dialDocker, time.Now)
}

// NewClientWithDialer creates a Docker enricher client using custom dial and clock functions.
// It is primarily intended for deterministic testing.
func NewClientWithDialer(dialFn func(context.Context) (net.Conn, error), nowFn func() time.Time) *Client {
	if nowFn == nil {
		nowFn = time.Now
	}

	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if dialFn == nil {
				return nil, errors.New("docker dialer is not configured")
			}
			conn, err := dialFn(ctx)
			if err != nil {
				return nil, err
			}
			// Propagate the request deadline directly to the connection so hung pipes abort promptly.
			if deadline, ok := ctx.Deadline(); ok {
				_ = conn.SetDeadline(deadline)
			}
			return conn, nil
		},
		DisableKeepAlives: true,
	}

	return &Client{
		httpClient: &http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now: nowFn,
	}
}

// LookupPublishedPorts returns a map of published host port bindings to container metadata.
// Successful lookups are cached for 4s; failures trigger exponential backoff up to 60s.
func (c *Client) LookupPublishedPorts(ctx context.Context) (map[ports.ContainerPortKey]ports.ContainerInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	c.mu.Lock()
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return nil, err
	}

	now := c.now()
	if c.cache != nil && now.Before(c.cacheExpiresAt) {
		cached := cloneContainerMap(c.cache)
		c.mu.Unlock()
		return cached, nil
	}

	if c.lastErr != nil && now.Before(c.cooldownUntil) {
		err := c.lastErr
		c.mu.Unlock()
		return nil, err
	}

	call := c.flight
	if call == nil {
		call = &inFlight{done: make(chan struct{})}
		c.flight = call
		go c.runSingleFlight(call)
	}
	c.mu.Unlock()

	select {
	case <-call.done:
		if call.err != nil {
			return nil, call.err
		}
		return cloneContainerMap(call.containers), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Client) runSingleFlight(call *inFlight) {
	reqCtx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	var (
		result map[ports.ContainerPortKey]ports.ContainerInfo
		err    error
	)
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("docker lookup panic: %s", sanitize.Text(fmt.Sprintf("%v", r)))
		}

		c.mu.Lock()
		if err != nil {
			c.failureCount++
			c.lastErr = err
			c.cooldownUntil = c.now().Add(backoffDuration(c.failureCount))
		} else {
			c.cache = result
			c.cacheExpiresAt = c.now().Add(cacheTTL)
			c.failureCount = 0
			c.cooldownUntil = time.Time{}
			c.lastErr = nil
		}
		call.containers = result
		call.err = err
		if c.flight == call {
			c.flight = nil
		}
		close(call.done)
		c.mu.Unlock()
	}()

	result, err = c.fetchPublishedPorts(reqCtx)
}

func (c *Client) fetchPublishedPorts(ctx context.Context) (map[ports.ContainerPortKey]ports.ContainerInfo, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, requestTimeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dockerContainersURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(sanitize.Text(string(snippet)))
		if msg != "" {
			return nil, fmt.Errorf("docker API returned status %d: %s", resp.StatusCode, msg)
		}
		return nil, fmt.Errorf("docker API returned status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read docker containers: %w", err)
	}
	if len(data) > maxResponseBytes {
		return nil, fmt.Errorf("docker containers response exceeds %d byte limit", maxResponseBytes)
	}

	var containers []apiContainer
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&containers); err != nil {
		return nil, fmt.Errorf("decode docker containers: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("decode docker containers: unexpected trailing data")
	}

	return buildContainerPortMap(containers), nil
}

type apiContainer struct {
	ID    string             `json:"Id"`
	Names []string           `json:"Names"`
	Image string             `json:"Image"`
	Ports []apiContainerPort `json:"Ports"`
}

type apiContainerPort struct {
	IP         string `json:"IP"`
	PublicPort uint16 `json:"PublicPort"`
	Type       string `json:"Type"`
}

func buildContainerPortMap(containers []apiContainer) map[ports.ContainerPortKey]ports.ContainerInfo {
	out := make(map[ports.ContainerPortKey]ports.ContainerInfo)
	if len(containers) > maxContainers {
		containers = containers[:maxContainers]
	}
	mappings := 0
	for _, ctr := range containers {
		if mappings >= maxPortMappings {
			break
		}
		shortID := sanitize.Text(shortenContainerID(sanitize.Text(ctr.ID)))
		name := truncateRunes(sanitize.Text(normalizeContainerName(ctr.Names, shortID)), maxFieldRunes)
		info := ports.ContainerInfo{
			ID:    shortID,
			Name:  name,
			Image: truncateRunes(sanitize.Text(ctr.Image), maxFieldRunes),
		}
		for _, p := range ctr.Ports {
			if mappings >= maxPortMappings {
				break
			}
			if p.PublicPort == 0 {
				continue
			}
			key := ports.ContainerPortKey{
				Protocol: normalizeProtocol(p.Type),
				Port:     uint32(p.PublicPort),
				HostIP:   truncateRunes(strings.TrimSpace(sanitize.Text(p.IP)), maxFieldRunes),
			}
			out[key] = info
			mappings++
		}
	}
	return out
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i]
		}
		n++
	}
	return s
}

func shortenContainerID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func normalizeContainerName(names []string, fallbackID string) string {
	if len(names) > 0 {
		name := strings.TrimPrefix(strings.TrimSpace(sanitize.Text(names[0])), "/")
		if name != "" {
			return name
		}
	}
	return fallbackID
}

func normalizeProtocol(raw string) ports.Protocol {
	if strings.EqualFold(strings.TrimSpace(raw), "udp") {
		return ports.ProtoUDP
	}
	return ports.ProtoTCP
}

func backoffDuration(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	idx := failures - 1
	if idx >= len(backoffSchedule) {
		idx = len(backoffSchedule) - 1
	}
	return backoffSchedule[idx]
}

func cloneContainerMap(src map[ports.ContainerPortKey]ports.ContainerInfo) map[ports.ContainerPortKey]ports.ContainerInfo {
	if src == nil {
		return nil
	}
	dst := make(map[ports.ContainerPortKey]ports.ContainerInfo, len(src))
	maps.Copy(dst, src)
	return dst
}

func containsControlChar(s string) bool {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			return true
		}
		i += size
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return true
		}
		if (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || r == 0x200E || r == 0x200F || r == 0x061C {
			return true
		}
	}
	return false
}

func hasDotDotSegment(s string) bool {
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func resolveUnixSocketPath(dockerHost string) (string, error) {
	if containsControlChar(dockerHost) {
		return "", fmt.Errorf("invalid DOCKER_HOST %q: contains control characters", dockerHost)
	}
	raw := strings.TrimSpace(dockerHost)
	if raw == "" {
		return defaultUnixSocketPath, nil
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid DOCKER_HOST %q: %w", dockerHost, err)
	}
	if !strings.EqualFold(u.Scheme, "unix") {
		if u.Scheme == "" {
			return "", fmt.Errorf("invalid DOCKER_HOST %q: expected unix:// scheme", dockerHost)
		}
		return "", fmt.Errorf("unsupported DOCKER_HOST scheme %q on unix", u.Scheme)
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", fmt.Errorf("invalid unix DOCKER_HOST %q: unexpected host %q", dockerHost, u.Host)
	}
	if containsControlChar(u.Path) {
		return "", fmt.Errorf("invalid unix DOCKER_HOST %q: socket path contains control characters", dockerHost)
	}
	if !path.IsAbs(u.Path) || u.Path == "/" {
		return "", fmt.Errorf("invalid unix DOCKER_HOST %q: socket path must be absolute", dockerHost)
	}
	if hasDotDotSegment(u.Path) {
		return "", fmt.Errorf("invalid unix DOCKER_HOST %q: path traversal not allowed", dockerHost)
	}
	return u.Path, nil
}

func resolveWindowsPipePath(dockerHost string) (string, error) {
	if containsControlChar(dockerHost) {
		return "", fmt.Errorf("invalid DOCKER_HOST %q: contains control characters", dockerHost)
	}
	raw := strings.TrimSpace(dockerHost)
	if raw == "" {
		return defaultWindowsPipePath, nil
	}

	idx := strings.Index(raw, ":")
	if idx <= 0 {
		return "", fmt.Errorf("invalid DOCKER_HOST %q: expected npipe:// scheme", dockerHost)
	}
	scheme := strings.ToLower(raw[:idx])
	if scheme != "npipe" {
		return "", fmt.Errorf("unsupported DOCKER_HOST scheme %q on windows", scheme)
	}

	rest := raw[idx+1:]
	if !strings.HasPrefix(rest, "//") {
		return "", fmt.Errorf("invalid npipe DOCKER_HOST %q: expected npipe://", dockerHost)
	}

	afterScheme := rest[2:]
	if strings.ContainsAny(afterScheme, `:?*%<>"|`) {
		return "", fmt.Errorf("invalid npipe DOCKER_HOST %q: contains forbidden characters", dockerHost)
	}

	normalized := strings.ReplaceAll(afterScheme, `\`, "/")
	normalized = strings.TrimRight(normalized, "/")
	trimmed := strings.TrimLeft(normalized, "/")
	if trimmed == "" {
		return "", fmt.Errorf("invalid npipe DOCKER_HOST %q: empty pipe path", dockerHost)
	}

	if strings.HasPrefix(strings.ToLower(trimmed), "pipe/") {
		trimmed = "./" + trimmed
	}

	parts := strings.SplitN(trimmed, "/", 3)
	if len(parts) < 3 || parts[0] != "." || !strings.EqualFold(parts[1], "pipe") || parts[2] == "" {
		return "", fmt.Errorf("invalid npipe DOCKER_HOST %q: expected //./pipe/<name>", dockerHost)
	}

	for _, seg := range strings.Split(parts[2], "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("invalid npipe DOCKER_HOST %q: invalid pipe path segment", dockerHost)
		}
	}

	pipeName := strings.ReplaceAll(parts[2], "/", `\`)
	return `\\.\pipe\` + pipeName, nil
}
