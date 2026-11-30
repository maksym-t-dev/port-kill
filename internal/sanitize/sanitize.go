// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package sanitize

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

const secretPlaceholder = "***"

var (
	urlCredsRe = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^\s/:@"'` + "`" + `]+):([^\s/@"'` + "`" + `]+)@`)
	bearerRe   = regexp.MustCompile(`(?i)\b(bearer\s+)([^\s"']+)`)
)

// secretFlags lists CLI flags (lowercased, with leading dashes stripped) whose values are secrets.
var secretFlags = map[string]bool{
	"token":             true,
	"password":          true,
	"passwd":            true,
	"pass":              true,
	"secret":            true,
	"api-key":           true,
	"apikey":            true,
	"api_key":           true,
	"access-key":        true,
	"access_key":        true,
	"secret-key":        true,
	"secret_key":        true,
	"client-secret":     true,
	"client_secret":     true,
	"auth":              true,
	"auth-token":        true,
	"auth_token":        true,
	"bearer":            true,
	"private-key":       true,
	"private_key":       true,
	"jwt":               true,
	"session-token":     true,
	"session_token":     true,
	"refresh-token":     true,
	"refresh_token":     true,
	"dsn":               true,
	"database-url":      true,
	"database_url":      true,
	"redis-url":         true,
	"redis_url":         true,
	"connection-string": true,
	"connection_string": true,
}

var urlValueFlags = map[string]bool{
	"dsn":               true,
	"database-url":      true,
	"database_url":      true,
	"redis-url":         true,
	"redis_url":         true,
	"connection-string": true,
	"connection_string": true,
}

var secretEnvSuffixes = []string{
	"TOKEN",
	"PASSWORD",
	"PASSWD",
	"SECRET",
	"API_KEY",
	"APIKEY",
	"ACCESS_KEY",
	"SECRET_KEY",
	"PRIVATE_KEY",
	"AUTH_TOKEN",
	"CLIENT_SECRET",
	"BEARER",
	"JWT",
	"DSN",
	"DATABASE_URL",
	"REDIS_URL",
	"CONNECTION_STRING",
}

// Text strips ANSI/VT escape sequences and unsafe control/bidi characters from
// untrusted OS, process, or container strings before displaying them in a terminal or UI.
func Text(s string) string {
	if s == "" {
		return ""
	}
	stripped := ansi.Strip(s)
	var b strings.Builder
	b.Grow(len(stripped))

	for i := 0; i < len(stripped); {
		r, size := utf8.DecodeRuneInString(stripped[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		i += size

		switch {
		case r == '\r' || r == '\n' || r == '\t':
			b.WriteByte(' ')
		case isUnsafeControlRune(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isUnsafeControlRune(r rune) bool {
	if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
		return true
	}
	// Strip Unicode bidi override / isolate controls and directional marks.
	if (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
		return true
	}
	return r == 0x200E || r == 0x200F || r == 0x061C
}

// MaskSecrets redacts credentials, tokens, and secret flags in command lines while
// preserving non-secret flags such as -p, --port, --https, and --tls-*.
func MaskSecrets(cmdline string) string {
	if cmdline == "" {
		return ""
	}

	spans := tokenizePreservingSpans(cmdline)
	if len(spans) == 0 {
		return cmdline
	}

	var out strings.Builder
	out.Grow(len(cmdline))

	cursor := 0
	expectSecretNext := false
	expectURLSecretNext := false

	for _, sp := range spans {
		if sp.start > cursor {
			out.WriteString(cmdline[cursor:sp.start])
		}
		cursor = sp.end

		raw := cmdline[sp.start:sp.end]

		if expectSecretNext {
			expectSecretNext = false
			isURL := expectURLSecretNext
			expectURLSecretNext = false

			if isURL {
				out.WriteString(maskURLSecretValue(raw, sp.quote))
			} else {
				out.WriteString(wrapWithQuote(secretPlaceholder, sp.quote))
			}
			continue
		}

		// Handle "Authorization: Bearer <token>" inside a single quoted span.
		if sp.quote != 0 && bearerRe.MatchString(raw) {
			out.WriteString(bearerRe.ReplaceAllString(raw, "${1}"+secretPlaceholder))
			continue
		}

		// Standalone "Bearer" followed by token in next span.
		if sp.quote == 0 && strings.EqualFold(raw, "bearer") {
			out.WriteString(raw)
			expectSecretNext = true
			expectURLSecretNext = false
			continue
		}

		rewritten, nextSecret, nextURL := maskToken(raw, sp.quote)
		expectSecretNext = nextSecret
		expectURLSecretNext = nextURL
		out.WriteString(rewritten)
	}

	if cursor < len(cmdline) {
		out.WriteString(cmdline[cursor:])
	}
	return out.String()
}

type tokenSpan struct {
	start int
	end   int
	quote byte
}

func tokenizePreservingSpans(s string) []tokenSpan {
	var spans []tokenSpan
	n := len(s)
	i := 0
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
			i++
		}
		if i >= n {
			break
		}
		start := i
		var quote byte
		for i < n {
			c := s[i]
			if quote != 0 {
				if c == quote {
					quote = 0
				}
				i++
				continue
			}
			if c == '"' || c == '\'' {
				quote = c
				i++
				continue
			}
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				break
			}
			i++
		}
		end := i
		var wholeQuote byte
		if end-start >= 2 && (s[start] == '"' || s[start] == '\'') && s[end-1] == s[start] && strings.IndexByte(s[start+1:end-1], s[start]) == -1 {
			wholeQuote = s[start]
		}
		spans = append(spans, tokenSpan{start: start, end: end, quote: wholeQuote})
	}
	return spans
}

func maskToken(raw string, wholeQuote byte) (rewritten string, expectNext bool, expectURLNext bool) {
	inner := raw
	if wholeQuote != 0 && len(raw) >= 2 {
		inner = raw[1 : len(raw)-1]
	}

	// Check URL credentials anywhere in unquoted/quoted token.
	innerMasked := urlCredsRe.ReplaceAllString(inner, "${1}:"+secretPlaceholder+"@")

	// Check --flag=val or -longflag=val (require >= 2 chars after '-' so -p=3000 is untouched).
	if strings.HasPrefix(innerMasked, "-") {
		if eqIdx := strings.IndexByte(innerMasked, '='); eqIdx > 0 {
			flagPart := innerMasked[:eqIdx]
			valPart := innerMasked[eqIdx+1:]
			norm := normalizeFlagName(flagPart)
			if norm != "" && secretFlags[norm] {
				maskedVal := secretPlaceholder
				if urlValueFlags[norm] && urlCredsRe.MatchString(valPart) {
					maskedVal = urlCredsRe.ReplaceAllString(valPart, "${1}:"+secretPlaceholder+"@")
				} else if urlValueFlags[norm] && strings.Contains(valPart, "://") && !strings.Contains(valPart, "@") {
					// URL without embedded credentials (still keep safe, mask only if password present)
					maskedVal = valPart
				}
				// Preserve inner quote if value looks like --flag="val"
				if len(valPart) >= 2 && (valPart[0] == '"' || valPart[0] == '\'') && valPart[len(valPart)-1] == valPart[0] {
					if maskedVal == secretPlaceholder {
						maskedVal = string(valPart[0]) + secretPlaceholder + string(valPart[0])
					}
				}
				return wrapWithQuote(flagPart+"="+maskedVal, wholeQuote), false, false
			}
			return wrapWithQuote(innerMasked, wholeQuote), false, false
		}

		norm := normalizeFlagName(innerMasked)
		if norm != "" && secretFlags[norm] {
			return raw, true, urlValueFlags[norm]
		}
		return wrapWithQuote(innerMasked, wholeQuote), false, false
	}

	// Check env-style KEY=VAL assignment.
	if eqIdx := strings.IndexByte(innerMasked, '='); eqIdx > 0 {
		keyPart := innerMasked[:eqIdx]
		valPart := innerMasked[eqIdx+1:]
		if isValidEnvKey(keyPart) && isSecretEnvKey(keyPart) {
			maskedVal := secretPlaceholder
			if urlValueFlags[strings.ToLower(keyPart)] {
				if urlCredsRe.MatchString(valPart) {
					maskedVal = urlCredsRe.ReplaceAllString(valPart, "${1}:"+secretPlaceholder+"@")
				} else if strings.Contains(valPart, "://") && !strings.Contains(valPart, "@") {
					maskedVal = valPart
				}
			}
			if len(valPart) >= 2 && (valPart[0] == '"' || valPart[0] == '\'') && valPart[len(valPart)-1] == valPart[0] && maskedVal == secretPlaceholder {
				maskedVal = string(valPart[0]) + secretPlaceholder + string(valPart[0])
			}
			return wrapWithQuote(keyPart+"="+maskedVal, wholeQuote), false, false
		}
	}

	return wrapWithQuote(innerMasked, wholeQuote), false, false
}

func maskURLSecretValue(raw string, wholeQuote byte) string {
	inner := raw
	if wholeQuote != 0 && len(raw) >= 2 {
		inner = raw[1 : len(raw)-1]
	}
	if urlCredsRe.MatchString(inner) {
		return wrapWithQuote(urlCredsRe.ReplaceAllString(inner, "${1}:"+secretPlaceholder+"@"), wholeQuote)
	}
	if strings.Contains(inner, "://") && !strings.Contains(inner, "@") {
		return raw
	}
	return wrapWithQuote(secretPlaceholder, wholeQuote)
}

func normalizeFlagName(flag string) string {
	trimmed := strings.TrimLeft(flag, "-")
	if len(trimmed) <= 1 {
		// Never match single-letter short flags like -p or -a.
		return ""
	}
	return strings.ToLower(trimmed)
}

func isValidEnvKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

func isSecretEnvKey(key string) bool {
	upper := strings.ToUpper(key)
	if upper == "AUTH" {
		return true
	}
	for _, sfx := range secretEnvSuffixes {
		if upper == sfx || strings.HasSuffix(upper, "_"+sfx) {
			return true
		}
	}
	return false
}

func wrapWithQuote(s string, quote byte) string {
	if quote == 0 {
		return s
	}
	return string(quote) + s + string(quote)
}
