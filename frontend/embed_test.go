// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package frontend

import (
	"strings"
	"testing"
)

func TestFallbackIndexHTMLHasStrictCSP(t *testing.T) {
	for _, want := range []string{
		`http-equiv="Content-Security-Policy"`,
		`default-src 'none'`,
		`connect-src 'none'`,
		`object-src 'none'`,
		`base-uri 'none'`,
		`form-action 'none'`,
	} {
		if !strings.Contains(fallbackIndexHTML, want) {
			t.Errorf("fallbackIndexHTML missing CSP directive %q", want)
		}
	}
}
