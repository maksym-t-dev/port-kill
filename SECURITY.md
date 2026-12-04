# Security Policy

## Supported Versions

Security fixes are applied to the `main` branch and the latest public release on [GitHub Releases](https://github.com/maksym-t-dev/port-kill/releases).

## Reporting a Vulnerability

Please **do not** report security vulnerabilities through public GitHub issues.

Instead, please report them privately by emailing:
- **Email:** `tropnikovmaksym08@gmail.com`

Include as much detail as possible (affected version, platform, reproduction steps, and potential impact). You should receive an acknowledgment within a few days, and we will coordinate a fix and disclosure timeline with you.

---

## Code Signing Policy

Free code signing provided by [SignPath.io](https://signpath.io/), certificate by [SignPath Foundation](https://signpath.org/).

### Scope
- **Signed artifacts:** Official Windows release executables (`portkill.exe` and `portkill-tray.exe`) published through [GitHub Releases](https://github.com/maksym-t-dev/port-kill/releases) once SignPath signing is enabled in the release pipeline.
- **Unsigned artifacts:** Local developer builds, pull-request artifacts, and the initial `v0.1.0` pre-onboarding release are not code-signed. SHA-256 checksums (`checksums.txt`) are published alongside all release archives.

### Build Provenance & Security Controls
- All official release binaries are built exclusively from tagged commits in the public repository `https://github.com/maksym-t-dev/port-kill` using automated GitHub Actions workflows (`.github/workflows/release.yml`).
- Maintainers never have direct access to the code-signing private key; signing keys are stored and managed inside SignPath Foundation's cloud HSM.

### Project Roles
- **Authors / Reviewers / Approvers:** `Maksym (maksym-t-dev)` (repository maintainer).
- **Privacy:** This program will not transfer any information to other networked systems unless specifically requested by the user or the person installing or operating it. (Local Docker Engine / Kubernetes metadata enrichment only queries local sockets/pipes or parses local process command lines.)

### Incident Response
If a maintainer account, release pipeline, or signed binary is suspected of compromise, publishing will be halted immediately and SignPath will be notified to revoke the affected signing certificate. Contact `tropnikovmaksym08@gmail.com` for urgent security matters.
