# Build and test okx-mcp plugins

**English** · [Français](README.fr.md) · [Project README](../README.md#local-plugins)

Run these commands in **Bash from the repository root**, where `go.mod`, `plugins/` and `scripts/` are visible. If you are in `scripts/`, first run `cd ..`. Use the Go toolchain in [go.mod](../go.mod), `sed` and `sha256sum`. ZIP packaging also needs `unzip`. Go may download dependencies on the first build.

[Build all 14 plugins with one command](#build-all-plugins)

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

## Make a plugin available to an MCP client

1. Run `okx-mcp config paths -json` with the same configuration as the server. Find `plugins_dir` for installed packages and `plugins_file` for approvals. A server started with `-plugins-dir` overrides `OKX_PLUGINS_DIR` and the default directory.
2. Use that absolute `plugins_dir` as the second argument to `scripts/build-plugin.sh`, or copy the entire built package there. The expected layout is `<plugins_dir>/<id>/manifest.json`. Keep backups outside the scanned directory.
3. Inspect the installed package with `okx-mcp plugins doctor` and `okx-mcp plugins help ID`. Replace `ID` with its actual name. Approve trusted code with `okx-mcp plugins enable ID` and verify it with `okx-mcp plugins test ID`. A changed path or manifest requires a fresh review.
4. Call `refresh_plugins` and `list_plugins` in the MCP client, or restart the server. See [approval and execution](../README.md#approval-and-execution).

Optional example with `jq` and an installed `okx-mcp` CLI. This adds `weekly-performance-digest` to the directory configured for that CLI without approving it. Check the path shown by `okx-mcp config paths -json` before proceeding.

```bash
(
  set -eu
  parent=$(okx-mcp config paths -json | jq -er '.plugins_dir')
  scripts/build-plugin.sh weekly-performance-digest "$parent"
  okx-mcp plugins validate weekly-performance-digest
  okx-mcp plugins list
)
```

## Build all plugins

[`build-all-plugins.sh`](build-all-plugins.sh) discovers each `plugins/*/go.mod` and calls `build-plugin.sh` for each module. Run it from the repository root with no arguments to build all 14 packages for the current platform under `build/all-plugins/`.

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

To build all 14 plugins for Windows ARM64, use a separate destination. Verify the packages on the target system.

```bash
GOOS=windows GOARCH=arm64 scripts/build-all-plugins.sh "$PWD/build/windows-arm64"
```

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
