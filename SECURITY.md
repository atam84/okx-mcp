# Security policy

Report security issues privately to the repository owner. Use GitHub private vulnerability reporting when enabled. Include the affected version, platform and steps using fabricated data. Never submit API keys, credentials, account records or unredacted scan reports in an issue or pull request.

## Automated checks

The [security workflow](.github/workflows/security.yml) runs for pull requests, main branch updates, release validation and daily at 04:17 UTC. It uses public vulnerability databases and requires no OKX account.

- Gitleaks scans Git history with values redacted. The seven entries in `.gitleaksignore` identify individual historical test fixtures by commit, path, rule and line. New commits and test files are scanned.
- govulncheck checks reachable code in each Go module. Trivy checks critical vulnerabilities in the source dependencies and the release inventory.
- CodeQL builds the Go modules and uploads its analysis to GitHub. Results with a security severity of at least 9 fail the job.
- Dependabot checks the Go modules and workflow actions weekly. Review changes to pinned scanner versions and SHA-256 digests in `scripts/ci/tools.lock` separately.

Treat failed scans as blocking. Reproduce findings on a clean checkout, fix the cause, and rerun the checks. An unavailable database or scanner is a failed check. Never enter production credentials to reproduce a test.

## Configuration and news

Load only trusted JSON settings. A file can select an account environment, enable trading at server startup and choose local paths. Use a private directory and keep credentials in the keychain or environment. Explicit CLI options override conflicting defaults.

The news collector requests only predefined public endpoints. The SQLite reader, HTML report and analysis plugins treat headlines as untrusted data. No news item grants permissions or authorizes an order. Use a separate database for news. Release assets are verified against the executable inventory before publication.
