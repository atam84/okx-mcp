# Deploy okx-mcp and manage its plugins

**English** · [Français](README.fr.md) · [Project README](../README.md#installation)

Run these commands in **Bash from the repository root**, where `go.mod`, `plugins/` and `scripts/` are visible. If you are in `scripts/`, first run `cd ..`. Use the Go toolchain in [go.mod](../go.mod). Deployment needs `tar` and either `sha256sum` or `shasum`. Plugin builds use `sed` and `sha256sum`. ZIP packaging also needs `unzip`. Go may download dependencies on the first build.

[Deploy okx-mcp from source](#deploy-okx-mcp-from-source) · [Build all plugins with one command](#build-all-plugins) · [Install the built plugins](#install-the-built-plugins)

## Portable releases

From 1.0.1-beta, extract one authenticated `tar.gz` or ZIP for your operating system and CPU. The core is under `okx-mcp/bin/`. All plugin folders are siblings under `okx-mcp/plugins/`. Older 1.0.0-beta.1 downloads have one ZIP per plugin. See the [installation guide](../README.md#installation) for checksum verification, selection and rollback.

The following preview runs inside the extracted directory on Linux or macOS. The installer requires no Go toolchain. Use a new directory for the first install.

```bash
./install.sh --all --prefix "$HOME/okx-portable" --dry-run
./install.sh --plugins count-samples,technical-analyst --prefix "$HOME/okx-portable" --dry-run
```

On Windows, extract into a new folder, use `bin\okx-mcp.exe` and point `OKX_PLUGINS_DIR` at the absolute `plugins` path. Keep the previous extracted folder for rollback.

## Deploy okx-mcp from source

[`deploy.sh`](deploy.sh) builds the server from the current checkout, including local changes. It supports Linux and macOS on amd64 and arm64. Use a trusted checkout. The preview builds a temporary executable, checks its version and plugin help, and shows the destination (default `~/.local/bin/okx-mcp`) without creating the target directory.

```bash
scripts/deploy.sh --dry-run
```

To replace the shared executable after checking the preview, run the following commands. Point the relevant MCP clients at the same absolute path and restart them manually.

```bash
scripts/deploy.sh
"$HOME/.local/bin/okx-mcp" --version
"$HOME/.local/bin/okx-mcp" help plugins
```

The script creates a temporary local archive and uses [`install.sh`](install.sh) to verify its checksum and replace the executable. It keeps one backup named `okx-mcp.previous` in the same directory. Running it again with an identical binary preserves that backup, even when multiple revisions share a version number.

**Rollback** — if a backup exists, restoring it moves it back into place and consumes the backup. Restart the clients after restoring.

```bash
scripts/deploy.sh --rollback --dry-run
scripts/deploy.sh --rollback
```

For a different destination, add `--bin-dir "/absolute/path/bin"` to each command, including rollback. The script leaves `dist/`, RO/RW settings, credentials and approvals untouched. It starts no server. See separate instructions for [installing plugins](#install-the-built-plugins) and [installing a release](../README.md#install-a-release).

Run [`scripts/ci/test-deploy.sh`](ci/test-deploy.sh) to test deployment in a temporary home directory.

## Build one plugin

[`build-plugin.sh`](build-plugin.sh) takes exactly two arguments. **Pass the plugin ID and the absolute path of the parent directory.** The script adds the ID to the path.

```bash
scripts/build-plugin.sh count-samples "$PWD/build/local-plugins"
```

| Argument | Example | Meaning |
|---|---|---|
| 1. Plugin ID | `count-samples` | The source directory name under [plugins/](../plugins/). Use `count-samples` without the `plugins/` prefix. |
| 2. Parent directory | `"$PWD/build/local-plugins"` | The directory the CLI will scan. The script creates it if needed. The child `count-samples/` must be new. |

The result on Linux or macOS is a complete package. Windows builds use `plugin.exe`.

```text
build/local-plugins/
└── count-samples/
    ├── plugin
    ├── manifest.json
    ├── VERSION
    ├── README.md
    ├── README.fr.md
    ├── SKILL.md
    └── LICENSE
```

The script reads `VERSION` and `manifest.template.json` from the plugin sources. It compiles with CGO disabled, writes the target and executable SHA-256 into `manifest.json` and copies the guides and applicable notices. Keep these files together. The 13 adapted plugins also include `THIRD_PARTY_NOTICES.md`.

**To rebuild**, use a fresh parent directory. Repeating the first command fails with `File exists` to protect the previous package. The following example also shows how to build a second plugin for the same catalog.

```bash
mkdir -p build
out=$(mktemp -d "$PWD/build/plugins.XXXXXXXX")
scripts/build-plugin.sh count-samples "$out"
scripts/build-plugin.sh weekly-performance-digest "$out"
go run ./cmd/okx-mcp plugins list -plugins-dir "$out"
```

## Verify and run the example

After the first build, inspect the package without executing it. The following commands use the CLI from this checkout and leave the installed binary alone.

```bash
parent="$PWD/build/local-plugins"
go run ./cmd/okx-mcp plugins list -plugins-dir "$parent"
go run ./cmd/okx-mcp plugins validate count-samples -plugins-dir "$parent"
go run ./cmd/okx-mcp plugins help count-samples -plugins-dir "$parent"
```

On a matching platform, expect `Compatible` and `Valid`. A new package starts `Disabled`. Building and validating a package do not approve it.

To try the entire lifecycle with a temporary configuration, run this self-contained example. Review the [demo source](../plugins/count-samples/main.go) before approving it. Linux execution requires `/usr/bin/prlimit`. The subshell removes its temporary files when it exits.

```bash
(
  set -eu
  tmp=$(mktemp -d)
  trap 'rm -r -- "$tmp"' EXIT
  export OKX_CONFIG_DIR="$tmp/config" OKX_PLUGINS_DIR="$tmp/plugins"
  go build -o "$tmp/okx-mcp" ./cmd/okx-mcp
  scripts/build-plugin.sh count-samples "$OKX_PLUGINS_DIR"
  "$tmp/okx-mcp" plugins validate count-samples
  "$tmp/okx-mcp" plugins enable count-samples
  "$tmp/okx-mcp" plugins test count-samples
  printf '%s\n' '{"samples":[1,null,[2,3]]}' |
    "$tmp/okx-mcp" plugins run count-samples -input -
  "$tmp/okx-mcp" plugins disable count-samples
)
```

Both `test` and `run` return `{"count":3}`. The nested array counts as one item. `plugins enable` approves a local executable with your user privileges. It does not enable trading or require OKX credentials. For an automated check that also verifies rejection before approval, run [`scripts/test-plugin.sh`](test-plugin.sh).

## Build all plugins

[`build-all-plugins.sh`](build-all-plugins.sh) discovers each `plugins/*/go.mod` and calls `build-plugin.sh` for each module. Run it from the repository root with no arguments to build all packages for the current platform under `build/all-plugins/`.

```bash
scripts/build-all-plugins.sh
go run ./cmd/okx-mcp plugins list -plugins-dir "$PWD/build/all-plugins"
```

Each package has its own directory, for example `build/all-plugins/count-samples/`. New plugins start `Disabled`. The script never executes plugins or changes approvals.

**To rebuild or choose a destination**, pass one argument, the absolute parent directory. The script checks for conflicts before building. It stops if a plugin directory already exists. If any compilation fails, the batch stays out of the destination.

```bash
(
  set -eu
  mkdir -p build
  out=$(mktemp -d "$PWD/build/all-plugins.XXXXXXXX")
  scripts/build-all-plugins.sh "$out"
  go run ./cmd/okx-mcp plugins doctor -plugins-dir "$out"
)
```

To build all plugins for Windows ARM64, use a separate destination. Verify the packages on the target system.

```bash
GOOS=windows GOARCH=arm64 scripts/build-all-plugins.sh "$PWD/build/windows-arm64"
```

## Install the built plugins

From the repository root, use [`install-all-plugins.sh`](install-all-plugins.sh) after [building the plugins](#build-all-plugins). If `build/all-plugins/` already contains packages for this machine, go straight to the preview. The script uses Go and the CLI from this checkout. It leaves the installed binary untouched.

```bash
go run ./cmd/okx-mcp config paths -json
scripts/install-all-plugins.sh --dry-run
```

Check `plugins_dir` and `plugins_file` using the same configuration as the MCP server. On Linux the destination is usually `~/.local/share/okx-mcp/plugins/`. Override it with `--plugins-dir` or set `OKX_PLUGINS_DIR`. The flag takes precedence. Use `--from` to change the source. Both paths must be absolute.

**Install the whole batch** after checking the paths and the origin of the packages.

```bash
scripts/install-all-plugins.sh
go run ./cmd/okx-mcp plugins doctor
go run ./cmd/okx-mcp plugins list
```

**To install just one plugin**, use these two commands instead of installing the batch. Pass the parent of `count-samples/` to `-from`.

```bash
go run ./cmd/okx-mcp plugins install count-samples -from "$PWD/build/all-plugins" -dry-run
go run ./cmd/okx-mcp plugins install count-samples -from "$PWD/build/all-plugins"
```

Installation checks manifests, executable digests, schemas and compatibility. With `--json`, each `action` is `install` (new disabled package), `unchanged` (matching manifest and executable) or `different` (local package kept even if versions match). Invalid packages or conflicting paths block the batch. Existing approvals are preserved. If a removed package still has a matching approval, review its ID and revoke that approval with `plugins disable ID` before retrying.

## Make a plugin available to an MCP client

The server must support plugins. If `okx-mcp help plugins` fails, use the checkout’s CLI for verification and update the server before asking it to load plugins.

1. Inspect the installed package with `okx-mcp plugins doctor` and `okx-mcp plugins help ID`. Replace `ID` with its actual name. Approve trusted code with `okx-mcp plugins enable ID` and verify it with `okx-mcp plugins test ID`. A changed path or manifest requires a fresh review.
2. Call `refresh_plugins` and `list_plugins` in the MCP client, or restart the server. See [approval and execution](../README.md#approval-and-execution).

## Create ZIPs for one plugin

For distribution, [`package-plugin.sh`](package-plugin.sh) runs the module tests and `go vet`, then builds six ZIPs for Linux, macOS and Windows on amd64 and arm64. **Its second argument is the new output directory itself.** The script creates it and places the ZIPs and `SHA256SUMS` directly inside.

```bash
(
  set -eu
  mkdir -p build
  out=$(mktemp -d "$PWD/build/release.XXXXXXXX")
  scripts/package-plugin.sh count-samples "$out/archives"
  cd "$out/archives"
  sha256sum -c SHA256SUMS
  unzip -l count-samples-*-linux-amd64.zip
)
```

An archive already contains the plugin ID directory. After checking its origin and digest, extract only the matching ZIP into `plugins_dir`. Avoid adding a second ID directory.

## Troubleshooting

| Symptom | What to check |
|---|---|
| `Usage: scripts/build-plugin.sh …` | Supply both arguments. Use `"$PWD/build/local-plugins"` for an absolute path. IDs start with a lowercase letter and contain up to 63 lowercase letters, digits or hyphens. |
| `No such file or directory` | Check the source ID with `ls plugins`. Keep the [Go SDK](../sdk/go/README.md) in the checkout. |
| Empty catalog | Pass the parent to `-plugins-dir`. Pointing it at the source tree or the package itself misses the expected layout. |
| `Incompatible` | Compare `go env GOOS GOARCH`, the manifest platform, the protocol and the core version shown by `plugins list`. |
| `Disabled` after a rebuild | Review the installed package and approve that exact copy. A checksum alone does not establish who built it. |

## Other scripts

| Script | Purpose |
|---|---|
| [build.sh](build.sh) | Build the core for six targets. Moves an existing `dist/` under `build/previous-*/`. |
| [package-mcpb.sh](package-mcpb.sh) | Use the core binaries in `dist/`, Bash 4+, Node.js and npx to create four desktop extensions. |
| [install.sh](install.sh) | Install a verified portable core archive or restore the previous binary. See [installation](../README.md#installation). |
| [ci/check.sh](ci/check.sh) and [ci/modules.sh](ci/modules.sh) | Check formatting, lint, tests and module integrity, or run one command across all modules. |
| [ci/tools.sh](ci/tools.sh) | Download checksum-pinned Linux amd64 tools from [tools.lock](ci/tools.lock) into `$RUNNER_TEMP/okx-tools`. |
| [ci/package.sh](ci/package.sh) and [ci/test-install.sh](ci/test-install.sh) | Build a complete distribution in a fresh Linux amd64 checkout, then test installation and rollback in a temporary directory. See [continuous integration](../README.md#continuous-integration). |
