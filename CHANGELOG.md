# Changelog

## Unreleased

### Upgrade notes

- Remove `-skills-dir` and its argument from older client configurations. Install and approve the selected Go plugins locally. The 13 catalog names and JSON requests are unchanged.
- Use `go run ./examples/backtest model`, `go run ./examples/backtest dashboard` and `go run ./examples/scalping` for the standalone simulations.
- Keep `LICENSE` and `THIRD_PARTY_NOTICES.md` with the 13 adapted plugin packages.

### Build and distribution

- Validate the core, SDK and plugins in GitHub Actions. Include a CycloneDX inventory, SHA-256 checksums and build attestations with tagged releases.
- Add DEB, RPM and portable packages alongside MCPB bundles and plugin ZIPs. Test portable installation and rollback on Linux amd64.
- Use Go 1.27.5 for builds and upgrade golang.org/x/mod to v0.40.0.

### Fixes

- Return errors to the caller when `books -replay` encounters malformed input.
