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
	urlCredsRe          = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^\s/:@?#"'` + "`" + `]*):([^\s/?#"'` + "`" + `]+)@`)
	urlQuerySecretRe    = regexp.MustCompile(`(?i)([?&](?:password|passwd|token|access_token|refresh_token|api_key|apikey|secret|sig|auth|key)=)([^&#\s"'` + "`" + `]+)`)
	authHeaderRe        = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization\s*:\s*(?:bearer|basic|token)\s+)([^\s"'` + "`" + `]+)`)
	authDigestRe        = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization\s*:\s*digest\s+)(\S(?:\\"|[^"'` + "`" + `\r\n])*)`)
	bearerRe            = regexp.MustCompile(`(?i)\b(bearer\s+)([^\s"'` + "`" + `]+)`)
	secretHeaderRe      = regexp.MustCompile(`(?i)\b((?:x-api-key|api-key|private-token|cookie)\s*:\s*)(\S(?:\\"|[^"'` + "`" + `\r\n])*)`)
	jsonSecretRe        = regexp.MustCompile(`(?i)("(?:password|passwd|secret|token|api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret|private[_-]?key)"\s*:\s*)"(?:[^"\\]|\\.)*"`)
	jsonEscapedSecretRe = regexp.MustCompile(`(?i)(\\"(?:password|passwd|secret|token|api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret|private[_-]?key)\\"\s*:\s*)\\"(?:[^\\]|\\[^"])*\\"`)
	standaloneSecretRe  = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9_-]{20,}|sk_(?:live|test)_[A-Za-z0-9]{16,}|AIza[0-9A-Za-z_-]{20,}|xox[baprs]-[0-9A-Za-z-]{10,}|(?:AKIA|ASIA)[0-9A-Z]{16}|eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})\b`)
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

var secretFlagSuffixes = []string{
	"-password",
	"_password",
	"-passwd",
	"_passwd",
	"-token",
	"_token",
	"-secret",
	"_secret",
	"-api-key",
	"_api_key",
	"-apikey",
	"-passphrase",
	"_passphrase",
	"-access-key",
	"_access_key",
	"-private-key",
	"_private_key",
	"-signing-key",
	"_signing_key",
	"-encryption-key",
	"_encryption_key",
	"-master-key",
	"_master_key",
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
		case r == '\r' || r == '\n' || r == '\t' || r == 0x2028 || r == 0x2029:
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
	if r == 0x200E || r == 0x200F || r == 0x061C {
		return true
	}
	// Strip invisible formatting characters and Unicode Tag block.
	if r == 0x00AD || r == 0x200B || r == 0x2060 || r == 0xFEFF {
		return true
	}
	return r >= 0xE0000 && r <= 0xE007F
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
			if !expectURLSecretNext && sp.quote == 0 && isAuthScheme(raw) {
				out.WriteString(raw)
				continue
			}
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
		for i < n && isWhitespaceByte(s[i]) {
			i++
		}
		if i >= n {
			break
		}
		start := i
		var quote byte
		fallbackEnd := -1
		for i < n {
			c := s[i]
			if quote != 0 {
				if c == quote {
					if quote == '"' && isEscapedByBackslash(s, i) {
						if fallbackEnd == -1 && (i+1 == n || isWhitespaceByte(s[i+1])) {
							fallbackEnd = i + 1
						}
						i++
						continue
					}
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
			if isWhitespaceByte(c) {
				break
			}
			i++
		}
		end := i
		if quote != 0 && fallbackEnd != -1 {
			end = fallbackEnd
			i = fallbackEnd
		}
		var wholeQuote byte
		if end-start >= 2 && (s[start] == '"' || s[start] == '\'') && s[end-1] == s[start] && !hasUnescapedByte(s[start+1:end-1], s[start]) {
			wholeQuote = s[start]
		}
		spans = append(spans, tokenSpan{start: start, end: end, quote: wholeQuote})
	}
	return spans
}

func isWhitespaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func isEscapedByBackslash(s string, idx int) bool {
	bs := 0
	for j := idx - 1; j >= 0 && s[j] == '\\'; j-- {
		bs++
	}
	return bs%2 == 1
}

func hasUnescapedByte(s string, target byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == target {
			if target == '"' && isEscapedByBackslash(s, i) {
				continue
			}
			return true
		}
	}
	return false
}

func maskToken(raw string, wholeQuote byte) (rewritten string, expectNext bool, expectURLNext bool) {
	inner := raw
	if wholeQuote != 0 && len(raw) >= 2 {
		inner = raw[1 : len(raw)-1]
	}

	// Check Docker short env form -eKEY=VAL.
	if strings.HasPrefix(inner, "-e") && len(inner) > 2 && inner[2] != '-' && inner[2] != '=' {
		rest := inner[2:]
		if eqIdx := strings.IndexByte(rest, '='); eqIdx > 0 && isValidEnvKey(rest[:eqIdx]) {
			return wrapWithQuote("-e"+maskEnvAssignment(rest), wholeQuote), false, false
		}
	}

	// Check JVM property form -Dprop=val.
	if strings.HasPrefix(inner, "-D") && len(inner) > 2 {
		rest := inner[2:]
		if eqIdx := strings.IndexByte(rest, '='); eqIdx > 0 {
			propPart := rest[:eqIdx]
			valPart := rest[eqIdx+1:]
			if isSecretPropertyKey(propPart) {
				return wrapWithQuote("-D"+propPart+"="+maskSecretValue(valPart, isURLPropertyKey(propPart)), wholeQuote), false, false
			}
			return wrapWithQuote("-D"+propPart+"="+maskInlineSecrets(valPart), wholeQuote), false, false
		}
	}

	// Check --flag=val or -longflag=val (require >= 2 chars after '-' so -p=3000 is untouched).
	if strings.HasPrefix(inner, "-") {
		if eqIdx := strings.IndexByte(inner, '='); eqIdx > 0 {
			flagPart := inner[:eqIdx]
			valPart := inner[eqIdx+1:]
			norm := normalizeFlagName(flagPart)
			if norm == "env" || flagPart == "-e" {
				return wrapWithQuote(flagPart+"="+maskEnvFlagValue(valPart), wholeQuote), false, false
			}
			if isSecretFlag(norm) {
				return wrapWithQuote(flagPart+"="+maskSecretValue(valPart, urlValueFlags[norm]), wholeQuote), false, false
			}
			return wrapWithQuote(flagPart+"="+maskInlineSecrets(valPart), wholeQuote), false, false
		}

		norm := normalizeFlagName(inner)
		if isSecretFlag(norm) {
			return raw, true, urlValueFlags[norm]
		}
		return wrapWithQuote(maskInlineSecrets(inner), wholeQuote), false, false
	}

	// Check env-style KEY=VAL assignment.
	if eqIdx := strings.IndexByte(inner, '='); eqIdx > 0 {
		keyPart := inner[:eqIdx]
		valPart := inner[eqIdx+1:]
		if isValidEnvKey(keyPart) && isSecretEnvKey(keyPart) {
			return wrapWithQuote(keyPart+"="+maskSecretValue(valPart, urlValueFlags[strings.ToLower(keyPart)]), wholeQuote), false, false
		}
	}

	return wrapWithQuote(maskInlineSecrets(inner), wholeQuote), false, false
}

func maskInlineSecrets(s string) string {
	s = maskURLParts(s)
	s = authHeaderRe.ReplaceAllString(s, "${1}"+secretPlaceholder)
	s = authDigestRe.ReplaceAllString(s, "${1}"+secretPlaceholder)
	s = bearerRe.ReplaceAllString(s, "${1}"+secretPlaceholder)
	s = secretHeaderRe.ReplaceAllString(s, "${1}"+secretPlaceholder)
	s = jsonSecretRe.ReplaceAllString(s, `${1}"`+secretPlaceholder+`"`)
	s = jsonEscapedSecretRe.ReplaceAllString(s, `${1}\"`+secretPlaceholder+`\"`)
	s = standaloneSecretRe.ReplaceAllString(s, secretPlaceholder)
	return s
}

func maskURLParts(s string) string {
	s = urlCredsRe.ReplaceAllString(s, "${1}:"+secretPlaceholder+"@")
	s = urlQuerySecretRe.ReplaceAllString(s, "${1}"+secretPlaceholder)
	return s
}

func maskSecretValue(origVal string, allowURLPreserve bool) string {
	quote := byte(0)
	inner := origVal
	if len(origVal) >= 2 && (origVal[0] == '"' || origVal[0] == '\'') && origVal[len(origVal)-1] == origVal[0] {
		quote = origVal[0]
		inner = origVal[1 : len(origVal)-1]
	}
	if allowURLPreserve {
		if urlCredsRe.MatchString(inner) || urlQuerySecretRe.MatchString(inner) {
			return wrapWithQuote(maskURLParts(inner), quote)
		}
		if strings.Contains(inner, "://") && !strings.Contains(inner, "@") {
			return origVal
		}
	}
	return wrapWithQuote(secretPlaceholder, quote)
}

func maskEnvFlagValue(rawVal string) string {
	quote := byte(0)
	inner := rawVal
	if len(rawVal) >= 2 && (rawVal[0] == '"' || rawVal[0] == '\'') && rawVal[len(rawVal)-1] == rawVal[0] {
		quote = rawVal[0]
		inner = rawVal[1 : len(rawVal)-1]
	}
	return wrapWithQuote(maskEnvAssignment(inner), quote)
}

func maskEnvAssignment(inner string) string {
	if eqIdx := strings.IndexByte(inner, '='); eqIdx > 0 {
		keyPart := inner[:eqIdx]
		valPart := inner[eqIdx+1:]
		if isValidEnvKey(keyPart) && isSecretEnvKey(keyPart) {
			return keyPart + "=" + maskSecretValue(valPart, urlValueFlags[strings.ToLower(keyPart)])
		}
	}
	return maskInlineSecrets(inner)
}

func maskURLSecretValue(raw string, wholeQuote byte) string {
	inner := raw
	if wholeQuote != 0 && len(raw) >= 2 {
		inner = raw[1 : len(raw)-1]
	}
	if urlCredsRe.MatchString(inner) || urlQuerySecretRe.MatchString(inner) {
		return wrapWithQuote(maskURLParts(inner), wholeQuote)
	}
	if strings.Contains(inner, "://") && !strings.Contains(inner, "@") {
		return raw
	}
	return wrapWithQuote(secretPlaceholder, wholeQuote)
}

func isAuthScheme(s string) bool {
	switch strings.ToLower(s) {
	case "bearer", "basic", "token", "digest":
		return true
	default:
		return false
	}
}

func isSecretFlag(norm string) bool {
	if norm == "" {
		return false
	}
	if secretFlags[norm] {
		return true
	}
	if len(norm) < 3 {
		return false
	}
	if norm == "port" || norm == "https" || strings.HasPrefix(norm, "tls-") || strings.HasPrefix(norm, "tls_") {
		return false
	}
	for _, sfx := range secretFlagSuffixes {
		if strings.HasSuffix(norm, sfx) {
			return true
		}
	}
	return false
}

func isSecretPropertyKey(prop string) bool {
	normalized := strings.ReplaceAll(strings.ReplaceAll(prop, ".", "_"), "-", "_")
	if isSecretEnvKey(normalized) {
		return true
	}
	lower := strings.ToLower(prop)
	for _, sfx := range []string{
		"password",
		"passwd",
		"passphrase",
		"secret",
		"token",
		"apikey",
		"accesskey",
		"privatekey",
		"secretkey",
		"signingkey",
		"encryptionkey",
		"masterkey",
	} {
		if strings.HasSuffix(lower, sfx) {
			return true
		}
	}
	return false
}

func isURLPropertyKey(prop string) bool {
	lower := strings.ToLower(prop)
	return strings.HasSuffix(lower, "url") || strings.HasSuffix(lower, "dsn") || strings.HasSuffix(lower, "uri")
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
