# Movian DevKit

A small Go command-line tool for inspecting an explicitly selected Movian endpoint. Version 0.1 implements a read-only HTTP compatibility probe, individual property reads, and a bridge to the existing Python/Bash mdev. It does not replace the Movian Plugin SDK or the runtime.

## Quick start

Requires Go 1.23 or newer to build; the native executable itself has no Go or Python runtime dependency.

```sh
go build -o mdev ./cmd/mdev
cp mdev.example.json mdev.json
./mdev doctor --config mdev.json --target local-go
./mdev probe --config mdev.json --target local-go
./mdev prop --config mdev.json --target local-go --allow-unverified global/navigators/current/currentpage/model/type
```

On Windows, build with `go build -o mdev.exe ./cmd/mdev`, copy the example with `Copy-Item mdev.example.json mdev.json`, and use `./mdev.exe` in PowerShell. Start Movian separately. If another app already owns port 42000, set the configured port to the one you independently verified belongs to your Movian session; mdev does not scan or guess.

| Command | What it does |
| --- | --- |
| `doctor --config FILE --target NAME` | Validates the selected configuration; no network request. |
| `probe --config FILE --target NAME` | Checks two navigation properties for a Movian-shaped response; emits only navigation scheme and type, not the full URL. |
| `prop --config FILE --target NAME PATH` | Verifies compatibility and configured witnesses, then reads one scalar or directory in the `global/` tree. |
| `legacy --config FILE --target NAME -- ARGS...` | Runs your explicitly configured executable with untouched arguments and standard streams. Runs in your current directory. |
| `--version` | Prints the DevKit version. |

Successful native commands emit one JSON value on stdout. Errors go to stderr; exit code 2 is usage/configuration, 1 is a failed operation, and 0 is success. Legacy preserves the delegated program's normal exit code and emits no wrapper output on normal execution. On terminal Ctrl+C, the wrapper waits for the child to handle the interrupt and finish its own cleanup. If the child instead exits due to a signal (or the Windows Ctrl+C exit status), the wrapper exits with 130. The delegated program keeps its own dependencies and side effects.

## Targets and witnesses

Use a version 1 registry and a target name on every command. Supported runtime labels are `movian6`, `m7` and `movian-go`. They describe your configuration, not a detected or attested runtime. A configured HTTP origin must be a literal IPv4 or IPv6 loopback address with an explicit port; the CLI does not follow redirects or use HTTP proxy settings. For a trusted remote target, establish your own authenticated tunnel to a loopback port and specify that local origin. Never expose Movian's control port to an untrusted network.

Optional `expected_system_name` is an exact witness at `global/app/systemname`. It can be empty in a new Movian profile; in that case configure an appropriate `expected_properties` map instead.

```json
{
  "version": 1,
  "targets": {
    "go-home": {
      "runtime": "movian-go",
      "url": "http://127.0.0.1:42000",
      "expected_properties": {
        "global/navigators/current/currentpage/model/type": "home"
      }
    }
  }
}
```

That witness only matches while the home page is active. Choose stable, non-secret properties when possible. Witnesses are hints, not authentication, and can also match another Movian instance configured the same way. The probe reports `runtime_attested: false` even when witnesses match. A property read without a configured witness needs explicit `--allow-unverified`; this flag cannot override a witness mismatch. HTTP commands have a total 5 s default timeout (`--timeout`, maximum 30 s) and a bounded response size. Explicit property reads may display private URLs or metadata; do not share that output without checking it.

For legacy bridging, specify the absolute path to an executable you trust. On POSIX this can be the existing SDK shim. On Windows use an appropriate native executable or an explicit launcher designed to call the existing tool; mdev never inserts a command shell.

```sh
./mdev legacy --config mdev.json --target m6-legacy -- run --help
```

## Compatibility and scope

- Official Movian Go **8.4.6 Linux amd64**: native probe and property reads exercised on an isolated running release; a void property, unrelated HTTP 200 HTML, and the listener's fallback port were checked.
- Movian 6 and M7: configured target types and source-level protocol assumptions only; native CLI behavior has not been verified against their running builds.
- Windows and macOS releases are cross-compiled, not run. Linux arm64 build is also cross-compiled; Android, Fire TV, Raspberry Pi, and console runtimes were not tested with this CLI.

There is no runtime launch/stop, plugin installation, reload, screenshot, STPP/MGPP, MCP, or automatic target discovery in 0.1. Use the existing mdev for its existing tasks. New capabilities should be added only after testing each runtime and platform independently.

```sh
go test ./...
go vet ./...
```

## Native port preview (0.2.0-dev.2)

This branch extends the Go binary with native runtime control, diagnostics,
STPP, GLW preview, smoke scenarios, SDK checks, and a language server. It does
not invoke Python as a fallback. The explicit `legacy` bridge stays available
for commands and flags that have not reached parity. This is a development
preview, **not** a complete replacement for the old toolchain. See
[the port ledger](docs/PYTHON-PORT.md) for commands and known differences.

### Named background sessions (0.2.0-dev.2, Unix)

```sh
mdev run --name plugin-dev --binary /checkout/movian/build.debug/movian -p /path/to/plugin page:home
mdev session --name plugin-dev
mdev stop --name plugin-dev
```

The named supervisor detaches from the shell. Its record gives the profile,
log, control descriptor and detected HTTP port. Configure subsequent HTTP
commands with that port on loopback and your own stable target witness.
The process is not considered UI-ready merely because it started.
A second live run of the same name is refused. Starting it again after
shutdown reuses the profile; explicitly add `--wipe` to replace it.
The per-user state is separate from Python mdev. An unnamed run is still
foreground and can be stopped with its printed `--socket` descriptor.

A C debug binary at `CORE/build.debug/movian` runs in the verified checkout
root regardless of the caller's directory. Use `--core CORE` for a C
binary built at a different path. A standalone Movian Go binary does not
require a checkout. The Go CLI is the intended common tool for both engines;
the SDK remains the plugin documentation and authoring layer. The old Python
implementation is frozen; still-missing parity is tracked in PYTHON-PORT.md.
