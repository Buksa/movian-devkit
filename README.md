# Movian DevKit

Movian DevKit provides one native `mdev` CLI for developing plugins for
C Movian (M6/M7) and Movian Go. Use named sessions to launch and drive an
isolated instance, verify plugin reloads, watch source changes, and preview
GLW views on either runtime. Check GLW and JavaScript offline with
`mdev check`. The [Movian Plugin SDK](https://github.com/Buksa/movian-plugin-sdk)
uses this CLI for its development workflows; Movian itself is not bundled.

## ⚠️ Disclaimer

This is a personal, experimental hobby project created
for educational and research purposes.

I am not a professional software developer.
This project is developed with extensive assistance
from AI coding tools and agents.

The software may contain bugs, incomplete features,
security vulnerabilities, and unexpected behavior.

- Provided "AS IS", without any warranties.
- Use at your own risk.
- No guarantees of stability, security, or compatibility.
- No obligation to provide support, maintenance, or updates.
- Always back up your data before using this software.

To the fullest extent permitted by applicable law,
the author accepts no liability for any damages or
data loss resulting from the use of this software.

Contributions, improvements, and feedback are welcome.

## Quick start

Install `mdev` with the [Movian Plugin SDK](https://github.com/Buksa/movian-plugin-sdk),
or download the binary for your platform from [GitHub Releases](https://github.com/Buksa/movian-devkit/releases)
and put it on your PATH. To build from source, use
`go build -o mdev ./cmd/mdev` with Go 1.23 or later. The executable
does not require Go or Python at runtime.

From an existing plugin checkout on Unix, point `--core` at a built
C Movian checkout (including `movian-analyze` for offline checks). Run
the checks and start a named session:

```sh
mdev check js --core /path/to/movian
mdev check views --core /path/to/movian
mdev run --name dev --core /path/to/movian -p .
mdev probe --name dev
mdev preview --name dev views/list.view
mdev reload --name dev --js
mdev watch --name dev --js
# After stopping watch with Ctrl+C:
mdev stop --name dev
```

`reload --js` and `watch --js` verify each dev plugin's result in the
session log when the runtime emits reload evidence. See the limitations
below, including Movian Go 8.4.6. For Movian Go, configure a target
with `runtime: movian-go` and an absolute `binary` in `mdev.json`,
then run `mdev run --target NAME --name dev -p .` and preview the
same way, without a C checkout for the session. With a standalone Go
executable instead of a registry, use
`mdev run --runtime movian-go --binary /absolute/path/to/movian-go --name dev -p .`.
On Windows, start the runtime separately and use an
[explicit target](#targets-and-witnesses).

| Command | What it does |
| --- | --- |
| `doctor --config FILE --target NAME` | Validates the selected configuration; no network request. |
| `probe --name NAME` or `probe --config FILE --target NAME` | Checks two navigation properties for a Movian-shaped response; emits only navigation scheme and type, not the full URL. |
| `prop --config FILE --target NAME PATH` | Verifies compatibility and configured witnesses, then reads one scalar or directory in the `global/` tree. |
| `legacy --config FILE --target NAME -- ARGS...` | Runs your explicitly configured executable with untouched arguments and standard streams. Runs in your current directory. |
| `--version` | Prints the DevKit version. |

Most successful native commands emit a JSON value on stdout; offline checks emit one result per file. Errors go to stderr; exit code 2 is usage/configuration, 1 is a failed operation, and 0 is success. Legacy preserves the delegated program's normal exit code and emits no wrapper output on normal execution. On terminal Ctrl+C, the wrapper waits for the child to handle the interrupt and finish its own cleanup. If the child instead exits due to a signal (or the Windows Ctrl+C exit status), the wrapper exits with 130. The delegated program keeps its own dependencies and side effects.

## Offline checks

Run from the root of the plugin so GLW includes resolve against it.
Neither command starts Movian:

- `mdev check js [FILES...]` runs the C analyzer's Duktape compile check.
- `mdev check views [FILES...]` runs the GLW loader, lexer, preprocessor
  and parser. The default skin is `<core>/glwskins/flat`; override it
  with `--skin DIR`.

Without file arguments, each command searches the whole plugin tree in
stable order. Discovery skips `node_modules/`, `test/`, `tests/`, and
dot-directories. Put options before file arguments. An empty result is
exit 2 unless you pass `--allow-empty`.

Both commands find `build.debug/movian-analyze` under `--core DIR` (or
`MOVIAN_CORE`, then the current directory). Build it with
`make movian-analyze` in the configured core, or use `--analyzer FILE`.
Each file reports OK or failure. An include error is printed once at
its actual file and line; including files still fail. `--json` emits
one record per input (`input`, diagnostic `file`, `ok`, `line`, and
`error` when present); repeated diagnostics use `duplicate:true`.
Exit codes: 0 all passed, 1 a check failed, 2 usage or analyzer
unavailable.

These are static checks, not runtime tests: they don't run plugin
routes or resolve `require()` imports, evaluate GLW expressions,
validate property behavior or prove rendered layout and assets work.
Check both runtimes for behavior and visual parity.

## Targets and witnesses

When attaching to a runtime you did not launch with mdev, use a version 1 registry and an explicit target. Supported runtime labels are `movian6`, `m7` and `movian-go`. They describe your configuration, not a detected or attested runtime. A configured HTTP origin must be a literal IPv4 or IPv6 loopback address with an explicit port; the CLI does not follow redirects or use HTTP proxy settings. For a trusted remote target, establish your own authenticated tunnel to a loopback port and specify that local origin. Never expose Movian's control port to an untrusted network.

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

For legacy bridging, specify the absolute path to a separate executable
you trust, for example one from an older checkout that still ships it.
Current `movian6` checkouts do not ship the frozen Python executable.
On Windows, use a native executable or an explicit launcher; mdev never
inserts a command shell.

```sh
./mdev legacy --config mdev.json --target m6-legacy -- run --help
```

## Compatibility and scope

- Official Movian Go **8.4.6 Linux amd64**: native probe and property reads exercised on an isolated running release; a void property, unrelated HTTP 200 HTML, and the listener's fallback port were checked.
- Headless Linux reports for DevKit dev.20/dev.21 cover explicit Go launch,
  preview and smoke on Movian Go **8.4.6.270.g9cb02**, and route smoke and
  reactive GDB on **C M7**. The dev.22 Linux/Xvfb report also verified
  named preview on C M7 **5.0.1107.g6a1b1** with a relative include, PNG and
  JSON fixture. Remote shared paths and Windows/macOS preview are unverified.
  See the port ledger for exact coverage.
- Windows and macOS releases are cross-compiled, not run. Linux arm64 build is also cross-compiled; Android, Fire TV, Raspberry Pi, and console runtimes were not tested with this CLI.

DevKit does not scan for arbitrary runtimes. Named launch/stop is Unix-only; platform and runtime coverage differ. See the port ledger for remaining gaps.

```sh
go test ./...
go vet ./...
```

### Cutting a GitHub release

Build the binaries from the versioned commit and check that
`mdev --version` prints `<version>` (without the leading `v`). For the
`v<version>` release, upload the individual binaries as
`mdev-<os>-<arch>` (`mdev-windows-<arch>.exe` on Windows). The SDK installer
downloads the matching binary from `releases/download/v<version>/`;
the ZIP is not a substitute for the individual assets.

Publish a `SHA256SUMS` file beside the binaries, with one SHA-256 checksum
line per binary asset using its exact uploaded filename. Generate this
release manifest from the binaries being uploaded; the delivery ZIP's
manifest also covers the bundle and accompanying files.

## Native tooling

The Go binary provides native runtime control, diagnostics, STPP, GLW
preview, smoke scenarios, offline checks, and a language server. The
`movian6` core removed its Python mdev, LSP and GDB tools in
[`08cbfc5`](https://github.com/Buksa/movian/commit/08cbfc5).
DevKit now provides those workflows; the SDK remains the authoring layer
and the core keeps its analyzer, metadata and fixtures. Older checkouts
may still have the frozen Python tools. DevKit never falls back to them;
`legacy` is explicit. See [the port ledger](docs/PYTHON-PORT.md) for
behavioral differences from the frozen baseline.

### Editor language server

In your editor, start `mdev lsp --stdio` from the plugin workspace (the SDK
shim uses `mdev kit lsp --stdio`). The core is resolved from `--core`, then
`MOVIAN_CORE`, then the SDK config. With a built C analyzer and generated
metadata, no Python or running Movian is needed:

```sh
mdev lsp doctor
# If the C analyzer was built outside build.debug:
mdev lsp doctor --analyzer /checkout/movian/build.linux/movian-analyze
```

The editor sends full buffers, not incremental range edits. GLW diagnostics
include errors in the actual included file; transient analyzer failures retry without a buffer edit, with an eight-second backoff cap.
Simple snapshots use system temp, and adjacent snapshots for relative
references do not trigger `mdev watch`. JS diagnostics come from the C
analyzer's Duktape compiler, not Movian Go's JS runtime. The doctor checks
the analyzer build and the native editor protocol; it does not regenerate
or verify the freshness of generated metadata or TypeScript declarations.

### Optional GDB lifecycle diagnostics (Linux)

Ordinary commands, the editor and offline trace analysis do not require GDB
or Python. Launch-attached lifecycle capture uses an external
**Python-enabled GDB**, Linux procfs/pidfds, and a symbolized **C Movian**
binary. The `run --gdb-collector` guard, collector, and default
`gdb analyze` lookup use the checkout's
`support/devtools/lifecycle/inventory.json` first, then
`support/devtools/gdb/inventory.json` for checkouts before `08cbfc5`.
Go supervises the owned instance; the embedded Python bridge runs only
inside GDB. No ptrace sysctl is changed.

```sh
mdev gdb capture --name lscapture --core /checkout/movian --display :191  # trace path on stderr
mdev stop --name lscapture
mdev gdb analyze --core /checkout/movian /path/to/events.jsonl

mdev gdb scenario s3 --name reload-test --core /checkout/movian --display :191
mdev gdb scenario s4 --name quit-test --core /checkout/movian --display :191
```

S3 reloads the test plugin and requests Quit; S4 checks natural shutdown.
S3 loads `support/devtools/lifecycle/lifecycle_test_plugin/` first, then
`support/devtools/gdb/lifecycle_test_plugin/` for checkouts before
`08cbfc5`. Use unused names; `:191` is an already-running local Xvfb.
Both GDB launch commands accept the same `--display` selector as `run`.
GDB lifecycle collection still requires C Movian. Offline analysis returns
a JSON evidence report; exit zero
means it parsed, not that resource balance was proven. Missing evidence is
reported as indeterminate. Stack-only service correlations are diagnostic,
not counted toward parity. All in-window context-less service/resource
operations must be attributed or ruled out before parity can be decided.
Collector startup has a 90-second default readiness budget
(`--ready-timeout` overrides it). A missing mandatory
probe prevents the inferior from running unless explicitly overridden
with `--allow-missing-probes` for exploration.

Every failed `smoke run` writes a private bundle under `--out-dir` when
specified, otherwise in system temp. It prints the path on stderr. Debugger
capture is attempted only for a session started by that smoke invocation:
`--gdb-collector` uses its existing launch-attached GDB and never attaches
a second debugger; without the collector, reactive attach to an owned
Linux session is bounded and best effort. `--gdb FILE` selects the debugger.
On Linux, DevKit sets `MOVIAN_MDEV_ALLOW_GDB=1` only in the environment
of owned C Movian and Movian Go launches. Builds with the hook (Go private
master `0b50419`, `8.4.6.290.g0b504`, includes it) permit otherwise
eligible local debuggers to attach to that process under Yama
`ptrace_scope=1`; no sysctl is changed. Older Go builds without the hook
ignore the flag; a build with the hook started without it does not opt in.
On 2026-12-24, an independent headless Linux check of DevKit
`bfa0b20` with that Go build and `ptrace_scope=1` verified reactive GDB
on an intentionally failed smoke: 15 threads / 230 frames (64 unresolved),
capture released and target still alive. A truly hung Go process was not
tested; the C lifecycle collector is C-only.
Reusing a named session does not authorize stopping, signalling, or sending
post-failure diagnostic HTTP to it. Configured endpoints likewise get no
post-failure HTTP diagnosis.

A failed smoke can also save a private goroutine dump for a fresh, witnessed
Movian Go instance that smoke itself started. The Go debug endpoint is
unauthenticated, and the Movian Go HTTP listener is not loopback-only.
Keep that listener off untrusted networks. DevKit reads the endpoint
only through its own session's witnessed loopback connection; it never
queries attached or reused sessions or C Movian for goroutines. The request
has a 1.2-second budget. A successful dump is saved as private
`goroutines.txt` (0600, at most 1 MiB including the truncation marker);
`failure.json` reports `captured`, `truncated`, `timeout`, `http-error`,
or `not-applicable` with a reason where appropriate.
The dump can contain sensitive values; review it before sharing. An HTTP
timeout gives no stack evidence. This is separate from reactive GDB and
does not substitute for native lifecycle traces. For Go hangs,
`goroutines.txt` is generally more useful; GDB adds native and cgo threads.

An unrelated SIGSTOP, including a late stop
whose sender has already exited and cannot be verified, remains held in GDB.
`kill -CONT` cannot release that ptrace stop. After 30 seconds, or sooner
if the supervisor dies, the bridge kills the inferior only if the exact
same process is still selected and traced.

Collector JSONL is capped at 16 MiB, and five recognized completed
captures are retained per name (live or unverified directories are left
alone). If the C crash handler exits with code 8 after delivery of a fatal
signal, the trace and exit files retain that code and identify the delivered
signal as `delivered-fatal-stop`, not a kernel signal exit.
GDB capture and scenarios do not run on macOS, Windows or FreeBSD; offline
`analyze` works there. Manual crash diagnosis remains external.

### Named background sessions (Unix)

```sh
export MOVIAN_CORE=/checkout/movian
mdev run --name dev -p .
mdev open --name dev settings:
mdev shot --name dev
mdev log --name dev --tail 40
mdev reload --name dev
mdev reload --name dev --js
mdev stop --name dev
```

The named supervisor runs independently of the shell and of the original
`mdev run` process. If a caller is killed during startup, use
`mdev stop --name NAME` to stop the owned instance, even before its HTTP
port is known. `mdev session --name NAME` reports the profile, log,
control descriptor and detected port; `port:0` means unknown.
`run --name` waits for the named session witness, a GLW frame size, and
the initial navigator page (`page:home`, or the exact start URL passed
as the final argument). With `ready_verified:true`, you can run
`open --name` immediately. The total readiness budget defaults to 20 s;
override it with `--ready-timeout` (for example, `45s`; max 2m).
If it expires, the session stays running and `run` prints
`ready_verified:false` plus a warning on stderr. Headless sessions or
start URLs that redirect may time out; the receipt is a startup
observation, not a live liveness check.

For metadata oracle recapture, `run --bypass-ecmascript-acl` is an
explicit opt-in for owned C Movian and Movian Go launches, including
standalone launches with `--core none`. Use it only with trusted
development plugins: it disables ECMAScript ACL checks for that process.
Keep the introspector route as the last argument (the start URL), not a
later `open`. Normal launches and preview do not enable this option.

`--lang-dir DIR` only validates that the requested language has a
matching `DIR/<language>.lang` before seeding the language setting. It
does not change where either runtime loads its language resources.

For an already-running Xvfb, select its display explicitly, for example
`mdev run --name dev --display :191 -p .`. Named smoke auto-start also
accepts `--display :191`. These launches set the child's `DISPLAY`,
remove inherited `WAYLAND_DISPLAY` and `WAYLAND_SOCKET`, and set
`GLFW_PLATFORM=x11` and `GDK_BACKEND=x11`. Config does not select a
display, and DevKit does not start Xvfb. Without the flag, a person's
display environment is inherited unchanged;
[agents](#agents-and-the-desktop) need a private one. Smoke will not change the display of an existing session; preview attaches to its
named session and uses that session's display. Headless X11 runs do not
exercise Movian Go's Wayland-only paths.

`open`, `key`, `shot`, `props`, `log`, `reload`, `watch`, `probe`,
`preview`, `agent snapshot|watch|prop-debug`, and `smoke run` accept
`--name NAME` **instead of** `--config FILE --target NAME`. `stpp`
accepts the same selector. Session paths, not caller-supplied log
paths, are used with `--name`. With no `--out`, a named shot saves a
timestamped local image under the session directory; `--if-changed`
uses a stable filename there. Smoke still requires `--allow-ui-actions`
for scenarios that drive the UI.

### Agents and the desktop

A coding agent's shell usually inherits the user's `DISPLAY` and
`WAYLAND_DISPLAY`. When an agent runs `mdev`, `run`, `smoke run`
auto-start, `gdb capture` and `gdb scenario` start a player only on a local
display served by a process named `Xvfb`, given with `--display :N` or
inherited in `DISPLAY`. An inherited one is then used as if `--display` had
named it. Anything else, including `--display :0` on a desktop, is refused
before a process starts; the error prints an Xvfb command and the same `mdev`
command on that display. Values of `--plugin-setting` and the start URL are
replaced by placeholders to fill in. Start Xvfb separately and stop it by its
PID: `xvfb-run mdev run --name ...` ends Xvfb as soon as the named session
detaches.

The check prevents accidents. It looks only at the server's process name, so
it does not protect against another program called `Xvfb`, or against an Xvfb
that someone is viewing remotely or another session owns.

An agent is recognised by any of `AI_AGENT`, `CLAUDECODE`,
`CODEX_THREAD_ID` or `ORCA_STRUCTURED_SESSION` in the environment. Without
them nothing changes, so an agent whose tool drops these variables is not
recognised, and a person working inside an agent's shell is treated as the
agent. Commands on a running session are not refused.

`--allow-desktop` lifts the check for one command: use it when the user
asked for a window on their desktop, or when the private X server is not
Xvfb or runs in another PID namespace. Xvfb can be verified only on Linux;
on other systems an agent always needs the flag.

`legacy` is refused in the same way, even for a command that only attaches,
because `mdev` cannot tell the two apart. It has no `--display`: put the
private display in `DISPLAY`. A legacy executable that picks its own display
is outside `mdev`'s control.

#### Smoke scenarios

```sh
mdev smoke list --core /path/to/movian
mdev smoke run all --name smoke --core /path/to/movian --allow-ui-actions
mdev smoke run my-case --name smoke-go --dir ./smokes --binary /path/to/movian-go --runtime movian-go --core none --allow-ui-actions
```

On Unix, an unused `--name` starts a named session with the plugins the
selected scenarios declare and the preview helper. It stops that session
on success or failure. A running session is reused, never restarted or
stopped by smoke; if it lacks a required plugin, choose another
`--name`. Named screenshots default to a unique private output
directory; override with `--out-dir DIR`. For Movian Go auto-start,
point `--launch-target NAME` at a Go binary in `mdev.json` (or a
`--launch-config FILE`); `--core` still locates the C scenario assets,
not the Go runtime's working directory. With no C assets, use `--core none`.
An explicit `--binary FILE` overrides auto-start discovery and defaults
to C; add `--runtime movian-go` for a Go executable. `--runtime c|movian-go`
requires `--binary` or `--launch-target` and must agree with a configured
launch target. The label applies to a new launch, never to a reused session.

Run only trusted smoke definitions; their declared dev plugins run in
Movian. Popup steps require a named session and an empty pre-open popup
queue. They decline an attributable parked popup, never confirm it, and
fail if cleanup cannot be verified. JS reload assertions need fresh
per-plugin log evidence; a missing result fails the step, including on
older Movian Go builds that do not log per-plugin outcomes for `ReloadData`.
The dev.23 probe on Go `0b50419` verified the same-page
`page:home` smoke using a fresh `Opening page:home` log, route, title
and loading. UI steps still require `--allow-ui-actions`.

#### Preview a plugin view

Named sessions on C Movian and Movian Go extract and load the embedded
viewpreview helper. No core checkout is needed for the helper itself.
Use `--no-preview-helper` to skip it. A helper explicitly loaded with
`-p` is used instead of the embedded copy. Restart older sessions to
enable this support.

```sh
mdev preview --name dev --fixture fixtures/list.json --shot --out list.png views/list.view
```

The view and optional fixture must be regular local files inside a
plugin directory loaded by this session. Put flags before the view path.
Symlinks that resolve outside the loaded roots are refused.
DevKit stages the fixture (up to 4 MiB) and a GLW include in the helper's
own private storage; the project is not modified and the ECMAScript
file ACL stays enabled. The include refers to the original view so its
relative imports and assets retain their original base. Only preview
views you trust: this input check is not a sandbox for GLW content.
A successful preview replaces the previous staged render. Explicit
attached targets require a loaded helper and paths already readable by it.

#### Session security

A session needs a live lease and proof that its loopback connection
belongs to the launched runtime. Linux checks process birth and
ownership of the accepted socket before sending HTTP or STPP bytes.
Linux requires readable process/socket information in `/proc`. Other
Unix builds seed a distinct System name in the isolated profile
and verify it on the same connection before issuing a command. A
runtime that cannot expose that name on a persistent HTTP connection
is not supported by that fallback. Any local process with access to
Movian's loopback API can read this System name. It is not an
authentication secret; the lease and same-connection check help avoid
accidental port reuse but do not prevent deliberate local impersonation.
Do not change the System name during such a session. Windows requires explicit targets. Restart
sessions created with dev.4 or older before using the named selector.

A second start is refused while the existing session holds its ownership
lock. After shutdown the profile is reused unless you add `--wipe`.
After a reboot or crash, an obsolete dev.2 marker is cleared once the
lock is free. If the **supervisor itself** was forcibly killed, the
child or an inherited helper may still hold the lock while the control
socket is unreachable. `mdev stop --name NAME` gives recovery guidance
while the lease is held; `mdev session --name NAME` shows the direct child's
recorded `pid` and port when available. Both can go stale. Prefer quitting
the instance normally, or use `mdev key --name NAME Quit` if the session
still passes its witness check. If that fails, do not bypass it by
using a raw port. On Linux you can inspect
`/proc/PID/cmdline` (e.g. `tr '\0' '\n' < /proc/PID/cmdline`) and verify
that the argument after `--persistent` exactly matches the session profile
before terminating that exact process yourself. If the identifiers do not
match, do not signal it. Do not delete `owner.lock`. mdev never signals a
PID read from its state files.
The state is private per user and does not reuse the frozen tool's state.
An unnamed run remains a foreground supervisor with a started-only receipt
and can be stopped with its `--socket` descriptor. `--ready-timeout` is for named
sessions only.

Launch executable precedence: explicit absolute `--binary`, then the
optional absolute `binary` in the target selected by `--target NAME`
(registry `--config FILE`, default `mdev.json`), then
`CORE/build.debug/movian`. The C core resolves as for `mdev core`:
`--core DIR`, `MOVIAN_CORE`, then the SDK setting. A configured but missing
or non-executable binary is an error unless `--binary` overrides it;
C checkout fallback applies only when no executable is configured. With `--target NAME --binary FILE`, only the
executable path is overridden; the selected target still supplies its
runtime identity. Without a selected target, an explicit binary keeps
the default C behavior unless you set `--runtime movian-go`. The selector
takes `c` or `movian-go` and requires `--binary` or `--target`. It does
not infer the engine from the executable name or probe the executable.
A Go launch runs in the caller's directory and requires `--core` to be
omitted or set to `none`, even if the binary is named `build.*/movian`.

A C binary at `CORE/build.*/movian` (including `build.linux` and
`build.debug`) runs in the verified checkout. If its surrounding checkout
does not validate, mdev checks `MOVIAN_CORE` or the SDK core setting and
refuses when neither yields a verified C checkout. Use `--core CORE` for
a relocated C binary. When inference falls back to a configured checkout,
the CLI reports the selected core and the binary's inferred root on
stderr. Standalone Movian Go does not require a C checkout, but its
own resources still need to be installed or resolvable. Do not pass
`--core none` to a C build that needs its checkout resources.

### Verified reloads

`reload --js --name NAME` uses the session's dev plugin directories
from `run -p`. `watch --name NAME --js --dir DIR` performs the same
check after each JavaScript or manifest change. Only lines appended
after dispatch count. JSON reports `reloaded`, `failed` (including
the error line), or `timeout` per plugin, and exits nonzero unless all
reload. Watch prints each result and keeps watching after a failed
reload. On interruption it exits nonzero if the most recent reload
failed. C and Movian Go log spellings are recognized. The
dev.23 live probe on Movian Go `0b50419` (`8.4.6.290.g0b504`) verified
`reload --js` and `watch --js` by fresh `Reloaded dev plugin:` evidence
and changed page titles. Older tested Go builds refreshed the page but
did not reload changed JS; missing evidence still fails.
Plain `reload` and view-only watch send `ReloadUI` and check for new GLW
errors; the runtime does not emit per-plugin results
for that action. The default observation window is 2s (`--settle` to
override). JS polling can finish early once every plugin is accounted
for. A timeout can mean the plugin was not loaded at startup; check
the log. This is log evidence, not a request ID; avoid concurrent
reloads of the same instance when attributing the result.

For `--config FILE --target NAME`, reload and watch also work without
`--log-file`: successful dispatch returns `verified:false` with no
claim about runtime results. Supply `--log-file FILE` and, for JS,
repeatable `--plugin DIR` to verify outcomes.

`types --dts` and `viewdoc --metadata/--refs` use the core's generated
files at runtime or explicit paths. No build-machine artifact path is
a compiled-in default.

## License

MIT. See `LICENSE`. Earlier commits on `main` (936fbb2 to the commit before this one) and release `v0.2.0-dev.8` were also offered under GPL-3.0-or-later. Release binaries include the Go standard library and runtime, under Go's BSD-3-Clause license and patent grant (`GO-LICENSE`, `GO-PATENTS` in each release).
