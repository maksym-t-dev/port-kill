// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"unicode"
)

var allowedGoLicenses = map[string]bool{
	"MIT":              true,
	"BSD-2-Clause":     true,
	"BSD-3-Clause":     true,
	"ISC":              true,
	"Apache-2.0":       true,
	"MPL-2.0":          true,
	"Zlib":             true,
	"CC0-1.0":          true,
	"Unlicense":        true,
	"GPL-3.0-only":     true,
	"GPL-3.0-or-later": true,
}

var allowedNpmRuntimeLicenses = map[string]bool{
	"MIT":          true,
	"ISC":          true,
	"BSD-2-Clause": true,
	"BSD-3-Clause": true,
	"Apache-2.0":   true,
	"0BSD":         true,
}

type goModule struct {
	Path    string
	Version string
}

type licenseEntry struct {
	Category string
	Name     string
	Version  string
	License  string
	Texts    []string
}

type packageJSON struct {
	License string `json:"license"`
	Author  any    `json:"author"`
}

type packageLock struct {
	Packages map[string]lockPackage `json:"packages"`
}

type lockPackage struct {
	Version string `json:"version"`
	License string `json:"license"`
	Dev     bool   `json:"dev"`
}

var emailRe = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`)

func main() {
	var (
		rootDir            string
		doCheck            bool
		outPath            string
		requireNodeModules bool
	)
	flag.StringVar(&rootDir, "root", ".", "repository root directory")
	flag.BoolVar(&doCheck, "check", false, "verify repository, Go module, and frontend runtime licenses")
	flag.StringVar(&outPath, "out", "", "write combined THIRD_PARTY_LICENSES file to this path")
	flag.BoolVar(&requireNodeModules, "require-node-modules", false, "require frontend/node_modules license files for runtime dependencies")
	flag.Parse()

	if !doCheck && outPath == "" {
		doCheck = true
	}
	if outPath != "" {
		requireNodeModules = true
	}

	entries, err := audit(rootDir, requireNodeModules)
	if err != nil {
		fmt.Fprintf(os.Stderr, "license check failed: %v\n", err)
		os.Exit(1)
	}

	if outPath != "" {
		rendered := renderThirdPartyLicenses(entries)
		target := outPath
		if !filepath.IsAbs(target) {
			target = filepath.Join(rootDir, target)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "create output directory: %v\n", err)
			os.Exit(1)
		}
		if err := os.WriteFile(target, []byte(rendered), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "write %s: %v\n", target, err)
			os.Exit(1)
		}
		fmt.Printf("Wrote %d third-party license entries to %s\n", len(entries), outPath)
	}

	if doCheck {
		fmt.Printf("License check passed (%d third-party components verified).\n", len(entries))
	}
}

func audit(rootDir string, requireNodeModules bool) ([]licenseEntry, error) {
	if err := checkRepoFiles(rootDir); err != nil {
		return nil, err
	}

	goEntries, err := checkGoModules(rootDir)
	if err != nil {
		return nil, err
	}

	stdlibEntry, err := checkGoStdlib()
	if err != nil {
		return nil, err
	}

	npmEntries, err := checkFrontendRuntime(rootDir, requireNodeModules)
	if err != nil {
		return nil, err
	}

	all := make([]licenseEntry, 0, len(goEntries)+1+len(npmEntries))
	all = append(all, goEntries...)
	all = append(all, stdlibEntry)
	all = append(all, npmEntries...)
	sort.Slice(all, func(i, j int) bool {
		if all[i].Category != all[j].Category {
			return all[i].Category < all[j].Category
		}
		if all[i].Name != all[j].Name {
			return all[i].Name < all[j].Name
		}
		return all[i].Version < all[j].Version
	})
	return all, nil
}

func checkRepoFiles(rootDir string) error {
	licenseBytes, err := os.ReadFile(filepath.Join(rootDir, "LICENSE"))
	if err != nil {
		return fmt.Errorf("read LICENSE: %w", err)
	}
	licenseText := string(licenseBytes)
	if !strings.Contains(licenseText, "GNU GENERAL PUBLIC LICENSE") || !strings.Contains(licenseText, "Version 3, 29 June 2007") {
		return errors.New("LICENSE must contain official GNU GENERAL PUBLIC LICENSE Version 3, 29 June 2007")
	}
	if got := classifyLicenseText(licenseText); got != "GPL-3.0-only" {
		return fmt.Errorf("LICENSE must classify as GPL-3.0-only, got %q", got)
	}

	noticeBytes, err := os.ReadFile(filepath.Join(rootDir, "NOTICE"))
	if err != nil {
		return fmt.Errorf("read NOTICE: %w", err)
	}
	noticeText := string(noticeBytes)
	if !strings.Contains(noticeText, "GPL-3.0-only") || !strings.Contains(noticeText, "https://github.com/maksym-t-dev/port-kill") {
		return errors.New("NOTICE must reference GPL-3.0-only and https://github.com/maksym-t-dev/port-kill")
	}

	contribBytes, err := os.ReadFile(filepath.Join(rootDir, "CONTRIBUTING.md"))
	if err != nil {
		return fmt.Errorf("read CONTRIBUTING.md: %w", err)
	}
	if !strings.Contains(string(contribBytes), "GPL-3.0-only") {
		return errors.New("CONTRIBUTING.md must reference GPL-3.0-only")
	}

	pkgBytes, err := os.ReadFile(filepath.Join(rootDir, "frontend", "package.json"))
	if err != nil {
		return fmt.Errorf("read frontend/package.json: %w", err)
	}
	var pkg packageJSON
	if err := json.Unmarshal(pkgBytes, &pkg); err != nil {
		return fmt.Errorf("parse frontend/package.json: %w", err)
	}
	if pkg.License != "GPL-3.0-only" {
		return fmt.Errorf("frontend/package.json license must be GPL-3.0-only, got %q", pkg.License)
	}

	privacyPaths := []string{
		"LICENSE",
		"NOTICE",
		"CONTRIBUTING.md",
		"README.md",
		filepath.Join("internal", "buildinfo", "buildinfo.go"),
		filepath.Join("frontend", "package.json"),
	}
	for _, rel := range privacyPaths {
		raw, err := os.ReadFile(filepath.Join(rootDir, rel))
		if err != nil {
			return fmt.Errorf("read %s for privacy check: %w", rel, err)
		}
		s := string(raw)
		if emailRe.MatchString(s) {
			return fmt.Errorf("privacy violation: unexpected email address found in %s", rel)
		}
	}

	return checkSPDXHeaders(rootDir)
}

func checkSPDXHeaders(rootDir string) error {
	var missing []string
	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != rootDir {
				switch d.Name() {
				case ".git", "node_modules", "dist", "build":
					return filepath.SkipDir
				}
			}
			return nil
		}

		switch strings.ToLower(filepath.Ext(d.Name())) {
		case ".go", ".ts", ".tsx", ".mjs":
		default:
			return nil
		}

		ok, err := hasSPDXHeader(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		if !ok {
			rel, relErr := filepath.Rel(rootDir, path)
			if relErr != nil {
				rel = path
			}
			missing = append(missing, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("walk %s for SPDX headers: %w", rootDir, err)
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("missing SPDX-License-Identifier: GPL-3.0-only header in first 15 lines of %d file(s): %s", len(missing), strings.Join(missing, ", "))
	}
	return nil
}

func hasSPDXHeader(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	r := bufio.NewReader(f)
	for lineNum := 0; lineNum < 15; lineNum++ {
		line, err := r.ReadString('\n')
		if strings.Contains(line, "SPDX-License-Identifier: GPL-3.0-only") {
			return true, nil
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return false, err
		}
	}
	return false, nil
}

func checkGoModules(rootDir string) ([]licenseEntry, error) {
	goModBytes, err := os.ReadFile(filepath.Join(rootDir, "go.mod"))
	if err != nil {
		return nil, fmt.Errorf("read go.mod: %w", err)
	}
	mods, err := parseGoModRequires(string(goModBytes))
	if err != nil {
		return nil, err
	}
	modCache, err := resolveGoModCache()
	if err != nil {
		return nil, err
	}

	var entries []licenseEntry
	for _, mod := range mods {
		dir, err := ensureWithinDir(modCache, filepath.Join(modCache, encodeModulePath(mod.Path)+"@"+mod.Version))
		if err != nil {
			return nil, fmt.Errorf("Go module %s@%s path invalid: %w", mod.Path, mod.Version, err)
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("Go module %s@%s not found in GOMODCACHE (%s); run `go mod download` first", mod.Path, mod.Version, dir)
		}

		licFiles, noticeFiles, err := findRootLegalFiles(dir)
		if err != nil {
			return nil, fmt.Errorf("scan %s@%s: %w", mod.Path, mod.Version, err)
		}

		var detected string
		var texts []string

		if len(licFiles) == 0 {
			if mod.Path == "github.com/mattn/go-localereader" && mod.Version == "v0.0.1" {
				readmeBytes, err := os.ReadFile(filepath.Join(dir, "README.md"))
				if err != nil {
					return nil, fmt.Errorf("read fallback README.md for %s@%s: %w", mod.Path, mod.Version, err)
				}
				readmeStr := string(readmeBytes)
				if !strings.Contains(readmeStr, "## License") || !strings.Contains(readmeStr, "MIT") {
					return nil, fmt.Errorf("%s@%s missing MIT license marker in README.md", mod.Path, mod.Version)
				}
				detected = "MIT"
				texts = append(texts, "MIT License (declared in github.com/mattn/go-localereader@v0.0.1 README.md)\nAuthor: Yasuhiro Matsumoto (a.k.a. mattn)")
			} else {
				return nil, fmt.Errorf("Go module %s@%s has no LICENSE file", mod.Path, mod.Version)
			}
		} else {
			for _, lf := range licFiles {
				raw, err := os.ReadFile(lf)
				if err != nil {
					return nil, fmt.Errorf("read %s: %w", lf, err)
				}
				txt := strings.TrimSpace(string(raw))
				if detected == "" {
					detected = classifyLicenseText(txt)
				}
				texts = append(texts, txt)
			}
		}

		if !allowedGoLicenses[detected] {
			return nil, fmt.Errorf("Go module %s@%s has unsupported or unknown license %q", mod.Path, mod.Version, detected)
		}

		for _, nf := range noticeFiles {
			raw, err := os.ReadFile(nf)
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", nf, err)
			}
			if trimmed := strings.TrimSpace(string(raw)); trimmed != "" {
				texts = append(texts, "NOTICE:\n"+trimmed)
			}
		}

		if detected == "MPL-2.0" {
			if err := checkMPL20Compatibility(mod.Path, mod.Version, texts); err != nil {
				return nil, err
			}
		}

		entries = append(entries, licenseEntry{
			Category: "Go Module",
			Name:     mod.Path,
			Version:  mod.Version,
			License:  detected,
			Texts:    texts,
		})

		if mod.Path == "github.com/jchv/go-webview2" {
			sdkPath := filepath.Join(dir, "webviewloader", "sdk", "LICENSE.txt")
			sdkBytes, err := os.ReadFile(sdkPath)
			if err != nil {
				return nil, fmt.Errorf("read embedded WebView2 SDK license (%s): %w", sdkPath, err)
			}
			sdkTxt := strings.TrimSpace(string(sdkBytes))
			sdkLic := classifyLicenseText(sdkTxt)
			if !allowedGoLicenses[sdkLic] {
				return nil, fmt.Errorf("embedded WebView2 SDK has unsupported license %q", sdkLic)
			}
			entries = append(entries, licenseEntry{
				Category: "Embedded Native SDK",
				Name:     "Microsoft WebView2 SDK (WebView2Loader.dll via go-webview2)",
				Version:  mod.Version,
				License:  sdkLic,
				Texts:    []string{sdkTxt},
			})
		}
	}

	return entries, nil
}

var mplExhibitBTemplateRe = regexp.MustCompile(`exhibit b - "incompatible with secondary licenses" notice\s*(?:[-*=~]+\s*)?this source code form is "incompatible with secondary licenses", as defined by the mozilla public license, v\. 2\.0\.`)

func checkMPL20Compatibility(modPath, modVersion string, texts []string) error {
	for _, txt := range texts {
		if hasMPL20ExhibitB(txt) {
			return fmt.Errorf("Go module %s@%s uses MPL-2.0 Exhibit B (incompatible with secondary licenses), which is incompatible with GPL-3.0-only", modPath, modVersion)
		}
	}
	return nil
}

func hasMPL20ExhibitB(txt string) bool {
	norm := strings.ToLower(strings.Join(strings.Fields(txt), " "))
	if !strings.Contains(norm, "incompatible with secondary licenses") {
		return false
	}
	// Verbatim MPL-2.0 license texts mention "Incompatible With Secondary Licenses" in
	// Section 1.5 (definition), Section 3.3 (negation), and the Exhibit B template at the end.
	// Strip only those verbatim clauses when inspecting a full MPL-2.0 text so standard
	// MPL-2.0 LICENSE files are accepted while actual Exhibit B notices are rejected.
	if strings.Contains(norm, "1. definitions") && strings.Contains(norm, "10. versions of the license") {
		norm = strings.ReplaceAll(norm, `1.5. "incompatible with secondary licenses" means`, "")
		norm = strings.ReplaceAll(norm, "is not incompatible with secondary licenses", "")
		if strings.Contains(norm, "exhibit a - source code form license notice") {
			norm = mplExhibitBTemplateRe.ReplaceAllString(norm, "")
		}
	}
	return strings.Contains(norm, "incompatible with secondary licenses")
}

func checkGoStdlib() (licenseEntry, error) {
	goVer := ""
	if out, err := exec.Command("go", "env", "GOVERSION").Output(); err == nil {
		goVer = strings.TrimSpace(string(out))
	}
	if goVer == "" {
		goVer = runtime.Version()
	}

	goroot := strings.TrimSpace(os.Getenv("GOROOT"))
	if goroot == "" {
		if out, err := exec.Command("go", "env", "GOROOT").Output(); err == nil {
			goroot = strings.TrimSpace(string(out))
		}
	}
	if goroot == "" {
		goroot = runtime.GOROOT()
	}

	return checkGoStdlibWith(goVer, goroot)
}

func checkGoStdlibWith(goVer, goroot string) (licenseEntry, error) {
	if goVer == "" {
		goVer = runtime.Version()
	}

	var texts []string
	if goroot != "" {
		licPath := filepath.Join(goroot, "LICENSE")
		raw, err := os.ReadFile(licPath)
		if err == nil {
			txt := strings.TrimSpace(string(raw))
			if cls := classifyLicenseText(txt); cls != "BSD-3-Clause" {
				return licenseEntry{}, fmt.Errorf("Go standard library LICENSE (%s) classified as %q, expected BSD-3-Clause", licPath, cls)
			}
			texts = []string{txt}
		} else if !errors.Is(err, os.ErrNotExist) {
			return licenseEntry{}, fmt.Errorf("read Go standard library LICENSE (%s): %w", licPath, err)
		}
	}

	if len(texts) == 0 {
		texts = []string{
			fmt.Sprintf("Go Standard Library (%s)\nCopyright 2009 The Go Authors.\nLicensed under the BSD-3-Clause license (https://go.dev/LICENSE).", goVer),
		}
	}

	return licenseEntry{
		Category: "Go Standard Library",
		Name:     "Go Standard Library",
		Version:  goVer,
		License:  "BSD-3-Clause",
		Texts:    texts,
	}, nil
}

func checkFrontendRuntime(rootDir string, requireNodeModules bool) ([]licenseEntry, error) {
	lockPath := filepath.Join(rootDir, "frontend", "package-lock.json")
	lockBytes, err := os.ReadFile(lockPath)
	if err != nil {
		return nil, fmt.Errorf("read frontend/package-lock.json: %w", err)
	}
	var lock packageLock
	if err := json.Unmarshal(lockBytes, &lock); err != nil {
		return nil, fmt.Errorf("parse frontend/package-lock.json: %w", err)
	}

	nodeModulesDir := filepath.Join(rootDir, "frontend", "node_modules")
	var entries []licenseEntry
	for pkgKey, pkg := range lock.Packages {
		if !strings.HasPrefix(pkgKey, "node_modules/") || pkg.Dev {
			continue
		}
		if strings.Contains(pkgKey, "\\") {
			return nil, fmt.Errorf("frontend runtime package key %q contains invalid backslash", pkgKey)
		}
		for _, seg := range strings.Split(pkgKey, "/") {
			if seg == ".." {
				return nil, fmt.Errorf("frontend runtime package key %q contains invalid path traversal segment", pkgKey)
			}
		}
		if !allowedNpmRuntimeLicenses[pkg.License] {
			return nil, fmt.Errorf("frontend runtime package %s@%s has unsupported license %q", pkgKey, pkg.Version, pkg.License)
		}

		pkgName := strings.TrimPrefix(pkgKey, "node_modules/")
		var texts []string

		if requireNodeModules {
			pkgDir, err := ensureWithinDir(nodeModulesDir, filepath.Join(rootDir, "frontend", filepath.FromSlash(pkgKey)))
			if err != nil {
				return nil, fmt.Errorf("frontend runtime package %s@%s path invalid: %w", pkgName, pkg.Version, err)
			}
			licFiles, noticeFiles, err := findRootLegalFiles(pkgDir)
			if err != nil {
				return nil, fmt.Errorf("scan frontend package %s: %w", pkgName, err)
			}
			if len(licFiles) == 0 {
				return nil, fmt.Errorf("frontend runtime package %s@%s missing LICENSE file in %s", pkgName, pkg.Version, pkgDir)
			}
			for _, lf := range licFiles {
				raw, err := os.ReadFile(lf)
				if err != nil {
					return nil, fmt.Errorf("read %s: %w", lf, err)
				}
				txt := strings.TrimSpace(string(raw))
				if cls := classifyLicenseText(txt); !allowedNpmRuntimeLicenses[cls] && cls != pkg.License {
					return nil, fmt.Errorf("frontend runtime package %s@%s LICENSE text classified as %q (expected %q)", pkgName, pkg.Version, cls, pkg.License)
				}
				texts = append(texts, txt)
			}
			for _, nf := range noticeFiles {
				raw, err := os.ReadFile(nf)
				if err != nil {
					return nil, fmt.Errorf("read %s: %w", nf, err)
				}
				if trimmed := strings.TrimSpace(string(raw)); trimmed != "" {
					texts = append(texts, "NOTICE:\n"+trimmed)
				}
			}
		}

		entries = append(entries, licenseEntry{
			Category: "Frontend Runtime (npm)",
			Name:     pkgName,
			Version:  pkg.Version,
			License:  pkg.License,
			Texts:    texts,
		})
	}

	if len(entries) == 0 {
		return nil, errors.New("no frontend runtime packages found in frontend/package-lock.json")
	}

	return entries, nil
}

func parseGoModRequires(content string) ([]goModule, error) {
	var mods []goModule
	seen := make(map[string]bool)
	inRequireBlock := false

	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "require (") {
			inRequireBlock = true
			continue
		}
		if inRequireBlock && line == ")" {
			inRequireBlock = false
			continue
		}

		var fields []string
		if inRequireBlock {
			fields = strings.Fields(line)
		} else if strings.HasPrefix(line, "require ") {
			fields = strings.Fields(strings.TrimPrefix(line, "require "))
		} else {
			continue
		}

		if len(fields) < 2 {
			continue
		}
		key := fields[0] + "@" + fields[1]
		if seen[key] {
			continue
		}
		seen[key] = true
		mods = append(mods, goModule{Path: fields[0], Version: fields[1]})
	}

	if len(mods) == 0 {
		return nil, errors.New("no require modules parsed from go.mod")
	}
	return mods, nil
}

func resolveGoModCache() (string, error) {
	if env := strings.TrimSpace(os.Getenv("GOMODCACHE")); env != "" {
		return env, nil
	}
	out, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		return "", fmt.Errorf("resolve GOMODCACHE: %w", err)
	}
	cache := strings.TrimSpace(string(out))
	if cache == "" {
		return "", errors.New("GOMODCACHE is empty")
	}
	return cache, nil
}

func encodeModulePath(modPath string) string {
	var b strings.Builder
	for _, r := range modPath {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			b.WriteRune(unicode.ToLower(r))
		} else if r == '/' {
			b.WriteRune(filepath.Separator)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func ensureWithinDir(baseDir, targetPath string) (string, error) {
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("resolve base directory %q: %w", baseDir, err)
	}
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return "", fmt.Errorf("resolve target path %q: %w", targetPath, err)
	}
	absBase = filepath.Clean(absBase)
	absTarget = filepath.Clean(absTarget)

	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return "", fmt.Errorf("path %q is outside %q: %w", targetPath, baseDir, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path traversal rejected: %q resolves outside %q", targetPath, baseDir)
	}
	return absTarget, nil
}

func findRootLegalFiles(dir string) (licenses []string, notices []string, err error) {
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, item := range items {
		if item.IsDir() || item.Type()&fs.ModeSymlink != 0 {
			continue
		}
		upper := strings.ToUpper(item.Name())
		full := filepath.Join(dir, item.Name())
		switch {
		case strings.HasPrefix(upper, "LICENSE"), strings.HasPrefix(upper, "LICENCE"), strings.HasPrefix(upper, "COPYING"):
			licenses = append(licenses, full)
		case strings.HasPrefix(upper, "NOTICE"):
			notices = append(notices, full)
		}
	}
	sort.Strings(licenses)
	sort.Strings(notices)
	return licenses, notices, nil
}

func stripFSFHowToApply(norm string) string {
	if idx := strings.Index(norm, "how to apply these terms to your new programs"); idx >= 0 {
		return norm[:idx]
	}
	return norm
}

func containsAny(s string, substrs ...string) bool {
	for _, sub := range substrs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func classifyLicenseText(text string) string {
	norm := strings.ToLower(strings.Join(strings.Fields(text), " "))
	switch {
	case strings.Contains(norm, "gnu general public license") && strings.Contains(norm, "version 3, 29 june 2007"):
		grantScope := stripFSFHowToApply(norm)
		if containsAny(grantScope,
			"either version 3 of the license, or (at your option) any later version",
			"version 3 of the license, or (at your option) any later version",
			"version 3 of the license, or any later version",
		) {
			return "GPL-3.0-or-later"
		}
		return "GPL-3.0-only"
	case strings.Contains(norm, "gnu general public license") && strings.Contains(norm, "version 2, june 1991"):
		grantScope := stripFSFHowToApply(norm)
		if containsAny(grantScope,
			"either version 2 of the license, or (at your option) any later version",
			"version 2 of the license, or (at your option) any later version",
			"version 2 of the license, or any later version",
		) {
			return "GPL-2.0-or-later"
		}
		return "GPL-2.0-only"
	case strings.Contains(norm, "apache license") && strings.Contains(norm, "version 2.0"):
		return "Apache-2.0"
	case strings.Contains(norm, "mozilla public license") && strings.Contains(norm, "version 2.0"):
		return "MPL-2.0"
	case strings.Contains(norm, "permission to use, copy, modify, and/or distribute this software for any purpose with or without fee is hereby granted"):
		return "ISC"
	case strings.Contains(norm, "permission is hereby granted, free of charge, to any person obtaining a copy") &&
		strings.Contains(norm, "without restriction"):
		return "MIT"
	case strings.Contains(norm, "redistribution and use in source and binary forms") &&
		strings.Contains(norm, "must retain the above copyright notice") &&
		strings.Contains(norm, "must reproduce the above copyright notice"):
		if strings.Contains(norm, "all advertising materials mentioning features") {
			return "BSD-4-Clause"
		}
		if strings.Contains(norm, "endorse or promote products derived") || strings.Contains(norm, "prior written permission") {
			return "BSD-3-Clause"
		}
		return "BSD-2-Clause"
	case strings.Contains(norm, "zlib/libpng") || strings.Contains(norm, "acknowledgment in the product documentation would be appreciated"):
		return "Zlib"
	case strings.Contains(norm, "cc0 1.0 universal"):
		return "CC0-1.0"
	case strings.Contains(norm, "this is free and unencumbered software released into the public domain"):
		return "Unlicense"
	default:
		return "UNKNOWN"
	}
}

func renderThirdPartyLicenses(entries []licenseEntry) string {
	hasMPL := false
	for _, e := range entries {
		if e.License == "MPL-2.0" {
			hasMPL = true
			break
		}
	}

	var buf bytes.Buffer
	buf.WriteString("PortKill — Third-Party Software Notices and Licenses\n")
	buf.WriteString("Repository: https://github.com/maksym-t-dev/port-kill\n")
	buf.WriteString("PortKill License: GPL-3.0-only (see LICENSE and NOTICE)\n\n")
	buf.WriteString("This file lists third-party open-source Go modules, the Go standard library,\n")
	buf.WriteString("embedded native SDK components, and frontend runtime packages distributed in\n")
	buf.WriteString("official PortKill binary releases.\n")
	if hasMPL {
		buf.WriteString("\nMPL-2.0 Notice (Section 3.2(a) & Exhibit A):\n")
		buf.WriteString("One or more bundled components are licensed under the Mozilla Public License 2.0 (MPL-2.0).\n")
		buf.WriteString("In accordance with MPL-2.0 Section 3.2(a) and Exhibit A notices, the Source Code Form for\n")
		buf.WriteString("each MPL-2.0 component remains available under MPL-2.0 (see component entries below and\n")
		buf.WriteString("https://github.com/maksym-t-dev/port-kill), while the Larger Work is distributed under\n")
		buf.WriteString("GPL-3.0-only pursuant to MPL-2.0 Section 3.3.\n")
	}

	for _, e := range entries {
		buf.WriteString("\n")
		buf.WriteString(strings.Repeat("=", 80))
		buf.WriteString("\n")
		fmt.Fprintf(&buf, "Component: %s\n", e.Name)
		fmt.Fprintf(&buf, "Category:  %s\n", e.Category)
		if e.Version != "" {
			fmt.Fprintf(&buf, "Version:   %s\n", e.Version)
		}
		fmt.Fprintf(&buf, "License:   %s\n", e.License)
		buf.WriteString(strings.Repeat("-", 80))
		buf.WriteString("\n")
		for idx, txt := range e.Texts {
			if idx > 0 {
				buf.WriteString("\n---\n")
			}
			buf.WriteString(txt)
			buf.WriteString("\n")
		}
	}
	return buf.String()
}
