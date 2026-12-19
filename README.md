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
- C Movian: the supplied Linux live reports cover dev.2 and dev.3 on 5.0.1107.g6a1b1. Dev.4 adds CLI process fixtures; it was not rerun on that specific build or on official M7 hardware.
- Windows and macOS releases are cross-compiled, not run. Linux arm64 build is also cross-compiled; Android, Fire TV, Raspberry Pi, and console runtimes were not tested with this CLI.

There is no runtime launch/stop, plugin installation, reload, screenshot, STPP/MGPP, MCP, or automatic target discovery in 0.1. Use the existing mdev for its existing tasks. New capabilities should be added only after testing each runtime and platform independently.

```sh
go test ./...
go vet ./...
```

## Native port preview (0.2.0-dev.4)

This branch extends the Go binary with native runtime control, diagnostics,
STPP, GLW preview, smoke scenarios, SDK checks, and a language server. It does
not invoke Python as a fallback. The explicit `legacy` bridge stays available
for commands and flags that have not reached parity. This is a development
preview, **not** a complete replacement for the old toolchain. See
[the port ledger](docs/PYTHON-PORT.md) for commands and known differences.

### Named background sessions (Unix)

```sh
mdev run --name plugin-dev --binary /checkout/movian/build.debug/movian -p /path/to/plugin page:home
mdev session --name plugin-dev
mdev stop --name plugin-dev
```

The named supervisor runs independently of the shell and of the original
`mdev run` process. If a caller is killed during startup, use
`mdev stop --name NAME` to stop the owned instance, even before its HTTP
port is known. Lookup reports the profile, log, control descriptor and
detected port. Use a current port with loopback and an explicit target
witness; `port:0` means unknown and startup does not prove UI readiness.
Wait for `mdev probe --config FILE --target NAME` to pass before driving
the UI; a cold start can need additional time.

A second start is refused while the existing session holds its ownership
lock. After shutdown the profile is reused unless you add `--wipe`.
After a reboot or crash, an obsolete dev.2 marker is cleared once the
lock is free. If the **supervisor itself** was forcibly killed, the
child or an inherited helper may still hold the lock while the control
socket is unreachable. `mdev stop --name NAME` gives recovery guidance
while the lease is held; `mdev session --name NAME` shows the direct child's
recorded `pid` and port when available. Both can go stale. Prefer quitting
the instance normally. If headless and you confirm the loopback port
still belongs to this session, configure that explicit target and use
`mdev key --config FILE --target NAME Quit`. On Linux you can inspect
`/proc/PID/cmdline` (e.g. `tr '\0' '\n' < /proc/PID/cmdline`) and verify
that the argument after `--persistent` exactly matches the session profile
before terminating that exact process yourself. If the identifiers do not
match, do not signal it. Do not delete `owner.lock`. mdev never signals a
PID read from its state files.
The state is private per user and separate from Python mdev. An unnamed
run is still foreground and can be stopped with its `--socket` descriptor.

A C binary at `CORE/build.*/movian` (including `build.linux` and
`build.debug`) runs in the verified checkout. If its surrounding checkout
does not validate, mdev checks `MOVIAN_CORE` or the SDK core setting and
refuses when neither yields a verified C checkout. Use `--core CORE` for
a relocated C binary. When inference falls back to a configured checkout,
the CLI reports the selected core and the binary's inferred root on
stderr. A standalone Movian Go binary does not require a checkout: if you
named it `movian` in a `build.*` directory, pass `--core none` explicitly.
Do not use that override for a C build that needs its checkout resources. The Go CLI is the intended common tool for both engines;
the SDK remains the plugin documentation and authoring layer. The old Python
implementation is frozen; still-missing parity is tracked in PYTHON-PORT.md.
