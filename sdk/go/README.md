# Go SDK for okx-mcp plugins

**English** · [Français](README.fr.md)

The module `github.com/atam84/okx-mcp/sdk/go` provides package `plugin` for protocol 1.0. It handles one JSON request and response over standard streams. It has no OKX client, API credentials or trading functions. The same plugin works in RO and RW.

## Connect a module

For a plugin under `plugins/<id>/`, add these directives to its `go.mod` with Go 1.26 or later. The local replacement lets you build inside this repository without publishing the SDK.

```go
require github.com/atam84/okx-mcp/sdk/go v0.0.0
replace github.com/atam84/okx-mcp/sdk/go => ../../sdk/go
```

## Implement and test

1. Define typed input and output objects and a handler with the signature `func(I) (O, error)`. Validate required fields and business rules. The core validates manifest schemas separately.
2. Call `plugin.Main("my-id", analyze)` from `main`. The identifier must match the manifest. Reserve stdout for the response. Use `plugin.Handle` with an in-memory reader and writer for tests.
3. End input with EOF. The entire request is limited to 256 KiB, the response to 1 MiB and JSON nesting to 64 levels. Invalid requests and failed writes are transport errors. The SDK masks internal details when a handler returns an application error. To name the rejected field, return `plugin.Invalid("timestamp_required", "theses[%d].at", i)`: the reply carries the path and the snake_case rule, never the message or input values. A path or rule outside the allowed pattern falls back to the generic error.
4. Import the `plugintest` subpackage and call `plugintest.Check(t, "my-id", analyze, input, expected)`. It verifies a JSON round trip and rejects wrong IDs, unsupported protocols, duplicate keys and concatenated documents. Add tests for your own calculation.

The plugin never opens okx-mcp's SQLite files: the core reads them and passes on what the manifest declares. [Choose where the data comes from](../../README.md#choose-where-the-data-comes-from) before writing the handler: `plugin.Main` for data sent by the caller, `plugin.MainMarket` for candles, tickers, news and unlocks, `plugin.MainDetector` for the watch.

A [detector plugin](../../README.md#detector-plugins) for the watch list declares the capability `watch-detector` and calls `plugin.MainDetector("my-id", detect)` with `func(plugin.Watch, P) (plugin.DetectorOutput, error)`: the pass arrives in `plugin.Watch` and its parameters are decoded into your type `P`, which refuses unknown fields. Test it with `plugintest.RunDetector`; see [tier-ladder-detector](../../plugins/tier-ladder-detector/main.go).

Run `go test -race ./...` and `go vet ./...` from this directory and each plugin directory. See the [working example](../../plugins/count-samples/main.go), [tests](../../plugins/count-samples/main_test.go), [plugin tutorial](../../README.md#create-a-go-plugin) and [executable protocol](../../README.md#executable-protocol).

This module uses the [MIT license](LICENSE) of okx-mcp.
