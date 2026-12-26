// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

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
	"unicode"
	"unicode/utf8"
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
// with a non-empty host and no control characters or unsafe delimiters.
func ValidateHTTPURL(rawURL string) (string, error) {
	if hasControlChars(rawURL) {
		return "", errors.New("URL contains invalid control characters")
	}
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("URL is empty")
	}
	for _, r := range trimmed {
		if unicode.IsSpace(r) {
			return "", errors.New("URL must not contain whitespace")
		}
		switch r {
		case '"', '\'', '\\', '<', '>', '`':
			return "", errors.New("URL contains disallowed characters")
		}
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid URL: %w", err)
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported URL scheme %q (only http and https are allowed)", parsed.Scheme)
	}
	if parsed.User != nil {
		return "", errors.New("URL userinfo is not allowed")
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
	parsed.Host = strings.ToLower(parsed.Host)
	return parsed.String(), nil
}

// ValidateFolder verifies that dir is an absolute, non-UNC, non-bundle path
// containing no control characters that resolves to an existing directory.
func ValidateFolder(dir string) (string, error) {
	if hasControlChars(dir) {
		return "", errors.New("folder path contains invalid control characters")
	}
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "", errors.New("folder path is empty")
	}
	if strings.HasPrefix(trimmed, "-") {
		return "", errors.New("folder path must not start with '-'")
	}
	if isUNCPath(trimmed) {
		return "", errors.New("UNC and network folder paths are not allowed")
	}

	clean := filepath.Clean(trimmed)
	if strings.HasPrefix(clean, "-") {
		return "", errors.New("folder path must not start with '-'")
	}
	if isUNCPath(clean) {
		return "", errors.New("UNC and network folder paths are not allowed")
	}
	if !filepath.IsAbs(clean) {
		return "", fmt.Errorf("folder path must be absolute: %s", clean)
	}
	if isExecutableBundle(clean) {
		return "", fmt.Errorf("executable bundle folders are not allowed: %s", clean)
	}

	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", fmt.Errorf("folder not accessible: %w", err)
	}
	resolved = filepath.Clean(resolved)
	if hasControlChars(resolved) {
		return "", errors.New("folder path contains invalid control characters")
	}
	if strings.HasPrefix(resolved, "-") {
		return "", errors.New("folder path must not start with '-'")
	}
	if !filepath.IsAbs(resolved) {
		return "", fmt.Errorf("folder path must be absolute: %s", resolved)
	}
	if isUNCPath(resolved) {
		return "", errors.New("UNC and network folder paths are not allowed")
	}
	if isExecutableBundle(resolved) {
		return "", fmt.Errorf("executable bundle folders are not allowed: %s", clean)
	}

	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("folder not accessible: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("path is not a directory: %s", clean)
	}
	return resolved, nil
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

	switch strings.ToLower(unbracketed) {
	case "", "*", "0.0.0.0", "::", "::1", "127.0.0.1", "localhost":
		return "localhost"
	}

	if hasControlChars(unbracketed) || strings.ContainsAny(unbracketed, " /\\@?#") {
		return ""
	}

	ip := net.ParseIP(unbracketed)
	if ip == nil {
		return ""
	}
	if ip4 := ip.To4(); ip4 != nil {
		if ip4.IsUnspecified() || ip4.IsLoopback() {
			return "localhost"
		}
		return ip4.String()
	}
	if ip.IsUnspecified() || ip.IsLoopback() {
		return "localhost"
	}
	return "[" + ip.String() + "]"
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

func isUNCPath(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//")
}

var executableBundleSuffixes = []string{
	".app",
	".workflow",
	".action",
	".scptd",
	".pkg",
	".mpkg",
	".prefpane",
	".saver",
	".appex",
	".xpc",
	".kext",
	".dext",
	".bundle",
	".plugin",
	".osax",
	".command",
	".terminal",
	".wdgt",
	".rtfd",
	".tool",
}

func isExecutableBundle(p string) bool {
	segments := strings.FieldsFunc(p, func(r rune) bool {
		return r == '/' || r == '\\'
	})
	for _, seg := range segments {
		lower := strings.ToLower(strings.TrimSpace(seg))
		if lower == "" {
			continue
		}
		for _, suffix := range executableBundleSuffixes {
			if strings.HasSuffix(lower, suffix) {
				return true
			}
		}
	}
	return false
}

func hasControlChars(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
			(r >= 0x202A && r <= 0x202E) ||
			(r >= 0x2066 && r <= 0x2069) ||
			r == 0x200E || r == 0x200F || r == 0x061C {
			return true
		}
		i += size
	}
	return false
}
