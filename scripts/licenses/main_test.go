// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassifyLicenseText(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{
			name: "MIT",
			text: "MIT License\nPermission is hereby granted, free of charge, to any person obtaining a copy of this software, to deal in the Software without restriction.",
			want: "MIT",
		},
		{
			name: "Apache-2.0",
			text: "Apache License\nVersion 2.0, January 2004\nhttp://www.apache.org/licenses/",
			want: "Apache-2.0",
		},
		{
			name: "BSD-3-Clause",
			text: "Redistribution and use in source and binary forms, with or without modification, are permitted:\n1. Redistributions of source code must retain the above copyright notice.\n2. Redistributions in binary form must reproduce the above copyright notice.\n3. Neither the name of the author nor contributors may be used to endorse or promote products derived from this software without specific prior written permission.",
			want: "BSD-3-Clause",
		},
		{
			name: "BSD-2-Clause",
			text: "Redistribution and use in source and binary forms, with or without modification, are permitted:\n1. Redistributions of source code must retain the above copyright notice.\n2. Redistributions in binary form must reproduce the above copyright notice.",
			want: "BSD-2-Clause",
		},
		{
			name: "BSD-4-Clause rejected",
			text: "Redistribution and use in source and binary forms, with or without modification, are permitted:\n1. Redistributions of source code must retain the above copyright notice.\n2. Redistributions in binary form must reproduce the above copyright notice.\n3. All advertising materials mentioning features or use of this software must display the following acknowledgement.",
			want: "BSD-4-Clause",
		},
		{
			name: "ISC",
			text: "# ISC License\nPermission to use, copy, modify, and/or distribute this software for any purpose with or without fee is hereby granted.",
			want: "ISC",
		},
		{
			name: "GPL-2.0-only incompatible",
			text: "GNU GENERAL PUBLIC LICENSE\nVersion 2, June 1991\n",
			want: "GPL-2.0-only",
		},
		{
			name: "GPL-2.0 Section 9 mention of any later version stays GPL-2.0-only",
			text: "GNU GENERAL PUBLIC LICENSE\nVersion 2, June 1991\n9. If the Program specifies a version number of this License which applies to it and \"any later version\", you have the option of following the terms and conditions either of that version or of any later version published by the Free Software Foundation.",
			want: "GPL-2.0-only",
		},
		{
			name: "GPL-2.0-or-later explicit grant",
			text: "GNU GENERAL PUBLIC LICENSE\nVersion 2, June 1991\nThis program is free software; you can redistribute it and/or modify it under the terms of the GNU General Public License as published by the Free Software Foundation; either version 2 of the License, or (at your option) any later version.",
			want: "GPL-2.0-or-later",
		},
		{
			name: "GPL-3.0 Section 14 mention of any later version stays GPL-3.0-only",
			text: "GNU GENERAL PUBLIC LICENSE\nVersion 3, 29 June 2007\n14. Revised Versions of this License.\nIf the Program specifies that a certain numbered version of the GNU General Public License \"or any later version\" applies to it, you have the option of following the terms and conditions either of that numbered version or of any later version published by the Free Software Foundation.",
			want: "GPL-3.0-only",
		},
		{
			name: "GPL-3.0-or-later explicit grant with either",
			text: "GNU GENERAL PUBLIC LICENSE\nVersion 3, 29 June 2007\nThis program is free software: you can redistribute it and/or modify it under the terms of the GNU General Public License as published by the Free Software Foundation, either version 3 of the License, or (at your option) any later version.",
			want: "GPL-3.0-or-later",
		},
		{
			name: "GPL-3.0-or-later explicit grant without either",
			text: "GNU GENERAL PUBLIC LICENSE\nVersion 3, 29 June 2007\nLicensed under version 3 of the License, or (at your option) any later version.",
			want: "GPL-3.0-or-later",
		},
		{
			name: "GPL-3.0-or-later explicit grant without optional",
			text: "GNU GENERAL PUBLIC LICENSE\nVersion 3, 29 June 2007\nLicensed under version 3 of the License, or any later version.",
			want: "GPL-3.0-or-later",
		},
		{
			name: "Unknown",
			text: "Proprietary internal license. All rights reserved.",
			want: "UNKNOWN",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyLicenseText(tc.text)
			if got != tc.want {
				t.Fatalf("classifyLicenseText() = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("Real repo LICENSE classifies as GPL-3.0-only", func(t *testing.T) {
		raw, err := os.ReadFile(filepath.Join("..", "..", "LICENSE"))
		if err != nil {
			t.Fatalf("read repo LICENSE: %v", err)
		}
		if got := classifyLicenseText(string(raw)); got != "GPL-3.0-only" {
			t.Fatalf("classifyLicenseText(LICENSE) = %q, want GPL-3.0-only", got)
		}
	})

	if allowedGoLicenses["GPL-2.0-only"] || allowedGoLicenses["GPL-2.0-or-later"] || allowedGoLicenses["BSD-4-Clause"] || allowedGoLicenses["UNKNOWN"] {
		t.Fatalf("incompatible licenses must not be allowed")
	}
}

func TestParseGoModRequiresAndEncodePath(t *testing.T) {
	sample := `module github.com/maksym-t-dev/port-kill

go 1.26.0

require (
	fyne.io/systray v1.12.2
	github.com/charmbracelet/bubbletea v1.3.10
)

require (
	github.com/ebitengine/purego v0.11.2 // indirect
)
`
	mods, err := parseGoModRequires(sample)
	if err != nil {
		t.Fatalf("parseGoModRequires() failed: %v", err)
	}
	if len(mods) != 3 {
		t.Fatalf("expected 3 modules, got %d: %+v", len(mods), mods)
	}
	if mods[0].Path != "fyne.io/systray" || mods[2].Path != "github.com/ebitengine/purego" {
		t.Fatalf("unexpected modules: %+v", mods)
	}

	wantEnc := filepath.Join("github.com", "!azure", "!m!s")
	if got := encodeModulePath("github.com/Azure/MS"); got != wantEnc {
		t.Fatalf("encodeModulePath() = %q, want %q", got, wantEnc)
	}
}

func TestCheckFrontendRuntimeFiltersDevDependencies(t *testing.T) {
	entries, err := checkFrontendRuntime(filepath.Join("..", ".."), false)
	if err != nil {
		t.Fatalf("checkFrontendRuntime() failed: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 runtime npm dependencies (react, react-dom, scheduler), got %d: %+v", len(entries), entries)
	}
	for _, e := range entries {
		if strings.Contains(e.Name, "caniuse-lite") {
			t.Fatalf("dev dependency should not appear in runtime entries: %+v", e)
		}
		if e.License != "MIT" {
			t.Fatalf("unexpected license for %s: %q", e.Name, e.License)
		}
	}
}

func TestCheckSPDXHeaders(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	if err := checkSPDXHeaders(repoRoot); err != nil {
		t.Fatalf("checkSPDXHeaders(repoRoot) failed: %v", err)
	}

	// Verify build-tag preservation on representative build-tagged Go files.
	buildTaggedFiles := []string{
		filepath.Join("cmd", "portkill-tray", "main.go"),
		filepath.Join("internal", "docker", "dial_windows.go"),
		filepath.Join("internal", "docker", "dial_unix.go"),
		filepath.Join("internal", "tray", "tray.go"),
		filepath.Join("internal", "tray", "tray_other.go"),
	}
	for _, rel := range buildTaggedFiles {
		raw, err := os.ReadFile(filepath.Join(repoRoot, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		lines := strings.Split(string(raw), "\n")
		if len(lines) < 6 {
			t.Fatalf("%s unexpectedly short (%d lines)", rel, len(lines))
		}
		if !strings.HasPrefix(lines[0], "//go:build ") {
			t.Fatalf("%s line 1 = %q, want //go:build directive preserved on line 1", rel, lines[0])
		}
		if lines[1] != "" {
			t.Fatalf("%s line 2 = %q, want blank line after //go:build", rel, lines[1])
		}
		if lines[2] != "// SPDX-License-Identifier: GPL-3.0-only" {
			t.Fatalf("%s line 3 = %q, want SPDX header line", rel, lines[2])
		}
	}

	t.Run("valid temp dir with build tag and ignored dirs", func(t *testing.T) {
		tmp := t.TempDir()
		writeTestFile(t, filepath.Join(tmp, "ok.go"), "//go:build windows\n\n// SPDX-License-Identifier: GPL-3.0-only\n// Copyright (C) 2026 Maksym (maksym-t-dev)\n// See LICENSE and NOTICE for license details and additional terms.\n\npackage ok\n")
		writeTestFile(t, filepath.Join(tmp, "web", "app.tsx"), "// SPDX-License-Identifier: GPL-3.0-only\nexport const x = 1;\n")
		writeTestFile(t, filepath.Join(tmp, "node_modules", "dep", "index.mjs"), "// no spdx needed in node_modules\n")
		writeTestFile(t, filepath.Join(tmp, "dist", "bundle.ts"), "// no spdx needed in dist\n")
		writeTestFile(t, filepath.Join(tmp, "build", "gen.go"), "package gen\n")
		writeTestFile(t, filepath.Join(tmp, ".git", "hooks.mjs"), "// ignored\n")

		if err := checkSPDXHeaders(tmp); err != nil {
			t.Fatalf("expected temp dir to pass checkSPDXHeaders, got: %v", err)
		}
	})

	t.Run("missing header fails", func(t *testing.T) {
		tmp := t.TempDir()
		writeTestFile(t, filepath.Join(tmp, "bad.go"), "package bad\n")
		writeTestFile(t, filepath.Join(tmp, "late.ts"), strings.Repeat("\n", 15)+"// SPDX-License-Identifier: GPL-3.0-only\n")

		err := checkSPDXHeaders(tmp)
		if err == nil {
			t.Fatalf("expected checkSPDXHeaders to fail for missing/late headers")
		}
		if !strings.Contains(err.Error(), "bad.go") || !strings.Contains(err.Error(), "late.ts") {
			t.Fatalf("error should list both offending files, got: %v", err)
		}
	})
}

func TestMPL20ExhibitBAndRenderNotice(t *testing.T) {
	verbatimMPL20 := `Mozilla Public License Version 2.0
==================================

1. Definitions
--------------
1.5. "Incompatible With Secondary Licenses" means
    (a) that the Initial Contributor has attached the notice described in Exhibit B to the Covered Software; or
    (b) that the Covered Software was made available under the terms of version 1.1 or earlier of the License.

3.3. Distribution of a Larger Work
You may create and distribute a Larger Work if the Covered Software is not Incompatible With Secondary Licenses.

10. Versions of the License
---------------------------

Exhibit A - Source Code Form License Notice
-------------------------------------------
This Source Code Form is subject to the terms of the Mozilla Public License, v. 2.0.

Exhibit B - "Incompatible With Secondary Licenses" Notice
---------------------------------------------------------
This Source Code Form is "Incompatible With Secondary Licenses", as defined by the Mozilla Public License, v. 2.0.`

	if err := checkMPL20Compatibility("example.com/mpl-ok", "v1.0.0", []string{verbatimMPL20}); err != nil {
		t.Fatalf("verbatim MPL-2.0 LICENSE should be accepted, got error: %v", err)
	}

	exhibitBNotice := "NOTICE:\nThis Source Code Form is \"INCOMPATIBLE WITH SECONDARY\nLICENSES\", as defined by the Mozilla Public License, v. 2.0."
	if err := checkMPL20Compatibility("example.com/mpl-bad", "v1.0.0", []string{verbatimMPL20, exhibitBNotice}); err == nil {
		t.Fatalf("expected Exhibit B in NOTICE to be rejected")
	}

	t.Run("checkGoModules rejects MPL-2.0 Exhibit B module", func(t *testing.T) {
		repo := t.TempDir()
		cache := t.TempDir()
		t.Setenv("GOMODCACHE", cache)

		writeTestFile(t, filepath.Join(repo, "go.mod"), "module example.com/app\n\ngo 1.26.0\n\nrequire example.com/mplmod v1.2.3\n")
		modDir := filepath.Join(cache, "example.com", "mplmod@v1.2.3")
		writeTestFile(t, filepath.Join(modDir, "LICENSE"), verbatimMPL20)

		entries, err := checkGoModules(repo)
		if err != nil {
			t.Fatalf("expected pure MPL-2.0 module to pass, got: %v", err)
		}
		if len(entries) != 1 || entries[0].License != "MPL-2.0" {
			t.Fatalf("unexpected entries: %+v", entries)
		}

		writeTestFile(t, filepath.Join(modDir, "NOTICE"), "This package is Incompatible With Secondary Licenses.")
		if _, err := checkGoModules(repo); err == nil {
			t.Fatalf("expected MPL-2.0 module with Exhibit B in NOTICE to fail")
		}
	})

	t.Run("renderThirdPartyLicenses includes MPL-2.0 Section 3.2(a) / Exhibit A notice only when needed", func(t *testing.T) {
		withoutMPL := renderThirdPartyLicenses([]licenseEntry{
			{Category: "Go Module", Name: "example.com/mit", Version: "v1.0.0", License: "MIT", Texts: []string{"MIT"}},
		})
		if strings.Contains(withoutMPL, "MPL-2.0 Notice") {
			t.Fatalf("unexpected MPL-2.0 notice when no MPL-2.0 entries exist")
		}

		withMPL := renderThirdPartyLicenses([]licenseEntry{
			{Category: "Go Module", Name: "example.com/mpl", Version: "v1.0.0", License: "MPL-2.0", Texts: []string{"MPL"}},
		})
		if !strings.Contains(withMPL, "Section 3.2(a)") || !strings.Contains(withMPL, "Exhibit A") {
			t.Fatalf("expected MPL-2.0 header notice to reference Section 3.2(a) and Exhibit A, got:\n%s", withMPL)
		}
	})
}

func TestGoStdlibAttributionAndAudit(t *testing.T) {
	stdlibEntry, err := checkGoStdlib()
	if err != nil {
		t.Fatalf("checkGoStdlib() failed: %v", err)
	}
	if stdlibEntry.Category != "Go Standard Library" || stdlibEntry.Name != "Go Standard Library" || stdlibEntry.License != "BSD-3-Clause" {
		t.Fatalf("unexpected stdlib entry: %+v", stdlibEntry)
	}
	if stdlibEntry.Version == "" || len(stdlibEntry.Texts) == 0 {
		t.Fatalf("expected non-empty Version and Texts in stdlib entry: %+v", stdlibEntry)
	}

	fallback, err := checkGoStdlibWith("go1.27.4", t.TempDir())
	if err != nil {
		t.Fatalf("checkGoStdlibWith() fallback failed: %v", err)
	}
	if fallback.License != "BSD-3-Clause" || fallback.Version != "go1.27.4" {
		t.Fatalf("unexpected fallback stdlib entry: %+v", fallback)
	}
	if len(fallback.Texts) == 0 || !strings.Contains(fallback.Texts[0], "go1.27.4") || !strings.Contains(fallback.Texts[0], "BSD-3-Clause") {
		t.Fatalf("expected fallback text to reference Go version and BSD-3-Clause, got: %+v", fallback.Texts)
	}

	entries, err := audit(filepath.Join("..", ".."), false)
	if err != nil {
		t.Fatalf("audit() failed: %v", err)
	}
	foundStdlib := false
	for _, e := range entries {
		if e.Category == "Go Standard Library" && e.Name == "Go Standard Library" && e.License == "BSD-3-Clause" {
			foundStdlib = true
			break
		}
	}
	if !foundStdlib {
		t.Fatalf("audit() entries missing Go Standard Library BSD-3-Clause attribution")
	}

	rendered := renderThirdPartyLicenses(entries)
	if !strings.Contains(rendered, "Component: Go Standard Library") || !strings.Contains(rendered, "Category:  Go Standard Library") {
		t.Fatalf("rendered THIRD_PARTY_LICENSES missing Go Standard Library section")
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
