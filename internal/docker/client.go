package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/ports"
)

const (
	defaultUnixSocketPath  = "/var/run/docker.sock"
	defaultWindowsPipePath = `\\.\pipe\docker_engine`

	dockerContainersURL = "http://docker/containers/json"
	requestTimeout      = 400 * time.Millisecond
	cacheTTL            = 4 * time.Second
	maxResponseBytes    = 16 << 20 // 16 MiB safety bound for /containers/json
)

var backoffSchedule = []time.Duration{
	5 * time.Second,
	15 * time.Second,
	30 * time.Second,
	60 * time.Second,
}

var _ ports.ContainerEnricher = (*Client)(nil)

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
	defer c.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	now := c.now()
	if c.cache != nil && now.Before(c.cacheExpiresAt) {
		return cloneContainerMap(c.cache), nil
	}

	if c.lastErr != nil && now.Before(c.cooldownUntil) {
		return nil, c.lastErr
	}

	result, err := c.fetchPublishedPorts(ctx)
	if err != nil {
		// Caller-side cancellation/expiry must neither wipe normal cache nor penalize daemon backoff.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		c.failureCount++
		c.lastErr = err
		c.cooldownUntil = c.now().Add(backoffDuration(c.failureCount))
		return nil, err
	}

	c.cache = result
	c.cacheExpiresAt = c.now().Add(cacheTTL)
	c.failureCount = 0
	c.cooldownUntil = time.Time{}
	c.lastErr = nil

	return cloneContainerMap(result), nil
}

func (c *Client) fetchPublishedPorts(ctx context.Context) (map[ports.ContainerPortKey]ports.ContainerInfo, error) {
	reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, dockerContainersURL, nil)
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
		msg := strings.TrimSpace(string(snippet))
		if msg != "" {
			return nil, fmt.Errorf("docker API returned status %d: %s", resp.StatusCode, msg)
		}
		return nil, fmt.Errorf("docker API returned status %d", resp.StatusCode)
	}

	var containers []apiContainer
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes))
	if err := dec.Decode(&containers); err != nil {
		return nil, fmt.Errorf("decode docker containers: %w", err)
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
	for _, ctr := range containers {
		shortID := shortenContainerID(ctr.ID)
		name := normalizeContainerName(ctr.Names, shortID)
		info := ports.ContainerInfo{
			ID:    shortID,
			Name:  name,
			Image: ctr.Image,
		}
		for _, p := range ctr.Ports {
			if p.PublicPort == 0 {
				continue
			}
			key := ports.ContainerPortKey{
				Protocol: normalizeProtocol(p.Type),
				Port:     uint32(p.PublicPort),
				HostIP:   strings.TrimSpace(p.IP),
			}
			out[key] = info
		}
	}
	return out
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
		name := strings.TrimPrefix(strings.TrimSpace(names[0]), "/")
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

func resolveUnixSocketPath(dockerHost string) (string, error) {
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
	if u.Path == "" || u.Path == "/" {
		return "", fmt.Errorf("invalid unix DOCKER_HOST %q: empty socket path", dockerHost)
	}
	return u.Path, nil
}

func resolveWindowsPipePath(dockerHost string) (string, error) {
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

	rest = strings.ReplaceAll(rest[2:], `\`, "/")
	rest = strings.TrimRight(rest, "/")
	trimmed := strings.TrimLeft(rest, "/")
	if trimmed == "" {
		return "", fmt.Errorf("invalid npipe DOCKER_HOST %q: empty pipe path", dockerHost)
	}

	if strings.HasPrefix(strings.ToLower(trimmed), "pipe/") {
		trimmed = "./" + trimmed
	}

	parts := strings.SplitN(trimmed, "/", 3)
	if len(parts) < 3 || parts[0] == "" || !strings.EqualFold(parts[1], "pipe") || parts[2] == "" {
		return "", fmt.Errorf("invalid npipe DOCKER_HOST %q: expected //./pipe/<name>", dockerHost)
	}

	pipeName := strings.ReplaceAll(parts[2], "/", `\`)
	return `\\` + parts[0] + `\pipe\` + pipeName, nil
}
