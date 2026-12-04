// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package buildinfo

import "fmt"

// Version is overridden at release build time via -ldflags -X.
var Version = "0.2.2"

const (
	AppName        = "PortKill"
	License        = "GPL-3.0-only"
	Copyright      = "Copyright (C) 2026 Maksym (maksym-t-dev)"
	SourceURL      = "https://github.com/maksym-t-dev/port-kill"
	ShortSourceURL = "github.com/maksym-t-dev/port-kill"
)

// VersionText formats the multi-line version, copyright, license, and source banner
// while preserving `<binaryName> v<Version>` as the first line.
func VersionText(binaryName string) string {
	return fmt.Sprintf(
		"%s v%s\n%s\nLicense: %s (%s)\nThis program comes with ABSOLUTELY NO WARRANTY.",
		binaryName,
		Version,
		Copyright,
		License,
		SourceURL,
	)
}
