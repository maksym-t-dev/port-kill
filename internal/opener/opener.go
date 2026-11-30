package opener

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ErrNonHTTPPort indicates a port/socket cannot be represented as a valid local HTTP(S) URL.
var ErrNonHTTPPort = errors.New("port cannot be opened as an HTTP/HTTPS URL")

// BuildPortURL builds and validates a local http/https URL for a TCP port entry.
// Wildcard and loopback addresses (0.0.0.0, ::, ::1, empty) are normalized to localhost.
func BuildPortURL(localAddr string, port uint32, tag, procName, cmdline string) (string, error) {
	if port == 0 || port > 65535 {
		return "", fmt.Errorf("%w: invalid port %d", ErrNonHTTPPort, port)
	}

	host := normalizeHost(localAddr)
	if host == "" {
		return "", fmt.Errorf("%w: invalid local address %q", ErrNonHTTPPort, localAddr)
	}

	scheme := detectScheme(port, tag, procName, cmdline)

	var raw string
	if (scheme == "http" && port == 80) || (scheme == "https" && port == 443) {
		raw = fmt.Sprintf("%s://%s", scheme, host)
	} else {
		raw = fmt.Sprintf("%s://%s:%d", scheme, host, port)
	}

	return ValidateHTTPURL(raw)
}

// ValidateHTTPURL validates that rawURL is strictly an http:// or https:// URL
// with a non-empty host and no control characters.
func ValidateHTTPURL(rawURL string) (string, error) {
	if hasControlChars(rawURL) {
		return "", errors.New("URL contains invalid control characters")
	}
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("URL is empty")
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid URL: %w", err)
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported URL scheme %q (only http and https are allowed)", parsed.Scheme)
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", errors.New("URL is missing a valid host")
	}
	if portStr := parsed.Port(); portStr != "" {
		p, err := strconv.Atoi(portStr)
		if err != nil || p < 1 || p > 65535 {
			return "", fmt.Errorf("invalid URL port %q", portStr)
		}
	}

	parsed.Scheme = scheme
	return parsed.String(), nil
}

// ValidateFolder verifies that dir is non-empty, contains no control characters,
// and exists on disk as a directory.
func ValidateFolder(dir string) (string, error) {
	if hasControlChars(dir) {
		return "", errors.New("folder path contains invalid control characters")
	}
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "", errors.New("folder path is empty")
	}

	clean := filepath.Clean(trimmed)
	info, err := os.Stat(clean)
	if err != nil {
		return "", fmt.Errorf("folder not accessible: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("path is not a directory: %s", clean)
	}
	return clean, nil
}

// OpenURL opens a validated http/https URL in the OS default browser without shell invocation.
func OpenURL(rawURL string) error {
	valid, err := ValidateHTTPURL(rawURL)
	if err != nil {
		return err
	}
	return openURLOS(valid)
}

// OpenFolder opens an existing directory in the OS default file manager.
func OpenFolder(dir string) error {
	clean, err := ValidateFolder(dir)
	if err != nil {
		return err
	}
	return openFolderOS(clean)
}

func normalizeHost(localAddr string) string {
	addr := strings.TrimSpace(localAddr)
	if addr == "" || addr == "*" {
		return "localhost"
	}

	unbracketed := strings.TrimPrefix(strings.TrimSuffix(addr, "]"), "[")
	// Strip IPv6 zone identifier if present (e.g. fe80::1%eth0).
	if idx := strings.IndexByte(unbracketed, '%'); idx >= 0 {
		unbracketed = unbracketed[:idx]
	}

	switch unbracketed {
	case "", "0.0.0.0", "::", "::1", "127.0.0.1", "localhost":
		return "localhost"
	}

	if hasControlChars(unbracketed) || strings.ContainsAny(unbracketed, " /\\@?#") {
		return ""
	}

	if ip := net.ParseIP(unbracketed); ip != nil {
		if ip.IsUnspecified() || ip.IsLoopback() {
			return "localhost"
		}
		if ip.To4() == nil {
			return "[" + ip.String() + "]"
		}
		return ip.String()
	}

	if strings.Contains(unbracketed, ":") {
		return "[" + unbracketed + "]"
	}
	return unbracketed
}

func detectScheme(port uint32, tag, procName, cmdline string) string {
	if port == 443 || port == 8443 {
		return "https"
	}
	if strings.Contains(strings.ToLower(tag), "https") {
		return "https"
	}
	lowerCmd := strings.ToLower(cmdline)
	for _, field := range strings.Fields(lowerCmd) {
		f := strings.Trim(field, `"'`)
		if f == "--https" || f == "--tls" || f == "--ssl" ||
			strings.HasPrefix(f, "--https=") ||
			strings.HasPrefix(f, "--tls-") ||
			strings.HasPrefix(f, "--ssl-") {
			return "https"
		}
	}
	_ = procName
	return "http"
}

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < 0x20 || b == 0x7f {
			return true
		}
	}
	return false
}
