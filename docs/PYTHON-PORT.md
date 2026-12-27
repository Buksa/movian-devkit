# Python port ledger

Baseline for behavioral comparison (read only):

- [Movian 6 core at 6a1b1f7](https://github.com/Buksa/movian/tree/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools)
- [SDK at c9080c6](https://github.com/Buksa/movian-plugin-sdk/tree/c9080c606dc0671f9b893015fe922617d264da3a)

The `movian6` core removed its Python mdev, LSP and GDB tooling in
[`08cbfc5`](https://github.com/Buksa/movian/commit/08cbfc5);
the metadata Python scripts under `support/devtools/metadata/` remain.
Parity is measured against the read-only baseline above; “the Python mdev”
in this ledger means that frozen version. DevKit does not invoke it as a
fallback. `legacy` runs only an explicitly configured external executable.
A matching command name does not imply equivalent behavior or output.

| Family | Go coverage and live evidence | Remaining parity gate |
| --- | --- | --- |
| SDK resolver / doctor | `core`, `core-doctor`, portable target `doctor`. | Exact SDK doctor outcomes differ by design: the SDK answers `mdev doctor` itself. Built-checkout gates, bindir/reachability, freshness details and editor checks differ. |
| SDK types / viewdoc | `types`, `typefloor`, `viewdoc`; the pinned SDK GLW inventory matched the baseline (116 attributes, 90 functions). | Windows launchers/symlinks and more documentation drift cases; TypeScript compiler stays external. |
| Runtime ownership | Unix foreground and named sessions, lookup, token stop, retained profiles and named UI readiness. On Go 8.4.6.270.g9cb02, dev.20 recorded Go identity both with `run --binary FILE --runtime movian-go` and with a Go target plus binary override. Dev.21 verified Go auto-start readiness and target/runtime conflict refusal. Dev.20 confirmed default/opt-in ECMAScript ACL behavior on both runtimes and seeded plugin-setting readback on Go. | Foreground UI readiness, automated recovery from a killed supervisor with a live child, descendant cleanup and Windows named launch. Runtime use of seeded `smbdebug` was not observed. |
| Attached runtime | `open`, `key`, `shot`, `props`, `log`, `reload`, `watch`. Dev.20 exercised named `open settings:`, property reads and screenshots on Go 8.4.6.270.g9cb02. The dev.23 probe verified `reload --js` and `watch --js` on Go `0b50419` (8.4.6.290.g0b504): fresh per-plugin results and changed route titles. | Old argument/JSON contracts differ. Reload evidence is fresh per-plugin log output, not an action correlation ID. Older tested Go builds refreshed the page without reloading JS; missing evidence still fails. |
| GLW | Named and attached `preview`, recursive offline `check views`. Dev.10 rendered a named view with a relative include and JSON fixture to PNG on Movian Go 8.4.6. Dev.20 confirmed a named fixture screenshot on Go 8.4.6.270.g9cb02. The dev.22 Linux/Xvfb probe on C M7 5.0.1107.g6a1b1 verified named and attached preview with a relative include, relative PNG and JSON fixture. | Attached preview requires an already-loaded helper. Remote shared paths and Windows/macOS preview are unverified. |
| Agent / STPP / diagnostics | `agent`, `stpp`, `diag`. | Wider HTTP audit / STPP echo and raw-query probes, exact JSON contract and platform/device matrix. |
| Smoke | Dev.21 on headless Go 8.4.6.270.g9cb02: explicit Go auto-start passed an API v2 route and title assertion; an intentional assertion failure captured 53 goroutine records. Dev.21 on headless C M7: route passed before the intentional assertion failure and private GDB evidence was retained. Separately, [core PR #300][core-retirement] reports 8/8 C smoke scenarios after migration on `movian6`. The dev.23 probe verified same-page `page:home` on Go `0b50419`, with a fresh `Opening page:home` trace, route, title and loading. | Exact Python reports differ; a matched live comparison of the full suite on M7 is not planned because the core removed its Python mdev in `08cbfc5`. Older tested Go builds timed out on same-page `page:home`; the new probe is not a full-suite run. |
| X11 helpers | `x11 key/move/drag/wheel` via xdotool; earlier Xvfb checks verified X11 delivery. | xdotool is not bundled; application handling and Wayland/Windows/macOS input are not covered. |
| Language server / JavaScript | Native full-sync `lsp --stdio`, async diagnostics, dependency invalidation, editor features, framed doctor and offline `check js`. The migrated core points its editor config at the native CLI. | C analyzer and generated metadata are external. Doctor output is not Python-identical; no generator freshness, TypeScript or runtime-engine equivalence check. |
| Metadata | `metadata verify --artifacts DIR`; the migrated core keeps its metadata tooling. | Only checks finished artifacts. No native source scanner, template generator, runtime-oracle adoption or reference .d.ts compiler calibration. |
| GDB lifecycle | Native host, offline JSONL analysis, Linux capture and S3/S4. Dev.21 on C M7 with `ptrace_scope=1`: launch-attached smoke dump 24 threads / 222 frames; reactive recheck 23 threads / 213 frames, capture released and target still alive. Independent dev.24 check (2026-12-24), Go `0b50419` (`8.4.6.290.g0b504`), Linux/Xvfb with `ptrace_scope=1`: reactive capture 15 threads / 230 frames (64 unresolved), released with target still alive; see dev.25. | The dev.22 S3 probe on the migrated `movian6` core failed readiness before reload/Quit; its cause remains unknown. A supplied subsequent dev.23 live check reports S3 passed twice on C M7, with reload and clean exit verified; the dev.22 failure did not recur. Intentional smoke failure does not prove true wedge recovery or lifecycle balance. Launch-attached capture needs Python-enabled GDB, C symbols and inventory. C lifecycle collector remains C-only; a truly hung Go process was not tested; other hosts are offline-only. |

[core-retirement]: https://github.com/Buksa/movian/pull/300

## Quick checks

Build with `go build -o mdev ./cmd/mdev` and run `go test ./...` and
`go vet ./...`. For attachment set a literal loopback endpoint in the
config, giving it a stable state-independent witness when possible. State
changes target only the chosen instance. Screenshots take the raw endpoint
and never try the original upload endpoint.

Real M6/M7/MGO compatibility is separate from unit and local HTTP fixtures.
A shell used by a subprocess test is a fixture, not a Python dependency of
the Go CLI.

## Report for the December 18 preview

- Go tests cover the normal and interrupted legacy child, local HTTP and
  WebSocket fixtures, preview refusal when the new render log is missing
  or reports a parser error, JSON-RPC framing and a fake analyzer, and a
  foreground supervisor process with plugin/language seed and cleanup.
- SDK checks ran on the pinned real SDK/metadata. The GLW inventory
  matched the Python output (116 attributes, 90 functions), and the
  TypeScript check detected a deliberately weakened real declaration.
- Live Movian Go 8.4.6 Linux amd64 ran behind Xvfb on loopback only,
  with a disposable profile. Probe, native screenshot, and the synthetic
  12-item GLW preview worked. Using a bare absolute preview path failed;
  MGO needs the file URI spelling within the helper's allowed location.
  No file ACL was disabled. Windows/macOS were not run-tested.
- The old `preview-demo` scenario reached its real property-side-effect
  check and failed after fetching the deliberately nonexistent node.
  Treat HTTP property reads as nominally GET but not proven side-effect-free
  on every runtime. Keep this specific smoke on a disposable instance.
- X11 key, move, drag and wheel requests were exercised with the actual
  xdotool backend on an isolated Xvfb display with a test window. This
  confirms input delivery to X11, not application handling.

## Review fixes (0.2.0-dev.1)

- Removed the duplicate `agent open`, `agent action`, and `agent prop`
  commands, without aliases. Migrate scripts to `mdev open`, `mdev key`,
  and `mdev prop`. The single navigation command accepts Movian's HTTP
  302 without following it and verifies the page transition.
- `agent prop-debug`, `agent snapshot --gc`, `diag --gc`, and
  `stpp --set` require `--config FILE --target NAME` and a matching property
  witness before sending a mutation. Raw address flags only work for
  commands without those explicit writes. A witness is not authentication.
- `shot --if-changed` replaces a changed image via a temporary file,
  returns 3 for an identical file, and refuses a symlink destination.
  Without the flag, an existing output is not overwritten. The same raw
  decoders and size limits apply to snapshots, smoke, and standalone shots.
- `log` reads at most the last 8 MiB. Preview reads newly appended
  diagnostics only and reports rotation or truncation instead of using a
  different log. Unix foreground sessions handle SIGINT/SIGTERM/SIGHUP
  and clean their cache after exit; their reported profile and log remain.
  A session that fails before reporting its paths is cleaned up entirely.

## Review fixes (0.2.0-dev.2)

- A known scheme can have an empty payload (`settings:`). A witnessed
  target remains usable there. The normal same-page navigation guard is
  unchanged.
- C Movian runs with the checkout as its working directory when the debug
  binary is under `CORE/build.debug/movian`, or when `--core CORE` is
  supplied. Both paths validate the C source markers and runtime resource
  directories before launch. A standalone Movian Go binary needs no core.
- GLW Preview sends local views and fixtures as `file://` paths on C Movian
  and Movian Go. Unreadable input explains the development helper's allowed
  directories; the CLI does not relax the runtime's ACL.
- `lsp doctor` accepts the C analyzer's real exit-1 JSON diagnostic without
  an `ok` key, and writes its test snapshots in the system temp directory.
  Editor-buffer diagnostics keep their existing source-adjacent snapshots
  so relative includes keep resolving correctly.
- Unix `run --name NAME`, `session --name NAME` and `stop --name NAME`
  provide detached startup, lookup and token-based shutdown. State is under
  the OS user config directory in `movian-devkit/sessions/NAME` (0700),
  separate from Python's state. A lock excludes duplicate starts; if a
  leftover ownership record cannot be proved stale, starting fails closed.
  Shutdown sends SIGINT to the directly started child and escalates only
  to that child if needed. No PID from state is signaled. A named profile
  persists unless `--wipe` is explicitly used; seed overrides preserve
  other keys in the retained settings.
- The C listener log supplies its port. Movian Go 8.4.6 doesn't log its
  successful listener/fallback port, so Linux discovers it by matching
  listening socket inodes to the started process and probing only loopback.
  If not observable, `port:0` means unknown; lookup can pick up a late port.
  The last start record and `lease_held` do not certify UI readiness.
  mdev's control traffic is loopback-only; this does not change the
  engine's own HTTP bind policy.

### Regression evidence

Each row was checked green on Go 1.23.12 on Linux and red with the same
test in a scratch copy reverting the corresponding production behavior.

| Behavior | Regression test | Failure with the fix reverted |
| --- | --- | --- |
| Scheme-only navigation | `TestProbeSchemeOnlyRoute` | Probe rejects `settings:` as unrecognizable. |
| C working directory | `TestRuntimeCWorkingDirectory/inferred` | Compiled CLI starts the child in the caller directory. |
| Preview URI | `TestPreviewRejectsSuccessWithoutRenderEvidence/valid` | Fixture rejects the bare C paths and rendering is not confirmed. |
| Preview ACL hint | `TestPreviewRejectsSuccessWithoutRenderEvidence/unreadable` | Failure no longer explains the access restriction. |
| C analyzer rejection | `TestNativeLSPDoctorAcceptsCAnalyzerRejection` | Doctor reports “invalid input accepted”. |
| Doctor temporary location | `TestNativeLSPDoctorUsesTemporarySnapshot` | Fixture refuses the snapshot outside system temp. |
| Named lifecycle, lookup and profile reuse/wipe | `TestNamedSessionsCLI` | Without the named lifecycle, the CLI rejects start. |
| Stale ownership | `TestNamedSessionStaleSafety` | An ambiguous pending marker is accepted. |
| Linux port fallback | `TestNamedSessionOwnedHTTPPortFallback` | The owned ephemeral port is not discovered. |
| Current session lease | `TestNamedSessionLookupRefreshesLease` | Lookup incorrectly reports a held lease after it was released. |
| Retained profile and seed overrides | `TestRuntimeSeedsPreserveExistingProfile` | Updating one key discards unrelated settings. |

A live 8.4.6 Linux Movian Go build in an isolated loopback namespace
also passed named start, ephemeral-port discovery with 42000 occupied,
lookup, duplicate-name refusal and token-based stop. The exact C binary
from the supplied report was not rerun here; C branch behavior was
verified through compiled CLI regressions and the analyzer contract.
Reload/watch still report dispatch, not verified per-plugin outcomes.

## Review fixes (0.2.0-dev.3)

- Named startup publishes `session.json` before trying to deliver the
  receipt on a private pipe descriptor, never the supervisor's stdout or
  stderr. The owner keeps supervising if the caller disappears. Detach
  still limits the receipt wait to 25 seconds and cancels/reaps its own
  supervisor on timeout or an invalid receipt.
- The exclusive lease, shared by the owner and the started child, is the
  session ownership record. Once acquired, the lease allows obsolete
  dev.2 PID/“starting” markers to be removed without consulting or
  signaling a PID from state. Lookup uses a shared lock and the writer
  retries a short reader overlap. A lease inherited by a surviving helper
  keeps the name blocked until the helper exits; do not remove the lock
  file. The internal owner switch is not documented in CLI help.
- Stop is processed during initial port discovery, not after the initial
  wait. The client deadline also allows for the startup and shutdown
  budgets. An interrupted start is not reported as successful.
- C checkout validation includes `build.*`, e.g. `build.linux/movian`,
  not just debug builds. Adjacent valid C resources take precedence over
  configured fallback (MOVIAN_CORE or SDK config); an unverified C-layout
  executable is refused. The standalone Movian Go path stays independent.
- New tests cover Linux tcp6 (an IPv4-mapped loopback listener), multiple
  candidates, and a listener that appears after the startup receipt.
  Reload/watch still report dispatch, not per-plugin verification.

### Regression evidence

Go 1.23.12, Linux. Each row was checked green and then red in an
isolated scratch copy that reverted or disabled the guarded behavior.
The handshake timeout test exercises the production path with a shorter
test deadline rather than waiting the full 25 seconds.

| Behavior | Regression test | Failure with the fix/behavior reverted |
| --- | --- | --- |
| Caller dies before receipt | `TestNamedCallerDiesBeforeReceipt` | With stdout on the broken pipe the owner dies; stop cannot connect. |
| Supervisor dies while child still holds lease | `TestNamedSupervisorDeathKeepsOwnedChildLease` | Without the child's inherited lease a second start is allowed. |
| Obsolete ownership marker | `TestNamedSessionStaleSafety` | A free lease is blocked by the old “starting” or reused-PID marker. |
| Stop during startup | `TestNamedStopDuringStartup` | Stop waits unacceptably long for the port. |
| Lookup does not act as an owner | `TestNamedLookupAndStartLeaseModes` | A lookup incorrectly reports another reader as an owner. |
| Internal switch stays private | `TestNamedOwnerHiddenInHelp` | The owner switch appears in `run -h`. |
| Detach failure handling | `TestNamedHandshakeBadReceiptAndTimeout` | Malformed receipt accepted or deadline not honored. |
| Default C build, configured fallback, bad markers | `TestRuntimePlatformBuildWorkingDirectory` | Wrong cwd for platform builds/fallback, or invalid core accepted. |
| Owned tcp6 port and candidate selection | `TestNamedSessionOwnedHTTPPortTCP6AndSeveralListeners` | tcp6 is missed or a foreign listener is selected. |
| Late Linux port | `TestNamedSessionLateHTTPPortCLI` | Lookup keeps returning zero after the owned listener becomes available. |

The supplied dev.2 live report confirmed the original fixes and named
session lifecycle on C Movian 5.0.1107.g6a1b1. Dev.3 verification uses
compiled process/HTTP fixtures and is not a new run on that exact C
binary, on official M7 hardware, or under macOS/Windows.

## Review fixes (0.2.0-dev.4)

- Unix `run --core none` explicitly selects a standalone executable,
  including a Movian Go binary named `movian` under `build.*`. Normal
  inference still refuses a C-layout launch without verified resources.
- When an invalid adjacent checkout falls back to a configured one, the
  caller reports the selected core and the binary's inferred root on
  stderr. Named startup preserves its JSON receipt on stdout.
- Named receipts record the direct child's PID for display only. If
  `stop --name` cannot reach the supervisor and the lease is still held,
  it suggests the verified-loopback Quit or manual process-identification
  paths. It never sends an action automatically or signals a recorded PID.
  A crash before receipt publication, or an older receipt, may lack a PID.

### Regression evidence

Each row was checked on Linux with Go 1.23.12 and failed with the
corresponding behavior disabled in a scratch copy.

| Behavior | Regression test | Failure with fix reverted |
| --- | --- | --- |
| Explicit standalone runtime | `TestRuntimeCoreOverrideAndFallbackWarning/standalone-override` | The C-only resolver rejects `--core none`. |
| Configured core warning on stderr | `TestRuntimeCoreOverrideAndFallbackWarning/{foreground-warning,named-warning}` | A configured fallback is silent. |
| Named PID and orphan recovery diagnostics | `TestNamedSupervisorDeathKeepsOwnedChildLease/recovery` | The direct child's PID is absent and named stop gives no recovery hint. |

The supplied dev.3 live report exercises C Movian 5.0.1107.g6a1b1; the
dev.4 release was checked with compiled entry-point fixtures, not with
that exact engine binary. Startup still does not attest UI readiness.

## Changes (0.2.0-dev.5)

- SDK entry points can drive a lease-held session by name without a
  temporary registry. Linux validates the accepted socket and original
  process birth. Other Unix runtimes must echo the per-launch System
  name on the exact connection; preflight on one socket cannot authorize
  a different socket. A foreign endpoint never receives a control
  request. Both HTTP and STPP paths keep the selected generation fixed.
- Launch can use a binary from the selected registry target or the
  resolved C debug build; explicit `--binary` wins. Types and viewdoc
  resolve missing artifact arguments from the core at runtime; their
  help output has no machine-specific path defaults.
- JavaScript reload and watch require a result from every targeted
  plugin in fresh logs. C compile errors override success for the same
  plugin; missing results are timeouts. Movian Go log syntax is
  recognized. At dev.5, stock Go 8.4.6 routed `ReloadData` to navigation
  without reloading the plugin and correctly timed out. See dev.24 for
  successful evidence on newer Go. UI reload
  watches for fresh GLW errors, not per-plugin completion.

| Regression | Green check | Red check |
| --- | --- | --- |
| Named attachment, selector conflicts, reused port, expired lease, and generation rotation | `TestDev5NamedAttachedCLI` | Baseline launch/attach cannot supply a named witness; removing the Linux socket gate lets foreign requests through. |
| Persistent HTTP preflight on non-Linux Unix | `TestDev5NamedWitnessRequiresSameConnection` | Removing the response-close check accepts a closed witness connection. |
| Binary discovery and explicit/fallback precedence | `TestDev5LaunchBinaryDiscovery` | On 34ad205 launch exits 2 instead of trying the target/core. |
| No SDK tool artifact paths in static flag defaults | `TestDev5ArtifactDefaultsAreRuntimeOnly` | On 34ad205 help includes host-specific absolute defaults. |
| C/Go reload log evidence, stale success, failure and timeout, watch JS/UI exit | `TestReloadWatchVerifiesFreshLog` | Restoring dispatch-only results reports false success and does not stop a failing watch. |

Linux live checks used an isolated network namespace, disposable profiles,
and Xvfb. The official Movian Go 8.4.6 binary passed named launch, probe,
`open settings:`, log and stop. Its screenshot endpoint returned HTTP
504 in this setup. On the official Movian M7 Linux 7.0.273 package,
the named probe passed before the graphics backend exited with
`GLXBadContextTag` in Xvfb; this did not validate M7 navigation,
screenshots or reload. Compiled CLI fixtures cover those protocol flows
without attributing that evidence to a real engine. macOS and Windows
are cross-builds, not live checks.

## Review fixes (0.2.0-dev.6)

- Explicit `reload` and `watch` work without a log again. Successful
  dispatch is unverified; named sessions still verify using their own log.
  Watch keeps going after a failed or timed-out reload and returns the
  latest change batch's status when interrupted.
- JS verification polls fresh lines and returns early once every plugin has
  a result, with a brief grace period for nearby compile errors. Missing
  results suggest checking the startup log.
- Linux connect and accept visibility now have separate budgets. After
  connecting, mdev gives the original child up to 1.5 seconds to accept
  the same socket, bounded by the operation deadline. The C accept path can
  pause for 1 second after an error. The exact cause of the supplied
  transient live refusal is unconfirmed. The lease, process birth time,
  accepted socket inode and both endpoints still gate request bytes.
- If the selected binary is missing or non-executable, its path is reported
  and mdev does not silently launch C Movian. A configured `movian-go`
  binary bypasses C workdir inference; its arguments are supported by
  Movian Go 8.4.6. Named stop recovery suggests the witnessed named
  Quit command, not a new explicit target. The README explains the
  limits of the System name check on non-Linux Unix.

| Review item | Regression test | Observed red with the old behavior |
| --- | --- | --- |
| 1. Explicit reload/watch without a log | `TestReloadExplicitWithoutLog`, `TestWatchReloadContinuesAndUsesLastResult/no-log` | Dispatch refused without a log. |
| 2. Watch survives failed loads; interrupted exit reflects last result | `TestWatchReloadContinuesAndUsesLastResult` | Watch stopped at the first failure, before a corrective edit. |
| 3. Late Linux accept on the same connection | `TestNamedWitnessWaitsForLateAccept` | Reverting to the old 1-second window fails before accept. |
| 4. Invalid selected binary never launches the C fallback | `TestDev6BadConfiguredBinaryDoesNotFallback` | Old discovery starts the C binary and creates the fallback marker. |
| 5. Configured Go launch remains standalone | `TestDev6ConfiguredGoLaunchUsesStandaloneWorkdir` | Old inference chooses the unrelated C checkout for a Go binary named `build.debug/movian`. |
| 6. JS timeout points to the startup log | `TestReloadWatchVerifiesFreshLog/failure` | No initial-load hint in the timeout result. |
| 7. Non-Linux witness warning | `TestDev6NonLinuxWitnessWarning` | Old README omits the local impersonation limitation. |
| 8. Orphan recovery names the witnessed Quit command | `TestNamedSupervisorDeathKeepsOwnedChildLease/recovery` | Old hint suggests building an explicit target instead. |
| 9. Poll returns early while nearby compile errors still win | `TestReloadStopsEarlyAndKeepsCompileErrorPrecedence` | Old polling consumes the full settle window. |

The official Movian Go 8.4.6 Linux binary passed configured named launch,
a working-directory check, probe, `open settings:`, and stop in an isolated
Xvfb/loopback environment. The supplied C live report covers dev.5 on
`5.0.1107.g6a1b1`, not a repeat run of dev.6. macOS, Windows and FreeBSD
were cross-built; no runtime checks were performed on those hosts.

## Changes (0.2.0-dev.7)

- `run --name` now waits up to `--ready-timeout` (20 s by default, max
  2m, including port discovery). Before reporting `ready_verified:true`
  it uses the existing named witness transport, waits for a positive
  GLW frame width, and runs the same probe as `probe --name` to check
  the exact startup route (`page:home` unless you supplied a start URL).
  Expiry returns a started session with `ready_verified:false` and a
  stderr hint; token-based stop still works during startup.
- In the pinned C source, `src/api/httpcontrol.c:hc_open` calls
  `event_to_ui` and returns a redirect without waiting for delivery.
  `src/event.c:event_to_ui` sends to the GLW UI event sink, while X11
  calls `nav_spawn` before GLW initializes that sink and loads the view
  universe. A navigator can therefore already expose home while an
  early open never reaches it. GLW publishes its width from
  `glw_prepare_frame` (Go publishes the equivalent property); this is a
  stronger startup signal than home alone. The live dev.6 report (ten
  immediate failures and a successful open after warm-up) fits that
  path, but does not trace the exact failed event. Fix the named-launch
  contract rather than retrying a possibly delivered action or requiring
  home on ordinary opens from another page. Foreground launch has no
  readiness contract; its private stop descriptor is published as before.
- Official Movian Go 8.4.6 on Linux/Xvfb: three named starts with a dev
  plugin returned `ready_verified:true`; immediate `open settings:`
  and stop passed each time. The supplied C build
  `5.0.1107.g6a1b1` was not available for a dev.7 live rerun. A separate
  attempt on official M7 Linux 7.0.273 hit `GLXBadContextTag` under Xvfb
  before readiness and does not validate M7 navigation.

| Regression | Guard | Red check |
| --- | --- | --- |
| A listener and navigator can appear before the UI accepts navigation | `TestNamedStartupWaitsForNavigation/immediate-open` | The fake runtime discards opens until its frame and home gates are released. With the startup readiness check reverted, `run` returns before the frame and the test fails. |
| Expiry keeps the runtime owned and stoppable | `TestNamedStartupWaitsForNavigation/timeout-keeps-session` | With the stderr hint removed, the timeout case fails for a missing hint. The green case also verifies the false receipt and token-based stop. |

## Changes (0.2.0-dev.8)

A page with `model/type=directory` is a normal plugin page, not an
unfinished transition. The plain-text HTTP API emits the same bare
`is a directory` line for that string and an empty property directory.
Only call sites expecting a scalar now interpret the bare marker as
text; an actual directory with children is not accepted as a scalar.

| Property caller | Interpretation |
| --- | --- |
| `probe` navigation URL and type, and the named startup check that reuses it | Known scalars; scheme/type validation is unchanged. |
| `open` type and title | Known scalars; the URL and loading checks still require the expected route and `0` or void. |
| Smoke `open` title and loading; `assert_prop` on the current page's type and title | Scalar interpretation. Popups remain a tree; arbitrary property assertions still report child counts for directories. |
| `prop`, `props` and the agent snapshot | Keep the generic parsed shape and directory children; never reinterpret an arbitrary empty tree. |
| Configured witnesses and the named connection witness | Keep strict value matching and the existing registry rejection of the ambiguous marker as an expected property value. No change to target identity or transport. |
| Named readiness frame width and preview active view | Width must be positive numeric and the active view must match a `file://` path; the marker cannot match either. |
| Parser and property-tree collectors | Keep directory detection, including empty directories and C subscriber metadata. |

The supplied C Movian `5.0.1107.g6a1b1` dev.7 report verified 10/10
immediate settings opens and diagnosed 3/3 false timeouts on
`devkitlive:home` after the correct URL, title, and loading state had
already appeared. That exact C build was not available locally for a
dev.8 rerun. On official Movian Go 8.4.6 (Linux/Xvfb) the wire response
was also the bare `is a directory` line: dev.7 timed out, while dev.8
passed three immediate named opens and probes and reported
`ready_verified:true` when launched directly on the plugin route.

| Regression | Guard | Red check |
| --- | --- | --- |
| The same bare marker has two meanings; real child rows are not scalars | `TestPropertyDirectoryScalarContext` | Reverting scalar interpretation rejects the bare string, including when followed by subscriber inspector metadata. |
| A settled plugin directory is rejected by open, probe and smoke | `TestDirectoryPageNavigation/{open,probe,smoke}` | With the strict predicate restored, open and smoke time out and probe rejects the settled page. |

## Changes (0.2.0-dev.9)

Historical notes for dev.9; the preview suite was extended as
`TestDev10NamedPreview` in dev.10.

### Why plugin views were refused

The refusal comes from the **helper's ECMAScript native/fs preflight**,
not the GLW parser and not a separate file:// access check. The C source
below is pinned to 6a1b1f7:

- [viewpreview.js:43–79](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools/viewpreview/viewpreview.js#L43-L79)
  calls `native/fs.open(path, 'r')`, catches the access error and reports
  “not found or unreadable”; [lines 81–91 and 140–143](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools/viewpreview/viewpreview.js#L81-L91)
  preflight the fixture and later hand the view to GLW by writing
  `metadata.glwview`.
- [es_fs.c:83–108 and 137–158](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/src/ecmascript/es_fs.c#L83-L108)
  enforce a prefix for that plugin's own load directory or storage,
  **before** calling `fa_open_ex`. Loading a sibling with another `-p`
  does not give the helper its own prefix. The helper's normalized load
  path and raw storage are set in
  [ecmascript.c:581–607, 874–885](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/src/ecmascript/ecmascript.c#L874-L885).
  [plugins.c:236–247, 1427–1441](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/src/plugins.c#L1427-L1441)
  gives the dev helper the storage ID `devtools_viewpreview@dev`.
- [fileaccess.c:101–112, 144–151, 230–252](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/src/fileaccess/fileaccess.c#L230-L252)
  dispatches local paths and file:// through normal fileaccess
  ([fa_fs.c:865–874](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/src/fileaccess/fa_fs.c#L865-L874)).
  GLW loads the view with `fa_load` in
  [glw_view.c:215–228](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/src/ui/glw/glw_view.c#L215-L228).
  For an include,
  [glw_view_preproc.c:295–312](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/src/ui/glw/glw_view_preproc.c#L295-L312)
  calls the loader, and
  [glw_view_lexer.c:394–425](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/src/ui/glw/glw_view_lexer.c#L394-L425)
  lexes the included bytes against the resolved source URL.
- Python [cli.py:546–548](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools/mdevlib/cli.py#L546-L548)
  calls `harness.ensure_running(..., [VIEWPREVIEW_DIR])`.
  [harness.py:1220–1251](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools/mdevlib/harness.py#L1220-L1251)
  launches a fresh helper session with `--bypass-ecmascript-acl` but
  reuses an already-running session unchanged. Python also exposes
  this option for manual `run` in cli.py:129 and 771.

### What DevKit does instead

A named C session stages a one-line GLW include and any bounded fixture
in private helper storage. The helper opens its own files using
their raw storage paths, with the ECMAScript ACL still enabled.
The include references only a canonical, regular .view inside a
dev directory loaded by this session. Unrelated paths and symlink escapes
are refused for view and fixture inputs before dispatch. The source
view remains in place; normal GLW includes/assets are unchanged. These
input checks are not a sandbox for untrusted GLW code.

A named C launch adds the existing helper from a resolved checkout
unless `--no-preview-helper` is supplied. A manually specified helper
is not appended again. Auto-added helpers do not count as user JS
reload/watch targets. Configured Movian Go targets skip the helper and
get a direct unsupported-preview message. Explicit C attaches have
no owned storage to stage in and keep their existing ACL behavior.

Verified with named subprocess and HTTP fixtures: helper launch/opt-out,
scope guards, staged request and cleanup, the Go diagnostic, and
the README workflow. **A live M7 run is still needed** to confirm
the raw storage path on that build, real GLW rendering with a relative
include/image, fixture rows and screenshot. The Go diagnostic does not
claim real preview support on that runtime.

| Regression | Guard | Red check |
| --- | --- | --- |
| Preview of an in-scope file must use helper-local storage | `TestDev9NamedPreview/automatic` | Restoring direct source paths makes the fixture reject them under the helper ACL. |
| A view or fixture outside the session roots must not be sent | `TestDev9NamedPreview/automatic` | Removing canonical containment lets the escape reach preview instead of returning the scope error. |
| Named C launch must add the helper once, honor opt-out, and skip Movian Go | `TestDev9NamedPreview/{automatic,no-duplicate,opt-out,go}` | Restoring no automatic load or disabling an exclusion fails the corresponding launch or diagnostic check. |
| README still shows the old read-only probe workflow | `TestDev9READMEQuickStart` | The base README fails the native quick-start check. |

## Changes (0.2.0-dev.10)

### Offline checks

`mdev check views` and `mdev check js` use the same external C
`movian-analyze` path resolution as native LSP. Run at the plugin root,
without a Movian session. View checks pass that root and the chosen skin
to `--check`; JS checks use only `--js`. Explicit files override
discovery, and `--json` emits JSON Lines. See README for the discovery
rules and exit statuses.

- [movian_analyze.c:159–214](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools/analyze/movian_analyze.c#L159-L214)
  reads, lexes, preprocesses and parses the view in order. Static
  checking can report an unreadable file, a lexer failure, an include
  or preprocessing error, and parser errors recognized by that build.
  It does not evaluate GLW expressions, verify runtime props or assets,
  or show how the target skin will render. The headless
  [analyzer shim](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools/analyze/shim.c#L312-L355)
  does not make this a reliable check for unknown widget classes.
- The SDK's caveat about lexer errors concerns observation of runtime
  log output, not the analyzer's exit code and diagnostics.
  For example, the pinned
  [GLW lexer:328–335](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/src/ui/glw/glw_view_lexer.c#L328-L335)
  returns an unterminated-quote error, which the analyzer reports
  directly. The pinned runtime also has a fallback trace for unlogged
  errors ([glw_view.c:277–288](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/src/ui/glw/glw_view.c#L277-L288));
  do not assume every M7 or Go build has the same diagnostics.
- [movian_analyze.c:223–270](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools/analyze/movian_analyze.c#L223-L270)
  compiles JavaScript with vendored Duktape but never executes it.
  Passing cannot prove that imports, routes, API calls, or target-engine
  behavior work.

Verified with the real pinned C analyzer: valid GLW and JS passed;
an unterminated quote in a view or its include and invalid JS returned
file/line diagnostics and exit 1. A JS file referring to an unresolved
runtime API compiled without being executed. No Movian process was needed.

### Named preview

The MIT-licensed viewpreview helper is embedded and extracted into each
named session's private cache, with no C checkout lookup. Explicit
`-p` helpers win; `--no-preview-helper` suppresses only the embedded
copy. Staging remains scoped to registered dev plugin directories. The
view sent to GLW is a wrapper in helper storage; it includes the real
source, so relative assets and includes can resolve from the source.
After GLW confirmation the prior render directories are pruned.
Overlapping preview commands for one session are refused so one cannot
remove the other's staging while it is in use.

Go loads `-p` plugins with origin
[`dev`](https://github.com/czz/movian-go/blob/85e6988565df339cd49f7043655950506325bb7c/internal/plugins/plugin_init.go#L124-L138),
forms [`id@origin`](https://github.com/czz/movian-go/blob/85e6988565df339cd49f7043655950506325bb7c/internal/plugins/plugin_manager.go#L467-L480)
and passes that qualified ID to the
[ECMAScript loader](https://github.com/czz/movian-go/blob/85e6988565df339cd49f7043655950506325bb7c/internal/plugins/plugin_loader.go#L217-L235),
which builds
[`<persistent>/plugins/<id>`](https://github.com/czz/movian-go/blob/85e6988565df339cd49f7043655950506325bb7c/internal/ecmascript/ecmascript.go#L1067-L1075).
Thus Go and C both use `plugins/devtools_viewpreview@dev`. Go's
[native/fs](https://github.com/czz/movian-go/blob/85e6988565df339cd49f7043655950506325bb7c/internal/ecmascript/es_fs.go#L66-L80)
matches literal path prefixes. Configured Go sessions using the embedded
helper send `file://` on the route; the helper maps either spelling to
the literal `Core.storagePath` **only inside its own storage** for
native/fs. Official Go 8.4.6 rejected the unadjusted URI for a staged
file in raw storage. No ACL, child ownership, or witness was weakened.

Live verified on Movian Go 8.4.6 (Linux/Xvfb): an embedded-helper
named session rendered a plugin view with a relative include and JSON
fixture twice through `preview --shot`. The 1280×720 PNG displayed
the fixture's caption. Exactly one render directory remained before
stop. The C session launch, storage, preview and cleanup are covered
by socket fixtures but still need a live M7 run with a relative include
or image, a fixture and `--shot`. The named launch is Unix-only;
other platform builds do not establish runtime behavior.

| Regression | Guard | Red check |
| --- | --- | --- |
| Nested GLW views are skipped, or analyzer argv/diagnostics use the wrong mode or skin | `TestCheckViewsCLI` | Removed recursive descent: nested invalid view was skipped and the command falsely passed. |
| JS entry/vendor/lib discovery or C's exit-1/no-`ok` diagnostic is lost | `TestCheckJSCLI` | Removed rejection decoding: real-format error text and line were lost. |
| Bad usage or a missing analyzer is not actionable | `TestCheckUsageAndMissingAnalyzer` | Removed the remediation: the expected analyzer override was missing. |
| Named sessions lack the embedded helper without a core, or ignore opt-out | `TestDev10NamedPreview/{automatic,no-duplicate,explicit-opt-out,opt-out,go}` | Disabled embedding and ignored opt-out separately: expected helper counts differed. |
| Go needs a staged URI, not the direct C route spelling | `TestDev10NamedPreview/go` | Sent raw paths instead of URIs: the Go fixture refused the request. The real 8.4.6 run also failed when the helper did not adapt the URI for its raw storage ACL. |
| Trailing preview options return silent exit 2 | `TestDev10PreviewFlagUsage` | Removed the usage line: exit 2 no longer gave the flag-order hint. |
| Successful preview leaves old render dirs, or overlapping commands can race | `TestDev10NamedPreview/{automatic,go}` | Disabled pruning: multiple render dirs remained. Weakened the exclusive lock: the overlapping preview was no longer refused. |

## Changes (0.2.0-dev.11)

### Offline source checks

Discovery is recursive and sorted for both kinds. It ignores dependency,
test and dot-directories and treats an empty result as usage error unless
`--allow-empty` is set. A GLW include diagnostic is keyed by its actual
file, line and message, not by the including file. All affected inputs
remain failed. The real pinned C analyzer reproduced the formerly
duplicate unterminated-quote diagnostic; dev.11 prints it once.

### Smoke lifecycle and parity

- Named smoke uses the standard witnessed supervisor and passes the
  selected definitions' unique dev plugin roots at launch. C definitions
  resolve relative plugin and asset paths at the checkout root; custom
  definitions resolve relative to their JSON. A definition does not
  select an arbitrary executable: the launch options and normal runtime
  discovery do. Explicit attaches do not launch or stop anything.
- The private startup receipt pins the instance and contains its exact
  stop capability; neither is emitted in public JSON. Smoke does not
  stop by name. It stops only an instance it started, after success or
  failure, and cannot stop a replacement with the same name. Unlike the
  Python `_ensure_running_with` implementation, an existing instance is
  never reconciled by relaunching it.
- Parked-popup steps inspect the queue before opening, verify fresh
  navigation and the parked state, send Cancel to the attributable popup
  and require the queue to drain. Popup children have no persistent ID
  in the HTTP inspector: ambiguous multiple entries are refused instead
  of blindly dismissed. Use a disposable session without concurrent UI
  input so unrelated popups cannot replace the observed child. The older
  direct Go `/api/open` path tested in dev.11 did not emit C's exact
  `Opening <URL>` line. For a known named Go session, an observed transition
  from a different URL can stand in for that line; unrelated logs or an
  unchanged URL cannot. The dev.23 probe on Go `0b50419` now verifies
  same-page navigation with the fresh trace (see dev.24).
- Reload steps require the same fresh GLW/JS logs as `mdev reload`.
  Every tracked development plugin must have a fresh JS outcome.
  Go 8.4.6 did not emit per-plugin outcomes for `ReloadData` in the older
  live check below. The then-current Go master audit found the direct
  action routed to page reload, not the dev-plugin reloader. The dev.23
  probe verifies both JS reload and watch on `0b50419` (see dev.24).
  Missing evidence after `ReloadData` still fails.
- The eight pinned Python definitions use only supported steps:
  `health`, `open` (including `expect_popup`), `preview`, `action`,
  `reload`, `assert_prop`, `assert_log`, `shot` and `sleep`.
  Other verbs are rejected by name. Missing child checks consult the
  parent first, so `preview-demo` cannot add the missing node it is
  supposed to check for. In `all`, keyboard and clean reload baseline
  checks precede preview and its log/staging side effects. Python's
  collection/reporting and GDB wedge
  handling are not ported.

  **Historical (dev.11):** dev.14 added native GDB-backed failure bundles
  and wedge diagnostics. Exact Python collection/reporting still differs.

References: pinned [smoke.py](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools/mdevlib/smoke.py),
[harness.py](https://github.com/Buksa/movian/blob/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools/mdevlib/harness.py)
and [scenario JSON](https://github.com/Buksa/movian/tree/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools/smokes).

| Regression | Guard | Red check |
| --- | --- | --- |
| Source discovery misses nested views/JS or reads ignored directories | `TestCheckViewsCLI`, `TestCheckJSCLI` | Restored restricted discovery and removed directory skipping separately: the view fixture failed. |
| An empty search passes accidentally or cannot be explicitly allowed | `TestCheckEmptyDiscovery` | Forced empty success and disabled the opt-out separately: both failed. |
| An include diagnostic is repeated or an affected input falsely passes | `TestCheckIncludeDiagnosticOnce` | Disabled deduplication: the shared diagnostic appeared twice. |
| Smoke fails to launch or clean up its own session | `TestSmokeNamedAutoStart` | Disabled auto-start and cleanup separately: fresh run failed, then left the lease held. The guard also checks reuse, replacement safety, required plugins and public receipt redaction. |
| A route is called parked without a fresh attributable popup, or the wrong popup is answered | `TestSmokePopupLifecycle` | Removed baseline/ready checks and changed Cancel to Ok separately: the test detected false attribution or wrong action. |
| A popup POST is mistaken for release | `TestSmokePopupLifecycle` | Skipped HTTP status and drain checks separately: rejected dispatch or a stuck queue was misreported. |
| Reload passes without fresh per-plugin evidence, accepts compile/GLW errors, or Go lacks a diagnosis | `TestSmokeReloadEvidence`, `TestSmokeReloadAttachedGoDiagnostic` | Removing each check made the corresponding failure or Go diagnostic assertion fail. |
| A Go popup route waits for a C-only trace or accepts stale same-page state | `TestSmokePopupLifecycle/{go-transition,go-same-page}` | Removed the owned-Go transition fallback and then its different-prior-URL guard: the former rejected a real transition, the latter falsely accepted stale state. |
| An absent assertion mutates the inspected tree by requesting a missing leaf | `TestSmokeAbsentPropDoesNotReadMissingLeaf` | Bypassed parent inspection: the fixture observed the unwanted GET. |
| Keyboard/reload baseline runs after a test changes its prerequisites | `TestSmokeSuiteBaselineBeforePreviews` | Removed baseline ordering; reload was in the wrong position. |
| A 404 property cannot satisfy a null expectation | `TestSmokeMissingPropMayMatchNull` | Removed the 404-to-null conversion: the assertion timed out. |

Live Movian Go 8.4.6 (Linux/Xvfb, isolated loopback): `smoke run all`
auto-started with the pinned plugins and stopped its own session. Six
of eight definitions passed: health, keyboard-mode, reload-clean,
preview-demo, preview-pilot and popup-parks-route. The popup route
logged `answer=false` and the next clean route opened. `open-home`
failed because the direct `/api/open` path in this build did not emit
C's exact `Opening <URL>` line to verify a same-page open, and `js-reload` failed with the explicit missing-evidence
diagnostic. These are observations on that older Go build, not M7 results;
the dev.24 entry records newer evidence.

Dev.11 did not run all eight on M7 against the historical Python
baseline. For a matched comparison, pay particular attention to the
parked route running again after Cancel, JS reload logs for the loaded
viewpreview plugin, and the before/after node count in `preview-demo`.

## Changes (0.2.0-dev.12)

Native LSP only; no changes to the named session, attach, preview, run,
check, X11 or smoke contracts. The Python LSP/doctor and Python-only LSP
scenario scripts remain frozen reference tools, not Go dependencies.

- Direct editor launch uses the same core resolution as `mdev core`: explicit
  `--core`, then `MOVIAN_CORE`, then SDK configuration. Relative overrides
  for the analyzer and metadata resolve from the caller's directory. The
  analyzer runs in C core cwd with the editor workspace as `--root`, core
  `glwskins/flat` as `--skin`, and two seconds per invocation. Source-adjacent
  snapshots preserve relative GLW includes. If that directory cannot be
  written, a temporary snapshot uses confined, existing absolute paths for
  relative include/import targets, or reports why it cannot preserve the
  include. Snapshots are removed on success, failure and cancellation.
- JSON-RPC still advertises full sync with open/close and save text; ranged
  changes are rejected. Work is debounced (100 ms) with at most two analyzer
  workers and one in-flight generation per document. Edits, close/reopen and
  shutdown supersede old work. Framing and publication are serialized; stdout
  is protocol only.
- GLW runs C `--check` plus tolerant `--tokens`; JS runs Duktape `--js`.
  The C exit-1 diagnostic object without `ok` is a rejection, not a broken
  executable. Diagnostics use the actual included URI and UTF-16 line
  length, with separate owners when more than one buffer includes it.
  Included diagnostics do not borrow the including buffer's version.
  Operational errors are labelled `movian-lsp`, not syntax errors.
- Unchanged buffer/config/content fingerprints reuse results. Polling
  (about 1.5 s for an idle buffer) detects analyzer and metadata replacements
  and transitively changed literal GLW include/imports, including missing
  files that appear later. Reads are bounded by depth, file count and
  bytes; over-budget include graphs are periodically reanalyzed instead of
  treating an incomplete fingerprint as a cache hit. Included source
  reflects saved disk content, not unsaved edits in a different buffer.
  Last successful local tokens retain their corresponding text if lexing
  fails. Workspace filenames are confined and deterministically bounded
  (20,000 entries / 2,000 on-disk matches); open macros are additive.
- The editor supports metadata hover and source locations, literal
  include/import and local macro definition, JavaScript `require` targets
  (including already-suffixed relative `.js`), token-backed GLW outline,
  contexts for completion and nested/multiline call signature help.
  One intentional resolution difference: `skin://` uses the selected real
  analyzer skin (core flat), with no editor-only workspace skin override.
- Native doctor checks the analyzer, linked-object depfiles and source
  freshness, the binary's embedded Makefile selection, and metadata
  availability. Its framed probes exercise full sync and shutdown,
  metadata-exact widget labels, valid/invalid GLW and JS, JS save clearing
  and module definition. Exact Python doctor text is not an API; generator
  freshness, `.d.ts` and runtime-oracle checks are **not checked**.

### Dev.12 regressions

| Behavior | Test | Failure guarded against |
| --- | --- | --- |
| Full sync, lifecycle and framing | `TestLSPFullSyncAndLifecycle`, `TestNativeLSPStdio` | A ranged or old-version edit overwrites the buffer, premature requests are accepted, or oversized, duplicated and truncated headers pass. |
| Debounced analysis, async protocol, generations, close/reopen and shutdown | `TestLSPDebounceGenerationAndFraming` | A slow first check blocks requests, superseded work starts, an old instance's diagnostics arrive after a newer edit/reopen, response frames interleave, or cancellation leaves snapshots. |
| Shared included URI, UTF-16 range and ownership | `TestLSPDependencyCacheAndSharedDiagnostics`, `TestLSPMovesIncludeClaim` | An error is reported against the including buffer, inherits its version, clears the remaining owner, or sticks to an old included target after edit/close. |
| Cache hits and dependency invalidation | `TestLSPDependencyCacheAndSharedDiagnostics`, `TestLSPRealAnalyzer` | An unchanged fingerprint reruns the analyzer; a saved include edit or analyzer/metadata replacement does not invalidate a parent that was not edited. |
| C argv, missing/slow analyzer, read-only source root | `TestNativeLSPAnalyzerInvocation`, `TestLSPDebounceGenerationAndFraming`, `TestLSPAnalyzerFailuresAndReadOnlyFallback` | Wrong working directory/root/skin/mode, missing/timed-out analyzer passes or claims a syntax error, or a safe relative include loses its base in fallback. |
| Tolerant tokenizer and source provenance | `TestLSPKeepsLastGoodTokens`, `TestNativeLSPSymbolTokenProvenance` | Last-good symbols vanish or use ranges from the wrong buffer; foreign included symbols leak into a document's outline. |
| Editor contexts, symbols, navigation and UTF-16 | `TestNativeLSPEditorContract` | Missed unopened filename, wrong outline/hover, completions in comments/strings/unknown contexts, future macros, bad include edit, wrong signature argument or missing/unsafe JS definition. |
| SDK-only direct command and precedence | `TestLSPDirectSDKCoreResolution` | A plugin checkout cannot start the native server without the shim, or SDK/environment takes precedence over an explicit core. |
| Doctor validates binary, deps, selection and native editor probes | `TestNativeLSPDoctorRejectsStaleBuildAndBrokenProbes`, `TestNativeLSPDoctorAcceptsCAnalyzerRejection`, `TestNativeLSPDoctorUsesTemporarySnapshot` | Missing/nonexecuting or stale binary, missing/empty depfile or source, mismatched selection, invalid accepted input, broken analyzer output, missing metadata, or leaked temporary fixture produce a false pass. |

Red checks were run in throwaway worktrees. Removing debounce or cancellation,
cache reuse, each of the three dependency inputs (include, analyzer and
metadata), owner merging, stale URI clears, last-good token reuse, the
read-only rewrite, timeout reporting, explicit core precedence or ranged
edit refusal failed the corresponding tests above. Replaying the editor
contract on dev.11 caught editor behavior gaps; allowing foreign tokens
failed the provenance test. Bypassing source/depfile, freshness or selection
validation made the doctor failure fixtures falsely pass.

### Verification and live acceptance

- Go **1.23.12** (Linux amd64): `go vet ./...`, `go test -count=1 ./...`,
  `go test -race -count=1 ./...` and `go build ./cmd/mdev`. Release
  cross-builds use `CGO_ENABLED=0`, `-trimpath`, `-ldflags='-s -w'`:
  `linux/amd64 → mdev-linux-amd64`, `darwin/arm64 → mdev-darwin-arm64`,
  `windows/amd64 → mdev-windows-amd64.exe`,
  `freebsd/amd64 → mdev-freebsd-amd64`. Non-Linux binaries were not executed.
- The real C analyzer at the pinned core revision passed
  `TestLSPRealAnalyzer` (include rejection, URI/range, token outline,
  dependency-only clear and Duktape rejection/save) and the end-to-end
  native doctor (64 build inputs, 12 linked objects). Run the optional test
  with `MDEV_TEST_C_CORE` and `MDEV_TEST_C_ANALYZER` set to that checkout
  and executable. Neither test launches Movian.
- **Owner live check:** In a disposable plugin workspace, launch the editor
  via the SDK shim and then with direct `mdev lsp --stdio` using SDK config
  only. Open a view containing an include, trigger and clear an error by
  saving the include without editing its parent, and verify symbols,
  completion and relative JS jumps in the editor. Then on **M7** render
  the repaired view (including a relative asset) and verify the plugin's
  JS loads and runs. On **Movian Go** repeat the same render and JS
  behavior on its GLW/goja runtime; record any differences from the
  C analyzer instead of counting an offline pass as runtime approval.
  Dev.12 did not launch either runtime, and the earlier dev.11 smoke
  results are not new evidence for this build.

## Changes (0.2.0-dev.13)

LSP review fixes only, plus ignoring its temporary snapshots in the view
watcher. No GDB work, generator, `.d.ts` changes, preview changes, GitHub
release, or Python removal.

- Doctor canonicalizes both the depfile paths and expected sources before
  checking whether a dependency belongs to the core or is present in the
  depfile. Missing paths are still checked, including paths under an
  existing symlinked parent. Changing the core's spelling no longer makes
  a healthy build stale. An actual newer input still fails, with an mtime
  hint for checkouts.
- GLW code/comment/string provenance and outline ranges are computed in a
  linear pass over the text instead of restarting at byte zero for every
  macro or token. Workspace filename walking no longer holds the shared
  analysis lock; it skips dot, `node_modules` and `build*` directories.
  Workspace and include completion results remain bounded and confined.
- The scheduler uses the next due time and a shared dependency poll, not a
  25 ms idle tick. Only `.view` and `.js` are analyzed. Analyzer, metadata and
  include data are stat-keyed by path, size, mtime, mode and file identity;
  unchanged files are not re-read or re-hashed. Parsed metadata is reused
  while its digest is unchanged. Definitive successes and syntax rejections
  can be cached; operational failures retry without an edit. Retry/oversize
  graph backoff caps at 24 seconds and does not republish identical
  diagnostics. Another open buffer's included-file claim stays visible
  during its reanalysis; stale work cannot overwrite a newer generation.
- Simple snapshots go to system temp. Snapshots stay beside source only for
  relative GLW includes/imports or literal relative JS requires. The
  read-only GLW fallback still rewrites confined relative paths; a read-only
  JS fallback explicitly notes that the base was not preserved and Duktape
  only checked syntax. The watcher ignores `.movian-lsp-*`. Startup sweeps
  generated, regular snapshots older than 10 minutes **within the
  workspace** only (not symlinks, neighboring workspaces or system temp).
- Outside-root include diagnostics give only a path and generic reason,
  never the analyzer's error text. On Unix, analyzer inputs are opened
  nonblocking and checked on the opened descriptor for regular-file type.
  Successful analyzer exit is not relabelled as a timeout if the deadline
  races with completion. Frame lengths accept decimal digits with one
  optional conventional separator space, not signs or extra padding.

### Dev.13 regressions

| Behavior | Test | Failure guarded against |
| --- | --- | --- |
| Canonical doctor paths and freshness | `TestNativeLSPDoctorAcceptsSymlinkedPrerequisites`, `TestNativeLSPDoctorRejectsStaleBuildAndBrokenProbes` | A valid symlink-spelled build fails, or a missing/stale prerequisite is mistaken for valid. |
| Linear GLW outline | `TestLSPMacroSymbolsLinear`, `TestNativeLSPSymbolTokenProvenance` | A 20,000-line buffer stalls framed requests or comments and strings create phantom macros. |
| Workspace walk concurrency and pruning | `TestLSPWorkspaceWalkDoesNotBlockAnalysis`, `TestLSPWorkspaceSymbolsSkipsGeneratedTrees`, `TestLSPPathCompletionCapsDirectoryScan` | A blocked filesystem walk prevents a fresh diagnostic; generated trees or too many entries enter completions/index. |
| Transient failure and unsupported buffers | `TestLSPTransientAnalyzerRetries`, `TestLSPSkipsUnsupportedBuffers` | Timeout is cached forever or an unrelated extension starts analysis. |
| Shared fingerprints and parsed metadata | `TestLSPInputCacheAcrossPolls`, `TestLSPDependencyCacheAndSharedDiagnostics` | Idle polls reopen unchanged shared inputs, identical metadata reparses, or a same-size/same-mtime replacement stays hidden. |
| Stale analyzer result guard | `TestLSPNoStalePublishWithUncancelledAnalyzer` | An analyzer that finished after edit or close/reopen sends an obsolete diagnostic despite stable disk fingerprints. |
| Backoff and shared claim continuity | `TestLSPUncacheableAnalysisBacksOff`, `TestLSPPendingOwnerKeepsSharedDiagnostic` | A deep graph repeats identical publications, or closing one owner clears another owner's in-flight include. |
| Snapshot placement and read-only JS | `TestLSPSnapshotPlacementAndReadOnlyJS`, `TestLSPAnalyzerFailuresAndReadOnlyFallback` | A simple buffer rewrites the plugin directory, relative inputs lose their source base, or a read-only fallback claims full module checking. |
| Watch scan and startup sweep | `TestLSPSnapshotSweepAndWatchExclusion` | Snapshots trigger reload or a stale one persists; current snapshots, unrelated entries and symlinks must stay untouched. |
| Confinement of diagnostic text | `TestLSPUnconfinedDiagnosticDoesNotRepeatAnalyzerText` | An unconfined analyzer message leaks into an editor diagnostic. |
| Input file type and deadline handling | `TestLSPNonregularInputDoesNotBlock`, `TestLSPInvocationKeepsSuccessAtDeadline` | A nonregular input stalls a worker or success at the deadline is reported as timeout. |
| Framed lengths | `TestLSPLengthUsesUnsignedDecimal`, `TestLSPFullSyncAndLifecycle` | Signed or padded Content-Length is accepted, or canonical frames stop working. |

The regressions above were exercised with stand-alone reversions or against
dev.12 where appropriate: the old outline exceeded the generous 1.5 s
test budget, the walker mutation blocked a versioned diagnostic, removing
the post-lock owner/generation guard published an uncancelled old result,
and the unguarded cache did not clear a timeout without an edit. Targeted
cache, metadata, pending-claim, placement, sweep, watcher, privacy and
framing mutations also failed their respective cases.

### Dev.13 verification and live acceptance

- Gates: Go **1.23.12** on Linux amd64, `go vet ./...`, `go test -count=1 ./...`,
  `go test -race -count=1 ./...`, native `go build ./cmd/mdev` and four
  `CGO_ENABLED=0` cross-builds with `-trimpath -ldflags='-s -w'`:
  `linux/amd64 → mdev-linux-amd64`, `darwin/arm64 → mdev-darwin-arm64`,
  `windows/amd64 → mdev-windows-amd64.exe`,
  `freebsd/amd64 → mdev-freebsd-amd64`. Only the Linux binary was executed.
- Three local Linux stdio runs returned all 20,000 real macro symbols
  (about 4.10 MB per response) in **54–91 ms** from request to complete
  frame, excluding client JSON decoding. This is an observation, not a
  timing guarantee; the regression has a generous timeout.
- Offline on the pinned real C analyzer, run the framed editor
  integration and doctor (64 build inputs, 12 selected objects), including a depfile using a symlinked
  core path. These do not start Movian.
- **Owner re-run:** run `mdev lsp doctor` on the same healthy C build both
  by its symlink and by its resolved checkout path; then use the SDK shim
  in a real editor with a large GLW file and several open plugin files.
  Check that completion stays responsive, saved include edits clear
  diagnostics without a parent edit, and an adjacent snapshot does not
  trigger a watch reload.
- The owner previously verified that M7 and Movian Go accepted the preview
  route and ran plugin JS. The reported white center did **not** establish
  that the label or the relative asset was actually rendered. This round
  did not change or run preview. Independently rerun the same plugin/view
  on **M7 and Movian Go** and inspect the screenshot for both a known
  visible label and the relative asset; route acceptance alone does not
  count as a rendering pass.

## Changes (0.2.0-dev.14)

### LSP review follow-ups

- Cache stat keys include change time on Unix (platform fields differ).
  A same-size write with restored mtime or a reused inode does not preserve
  stale content. A just-read mtime within two seconds is treated as racy and
  rechecked at the next poll. Other hosts keep their portable file identity
  plus the racy-mtime rule.
- Sweep tests now age the symlink itself and put an old generated-looking
  snapshot behind a symlinked directory. Neither link nor target is swept.
- The backoff ceiling is eight seconds. While waiting, the usual 1.5-second
  poll remembers observed shared and include marks; changes to those marks
  interrupt backoff. Dependencies beyond the graph's scan bounds can still
  wait for a normal retry. These are scheduling bounds, not a guarantee on
  queue time or analyzer execution.

### Optional GDB diagnostics

- The host is Go. It uses a narrowly scoped, newly authored Python bridge
  inside external GDB, compatible with the [pinned C inventory and event
  workflow](https://github.com/Buksa/movian/tree/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools/gdb).
  It does not run a Python CLI, use local GDB startup scripts, change ptrace
  sysctls, or execute a scenario script on a debugger thread. Normal mdev
  and editor commands do not depend on GDB or Python.
- `mdev gdb capture` starts a new named Linux C session under GDB using
  the existing private profile and ownership lease. The helper arms
  inventory-selected non-stopping probes (including mandatory ones), holds
  the inferior pre-main until its exact pidfd is pinned and acknowledged,
  and records bounded thread/arguments/stack observations, bound/unbound
  probes, rate-limit markers, debugger/inferior exits and emergency-eject
  evidence. An unacknowledged inferior does not continue into the program.
- `mdev gdb analyze` validates one ordered JSONL run and emits a native JSON
  report with init/fini order, debugger-observed thread events, graph evidence
  classes and resource comparisons correlated by context. Missing/unbound
  or rate-limited evidence cannot prove balance. Exit status zero means a
  report was generated, not that balance was proved. Mermaid rendering
  and exact Python output/JSON shape are not reproduced.
- `mdev gdb scenario s3|s4` owns a fresh name, drives verified HTTP
  reload/Quit outside GDB, and requires ordered current-run probes, natural
  inferior and debugger success, and release of original ownership. S3
  also requires the reference plugin's fresh reload marker. It does not
  stop or restart a previously running named session.
- Failing smoke saves a private bounded artifact bundle (path on stderr):
  step transcript, log tail, witnessed state, dump/result when applicable
  and final ownership observation after permitted cleanup. The original
  step JSON and exit-code distinctions are preserved. A configured
  remote target never acquires a local PID. An existing non-collector
  instance is not reactively attached or stopped.
- Collector requests use the already attached debugger and match the
  private session, request and sender IDs, GDB and inferior birth times,
  tracer relation and confined output. Only a matching fresh requested
  SIGSTOP is resumed without delivery. An unrelated SIGSTOP remains
  pending in GDB; real crash and other stop signals are not silently
  suppressed. Attach failure cannot fall through to a second debugger.
  For other sessions started by this smoke, reactive capture is bounded
  best effort; Go and GDB revalidate the original identity before attach
  and GDB revalidates before reading frames. Linux's GDB/ptrace attach uses
  numeric PIDs, not a pidfd attach API. Missing or failing debugger, timeout,
  zero frames, stale PID and exited process are explicit outcomes, not
  fabricated backtraces. Copy any bundle you need before the OS cleans temp.
- Linux requires working pidfds for launch ownership and attached capture.
  Linux reactive capture uses Python-enabled GDB for the identity check.
  macOS, FreeBSD and Windows builds support offline analysis, not live
  collector/attach. The frozen scripts remain available on the historical
  checkout; external manual crash diagnosis is separate. No .d.ts, metadata,
  preview, runtime-oracle or packaging workflow was ported in this round.

### Dev.14 regressions

| Behavior | Test | Failure guarded against |
| --- | --- | --- |
| Stat freshness and racy mtime | `TestLSPCacheRehashesRacyMtime`, `TestLSPCacheCtimeDetectsRestoredMtime`, `TestLSPCacheCtimeDetectsReusedInode` | Restore or inode reuse hides changed bytes; a recent mtime skips revalidation. |
| LSP retry interruption and symlink sweep | `TestLSPFileMarksResetPersistentBackoff`, `TestLSPSnapshotSweepAndWatchExclusion` | Input changes wait out stale backoff; old symlink disappears or its directory target is traversed. |
| C launch, readiness and probe coverage | `TestGDBCollectorInventoryAndLaunchCommand`, `TestGDBCollectorReadinessRejectsForeignTracerAndReusedPID`, `TestGDBCollectorBridgeEventsAndMandatoryRateLimit`, `TestGDBCollectorBridgeKillsStoppedInferiorWithoutAck`, `TestGDBCaptureMissingDebuggerDoesNotStartInferior` | Mandatory probes are lost, trace hooks stop execution, bogus identity or ACK opens an inferior, or missing GDB starts a normal process as if capture worked. |
| JSONL analysis | `TestGDBAnalyzeOrderedLifecycleAndBalance`, `TestGDBAnalyzeNonVacuousBalance`, `TestGDBAnalyzeRejectsInvalidOrMixedRuns` | Wrong lifecycle order, mixed evidence or unrelated/absent resource events give a false balance. |
| Historical S3/S4 | `TestGDBScenarioRequiresFreshOrderedEvidence`, `TestGDBScenarioFixtureMarkerIsExact`, `TestGDBScenarioLeavesExistingSessionUntouched`, `TestGDBScenarioPIDWitnessDistinguishesReuse` | Stale or unordered probe data, missing marker, forced/signal/debugger exit or still-owned PID can pass; a foreign or existing instance is changed. |
| Capture protocol and stop signals | `TestGDBWedgeCollectorMatchedRequest`, `TestGDBWedgeCollectorRejectsStaleIdentitiesAndPaths`, `TestGDBWedgeBridgeRejectsUnmatchedRequests`, `TestGDBWedgeBridgePreservesSignals` | Stale/replayed identity or escaping output is accepted; unrequested SIGSTOP or crash evidence is suppressed. |
| Reactive capture and smoke ownership | `TestGDBWedgeReactiveObservations`, `TestSmokeOwnedFailureCapturesBeforeCleanup`, `TestSmokeConfiguredFailureDoesNotLaunchDebugger`, `TestSmokeNamedAutoStart` | Missing, refused, failed, timed-out or empty debugger is a false success; stack capture runs after cleanup; configured or pre-existing process gets attached or stopped. |

### Verification and owner re-run

- Go **1.23.12** on Linux amd64: `go vet ./...`, `go test -count=1 ./...`,
  `go test -race -count=1 ./...`, `go build ./cmd/mdev`. Four release builds
  use `CGO_ENABLED=0`, `-trimpath` and `-ldflags='-s -w'`:
  `linux/amd64 → mdev-linux-amd64`, `darwin/arm64 → mdev-darwin-arm64`,
  `windows/amd64 → mdev-windows-amd64.exe`,
  `freebsd/amd64 → mdev-freebsd-amd64`. Non-Linux outputs were not run.
- Deterministic process, protocol and embedded-API fixtures test these
  paths without starting Movian. Real GDB is not established by those
  tests. On the owner's **Linux C/M7 development build**, verify a
  Python-enabled debugger, symbol/inventory resolution before `main_init`,
  S3 fresh plugin reload, S4 natural exit and lease release. Intentionally
  wedge only a fresh disposable collector fixture, check matched
  request/resume and nonempty real frames (if available), and check a
  separate deliberate crash signal is preserved. A stripped M7 build may
  not bind mandatory probes and must not count as full evidence.
- On **Movian Go**, run the existing named smoke against a disposable
  instance and check the non-collector failure bundle with and without
  GDB permissions. Do not use the C inventory/collector for Go. On both
  runtimes preview remains unmodified; inspect a fresh screenshot for the
  known label and relative asset instead of counting accepted navigation
  as proof of rendering.
- In the editor, save a changed include while a parent is retrying. Known
  marks are checked on the 1.5-second poll plus worker time; a file outside
  the bounded dependency walk can wait for the capped eight-second retry,
  plus queue and analyzer time.

## Changes (0.2.0-dev.15)

Review/live-check fixes only. The supplied dev.14 report established
pre-main capture, S3/S4, a 231-frame matched dump and resume, named
smoke bundles on M7 and Movian Go, and honest reactive attach refusal
with GDB 15.1. Those are **dev.14** results, not a live claim for this build.

- Only the invocation owning a freshly started smoke session can request
  debugger capture. Existing collectors are neither signalled nor stopped.
  Failure bundles use the supplied `--out-dir` (otherwise system temp);
  every failed `smoke run` retains the step transcript and diagnostic
  outcome when the directory can be written. Configured and other
  non-owned endpoints receive no diagnostic HTTP requests after failure.
- The collector retains evidence for a sent stop while it is outstanding.
  A delayed expired stop with the exact witnessed request and sender
  releases without delivering SIGSTOP and without pretending to capture
  fresh stacks. Unrelated stops remain held; the bridge bounds the hold
  and does not rely on `kill -CONT`.
- The collector uses the full readiness budget (default 90 seconds,
  at most two minutes). The startup ACK is refused for missing mandatory
  probes unless `--allow-missing-probes` was explicitly selected.
  Public launch and session JSON consistently strip debugger, process
  birth and collector state paths; explicit `gdb capture` prints only
  its trace path to stderr. The private launch receipt remains exact.
- Reload comparison measures **reload parity**, not leak-freedom. In-window
  context-less operations on any thread are unattributed. Structural plugin
  events do not decide resource parity. Reported missing/rate-limited/
  suppressed evidence remains indeterminate, not a balance proof.

- A truly unrelated held stop is aborted after 30 seconds or supervisor
  death, and only the exact still-traced inferior can be killed. An expired
  request with no verifiable sender (for example, after PID reuse) is not
  treated as a match. No signal workaround bypasses ptrace policy.
- JSONL is capped at 16 MiB, with at most 512 debugger starts and 512 exits
  for threads. A truncation marker and reserved final evidence make
  incompleteness explicit. A named session keeps its newest five recognized
  collector runs; unverified and still-live directories are not pruned.
  Confirmed inferior termination is recorded with signal name and number
  in JSONL and the debugger exit sidecar, separately from GDB's own exit
  status. A mere stopped signal does not prove termination.

### Dev.15 regressions

| Behavior | Test | Failure guarded against |
| --- | --- | --- |
| Existing collector, configured endpoint and bundle output | `TestSmokeExistingCollectorIsNotSignalled`, `TestSmokeConfiguredFailureDoesNotLaunchDebugger`, `TestSmokePreflightRetainsBundleUnderOutDir`, `TestSmokeCollectorBundleUnderOutDir` | Existing collector reaches the stop callback; configured target gets post-failure traffic; artifacts escape the requested output parent. |
| Late stop, unrelated stop, held stop bounds, reactive tracer check | `TestGDBWedgeRetainsLateStopWitness`, `TestGDBWedgeBridgePreservesSignals`, `TestGDBWedgeReactiveObservations`, `TestGDBWedgeBridgeRejectsUnmatchedRequests` | Timed-out stop loses its witness or is dumped; a real unrelated stop is suppressed; debugger death/deadline leaves a held inferior indefinitely; an already traced process gets a reactive debugger. |
| Actual supervisor entry and public receipt | `TestCollectorSupervisorIntegration` | Wrong or reused identity passes after pin or just before signal; refused pidfd accepts launch; debugger exit reports success while inferior lives; private fields leak or launch clamps the readiness budget. |
| Ownership and mandatory probe ACK | `TestGDBCollectorRejectsMismatchedParentDespiteMatchingTracer`, `TestGDBCollectorRefusesAckWithoutMandatoryProbes`, `TestGDBCollectorBridgeKillsStoppedInferiorWithoutAck` | Same tracer but wrong parent passes; incomplete mandatory probe set runs without an explicit override. |
| Signal, trace caps and retention | `TestGDBCollectorReportsConfirmedTerminationNotMereStop`, `TestGDBCollectorBoundsThreadEventsAndJSONL`, `TestGDBCollectorPrunesOnlyCompletedOwnedCaptures`, `TestGDBAnalyzePreservesInferiorSignalNumber` | SIGABRT loses its signal number or a handled stop is mislabeled fatal; thread logs grow without bound; pruning touches unrelated data or fails to expire old captures. |
| Reload evidence and LSP edit retry | `TestGDBAnalyzeNonVacuousBalance`, `TestLSPSameTextSaveCancelsRetryDeadline`, `TestLinuxProcessParsersPreserveMissingTracerAndBirth` | Destroy-probe, rate-limit, suppression, unattributed and structural-only cases get a false parity result; an edit does not replace a backed-off deadline; unreadable tracer becomes untraced. |

### Dev.15 verification and owner re-run

- Go **1.23.12** on Linux amd64: `go vet ./...`, `go test -count=1 ./...`,
  `go test -race -count=1 ./...`, `go build ./cmd/mdev`. Release builds
  use `CGO_ENABLED=0`, `-trimpath`, and `-ldflags='-s -w'`:
  `linux/amd64 → mdev-linux-amd64`, `darwin/arm64 → mdev-darwin-arm64`,
  `windows/amd64 → mdev-windows-amd64.exe`,
  `freebsd/amd64 → mdev-freebsd-amd64`. Non-Linux binaries were not run.
- On **Linux C/M7** with real GDB, rerun default-timeout pre-main capture,
  S3 reload and S4 natural exit. On a disposable *new* named collector
  launched by `smoke run --gdb-collector`, trigger the intentional smoke
  failure and confirm real frames and release before owned cleanup.
  Repeat with an existing collector and confirm no request is sent and its
  process remains live. Verify SIGABRT in both JSONL and the exit sidecar
  on a separate disposable owned fixture. Do not change any ptrace sysctl.
- On **Movian Go**, rerun the intentional failure with a new normal named
  session and `--out-dir`. Confirm preserved smoke exit code, bounded
  transcript/log bundle, and honest reactive result even when attach is
  refused. No C collector is used for Go.
- No Movian was started here. The LSP retry-after-edit check is automated;
  the longest scheduled retry remains eight seconds plus processing time.

## Changes (0.2.0-dev.16)

Fixes from the independent dev.15 review and the owner's Linux M7/GDB
15.1 run. That run verified startup, S3/S4, ownership, matched dump/resume,
failure bundles, and a quick LSP retry after editing an include. It did
not verify exit signal telemetry or display isolation.

- `cmd/mdev` tests start with a private HOME, XDG state/config/cache/data
  and temp tree and no ambient Movian or display selectors. The intentional
  offline core/analyzer fixture opts in via `MDEV_TEST_C_CORE` and
  `MDEV_TEST_C_ANALYZER`. The capture flag guard is tested without entering
  binary discovery or launch. Fixture cleanup joins the client and
  drains its own subprocesses; on Linux the package test runner fails if
  its run-marked descendants survive cleanup. This is test-only isolation
  and does not inspect or stop other Movian sessions. On other hosts tests
  still isolate their environment and clean up direct children, without the
  Linux procfs audit.
- `run --display :N` and smoke's named auto-launch use that local X11
  display, remove ambient `WAYLAND_DISPLAY` and `WAYLAND_SOCKET`, and set
  `GLFW_PLATFORM=x11` and `GDK_BACKEND=x11`. No selector leaves a person's environment alone;
  an agent needs a private Xvfb or `--allow-desktop` (see the README).
  Preview only attaches to the existing named session. These headless
  runs do not cover Wayland-only Movian Go paths.
- The pinned C core's Linux trap handler registers SIGABRT and exits with
  `_exit(8)` after handling it (`src/arch/linux/linux_trap.c`, lines
  272, 349 and 405 at `6a1b1f773`). The bridge records the stop signal
  number and reports an observed explicit delivery followed directly
  by this exit as `signalEvidence:"delivered-fatal-stop"` in the exit
  event and both sidecars. The real exit code 8 is preserved; this is not
  kernel-reported termination by signal. A stop alone, or exit 8 alone,
  does not establish this inference.
- A stack-only service correlation remains visible in
  `operationsCorrelatedByStack`, but is excluded from create/destroy
  counts and cannot decide parity. **100%** of the context-less operations
  in the resource/service reload window must be attributed to a context
  (or ruled out by evidence) before the attribution blocker is cleared:
  even one undecided operation can change the verdict. This is necessary,
  not sufficient; the probe, window and stream coverage checks still
  apply. The supplied S3/S4 text reports indeterminate, but does not
  include the raw trace records needed to give measured operation counts
  or allocate the blocker between missing context and other evidence.
- The named client's handshake allows five seconds beyond the worst-case
  readiness deadline plus the collector's ten-second cleanup grace.
  The owned-process and private-witness checks are unchanged. The README
  makes the held-stop kill and expired sender behavior explicit.

### Dev.16 regressions

| Behavior | Test | Guard checked |
| --- | --- | --- |
| Package startup and leak detection | `TestMdevMainIsolatesDeveloperEnvironment`, `TestMdevMainReportsAndCleansLeakedMarkers` | An ambient fake core is discoverable or launched, or a deliberately leaked test child is not reported and reaped. |
| Capture parser, owned cleanup and reuse simulation | `TestGDBCaptureCannotDisableCollector`, `TestCollectorSupervisorIntegration`, `TestSmokeNamedAutoStart` | Collector can be disabled; rejection after pin or refusal to pin leaves a fixture behind; outstanding smoke client or detached replacement escapes cleanup. |
| Explicit vs ambient display | `TestRuntimeExplicitDisplayEnvironment`, `TestSmokeNamedAutoStartExplicitDisplay` | Explicit display is ignored or leaks Wayland; implicit display is rewritten; invalid remote display passes; smoke fails to forward the selector. |
| Delivered fatal signal and default reserve | `TestGDBCollectorReplaysCTrapExit`, `TestGDBCollectorReportsConfirmedTerminationNotMereStop`, `TestGDBCollectorExitEvidenceGuards`, `TestGDBCollectorDefaultByteReserve` | Stop or exit loses SIGABRT/6, app exit 8 is replaced, an intervening stop or unsupported footer evidence becomes terminal proof, or the actual 64 KiB reserve fails to protect final evidence. |
| Prune guards and supervisor wiring | `TestGDBCollectorPruneGuardFixtures`, `TestGDBCollectorSupervisorPrunesOnExit` | Live debugger or inferior, wrong mode/UID, mismatched session, invalid suffix, or current capture can be removed; supervisor never prunes after exit. |
| ACK and held-stop kill | `TestGDBCollectorAcknowledgesOnlyFirstCurrentSessionEvidence`, `TestGDBWedgeBridgePreservesSignals` | ACK accepts wrong sequence or session; held-stop cleanup kills after selected PID, birth, or tracer changes. |
| Existing named smoke failure sends no diagnostic HTTP | `TestSmokeNamedExistingFailureSendsNoDiagnosticHTTP` | Smoke observes the requested failing step but then sends further HTTP requests to a preexisting named target. |
| Stack inference is diagnostic only | `TestGDBServiceStackCountIsDiagnosticOnly` | A stack guess contaminates context-correlated parity counts or becomes evidence of parity. |
| Ready timeout cap and handshake margin | `TestNamedReadyTimeoutRejectsOverTwoMinutes`, `TestNamedHandshakePreservesLateGDBDiagnostic` | More than two minutes reaches binary discovery, or the client drops a late startup error instead of preserving the debugger diagnostic. |

### Dev.16 verification and owner re-run

- The guard reversions for exit telemetry, reserved bytes, pruning, ACK,
  held-stop identity, post-failure HTTP, service inference, display
  selection, timeout cap and handshake margin failed their mapped tests.
  The C exit test replays the observed stop/deliver/exit sequence; it does
  not substitute for real GDB. A hung fixture debugger was also exercised
  through the packaged CLI: the startup diagnostic survived and the
  exact child was reaped.
- On Linux, gate with Go **1.23.12** and `env -u DISPLAY -u WAYLAND_DISPLAY`:
  `go vet ./...`, `go test -count=1 ./...`, `go test -race -count=1 ./...`,
  and `go build ./cmd/mdev`. Release builds target Linux amd64, Darwin arm64,
  Windows amd64, and FreeBSD amd64; non-Linux binaries are not executed.
- On a disposable Linux **M7/C collector** with real GDB, verify the stop
  and exit JSONL and both exit sidecars print SIGABRT/6, preserving code 8
  when the pinned handler runs. Confirm S3 reload and S4 normal exit remain
  intact and continue to distinguish indeterminate resource evidence.
- On **M7 and Movian Go under WSLg**, retain ambient `WAYLAND_DISPLAY` and
  run a disposable named session with `--display :N` pointing to owned
  Xvfb. Check the child environment, that no window opens on the WSLg
  desktop, and that named preview or smoke uses the selected display.
  Without the flag, confirm the ambient display settings are unchanged.
- Run the package gates on the owner's machine for the no-survivor check.
  No real Movian/GDB run or sysctl change was used to establish the
  automated results here.

## Changes (0.2.0-dev.17)

The supplied dev.16 live report confirms display isolation for `run` and
named smoke, and confirms SIGABRT/6 with `delivered-fatal-stop` and exit
code 8 in the trace and both sidecars. S3 was not run: its CLI could not
select the isolated display while retaining the owner's ambient WSLg
environment. This round does not change the signal inference, collector
scope, or ptrace policy.

- `gdb capture` and `gdb scenario s3|s4` accept `--display :N` through the
  owned launcher. The launcher selects local X11, removes ambient
  `WAYLAND_DISPLAY`, and sets `GLFW_PLATFORM=x11` as for ordinary
  launches. GDB collection itself is still C-only. The display is only
  selected explicitly: config and automatic Xvfb are not selectors.
  Without the flag the environment is unchanged.
- Package tests isolate SDK configuration, Wayland socket/session
  selectors, X11 authentication, and the runtime directory. They retain
  the invoking Go toolchain's build and module cache locations and GOPATH
  before changing HOME and XDG paths. This is test-only isolation.
- The startup diagnostic fixture now arrives about four seconds after
  the ten-second cleanup grace, leaving about one second of the existing
  five-second margin. The production deadline is unchanged.

### Dev.17 regressions

| Behavior | Test | Reversion checked |
| --- | --- | --- |
| GDB launch display | `TestGDBOwnedDisplayEnvironment` (capture, S3 and S4; explicit and ambient) | Missing display forwarding, or ambient Wayland overridden without a selector. |
| Crash inference and offline analysis | `TestGDBCollectorReplaysCTrapExit/non-trap,stale-exit,stop-only`, `TestGDBCollectorExitEvidenceGuards/wrong-crash-exit-code`, `TestGDBAnalyzePreservesDeliveredFatalStopEvidence` | Non-trap delivery, a stale exit, or a stop without an exit is misreported; the exit-code guard or analysis provenance is dropped. |
| Full startup receipt margin | `TestNamedHandshakePreservesLateGDBDiagnostic` | Reducing the receipt margin from five seconds to one second drops the late startup error. |
| Test environment isolation and cache | `TestMdevMainIsolatesDeveloperEnvironment`, `TestMdevMainPreservesGoBuildPaths` | Inherited SDK config, desktop variables or runtime directory survive, or the effective Go cache paths are lost. |

### Dev.17 verification and owner re-run

- Go **1.23.12** on Linux: `go vet ./...`, `go test -count=1 ./...`,
  `go test -race -count=1 ./...`, and `go build ./cmd/mdev`. Release
  builds target Linux amd64, Darwin arm64, Windows amd64, and FreeBSD
  amd64. No live Movian or GDB was started here.
- Under WSLg, keep the usual display environment in the caller and pass
  `--display :N` to `gdb capture`, `gdb scenario s3` and
  `gdb scenario s4`, with fresh names and a previously started disposable
  Xvfb. Check the actual window/render on Xvfb and confirm none appears on
  the desktop. On S3 confirm the fresh plugin reload and clean quit, and
  on S4 confirm natural exit. Check that each owned process and its lease
  are gone.
- For a separate disposable C capture, verify that the exiting event
  belongs to the same `signal SIGABRT` step, not a later continue/exit
  step. The JSONL exit event and both sidecars should retain SIGABRT/6,
  `delivered-fatal-stop`, and exit code 8 on the pinned C handler.
- Save raw `events.jsonl` from both scenarios. For each S3 reload window,
  tally context-less **create / destroy** separately for `es-resource`
  (`es_resource_link` / `es_resource_unlink`) and `service`
  (`service_create`, `service_createp`, `service_create_managed` /
  `service_destroy`). Use the selected plugin cycle through the new
  `es_context_end`, not the full process lifetime. Report each unknown
  count over total observed for that direction and kind. A known
  resource pointer pair can attribute an unlink to its earlier link;
  a stack-only service match does not supply a context. S4 normally has
  no reload window; report that as not applicable, not zero unknowns.
  The supplied reports contain no raw event stream from which to compute
  these counts.

## Changes (0.2.0-dev.18)

- `mdev --version` now reports `0.2.0-dev.18`, so the SDK can match its
  version pin. The dev.16 and dev.17 binaries both reported
  `0.2.0-dev.15` despite their newer source rounds.
- The README documents the SDK's versioned download path, asset naming,
  and per-binary release checksums. The four binaries in the delivery ZIP
  already use the required names: `mdev-linux-amd64`, `mdev-darwin-arm64`,
  `mdev-windows-amd64.exe`, and `mdev-freebsd-amd64`. No release is published.
- The supplied dev.17 live M7 report confirms display isolation for S3,
  S4, and capture. The SIGABRT stop-to-exit interval was about 2.3 seconds
  as the handler printed its backtrace and threads exited. GDB's reported
  exit retained SIGABRT/6 and code 8; there is no collector fix in this
  round. S3 parity remains indeterminate because the context transition
  was not observed. A core probe is out of scope.

### Dev.18 regressions

| Behavior | Test | Reversion checked |
| --- | --- | --- |
| CLI version matches the latest port ledger round | `TestVersionMatchesPortLedger` | Restoring the dev.15 constant with the dev.18 heading in place fails both the constant and CLI output checks. |

### Dev.18 verification

- Go **1.23.12** on Linux: `go vet ./...`, `go test -count=1 ./...`,
  `go test -race -count=1 ./...`, and `go build ./cmd/mdev`. Release
  builds target Linux amd64, Darwin arm64, Windows amd64, and FreeBSD
  amd64. The packaged Linux binary's `--version` was checked directly.
- No GDB, LSP, or Movian runtime behavior changed; no live re-run was
  needed for the version fix.

## Changes (0.2.0-dev.19)

- The launch guard, collector and offline analyzer use the same lifecycle
  inventory resolver. S3 uses it for its test plugin too. Each artifact
  is resolved independently: prefer `support/devtools/lifecycle/`, then
  fall back to `support/devtools/gdb/` for older checkouts. The inventory
  must be a regular file, and the fixture must be a plugin directory with
  a regular manifest. Neither artifact may escape the checkout through
  symlinks; the fixture manifest must stay within its plugin directory.
- For the core metadata oracle recipe, `run --bypass-ecmascript-acl`
  forwards the existing C core switch only to an explicitly opted-in
  launch with a verified C checkout. The start URL stays last; a later
  `open` is not a replacement during navigator startup. A Movian Go
  target or `--core none` is rejected with exit 2. Preview does not
  enable the switch, and normal launches are unchanged. **Historical:**
  dev.20 removes the Go and standalone refusal.

### Core Python removal

DevKit still consumes the built `movian-analyze` binary and analyzer
sources (`support/devtools/analyze/`), metadata artifacts and sources
(`metadata/`), core `smokes/`, `viewpreview/`, `api-introspector/`,
`popup_test_plugin/`, optional `example-smokes/` via `smoke --dir`, and
the two `lifecycle/` artifacts (with the old `gdb/` fallback). These
dependencies are not the frozen Python mdev. The collector's separate
embedded Python bridge still requires Python-enabled GDB. A configured
`legacy_executable` pointing at the frozen entrypoint works only with a
checkout that retains it. Dev.19 did not change the core; the removal
landed later in [PR #300][core-retirement].

### Dev.19 regressions

| Behavior | Test | Reversion checked |
| --- | --- | --- |
| Lifecycle artifact order, fallback and missing paths | `TestResolveLifecycleArtifact`, `TestGDBAnalyzeResolvesLifecycleInventory`, `TestGDBOwnedDisplayEnvironment` | Restoring old-only lookup rejects both artifacts on a new-only checkout; default analysis and new-path fixture launches also fail. |
| Scoped artifact type and symlinks | `TestResolveLifecycleArtifactRejectsUnsafeCandidates` | Wrong artifact types, or an escaping symlink for the inventory, its parent, the plugin, or the manifest, must never resolve. |
| Exact oracle recipe, start URL last; safe default | `TestRunCMetadataOracleRecipeArgv`, existing preview no-bypass check in `TestDev10NamedPreview` | Removing option registration rejects the named recipe; dropping the forwarding omits the required argument. Availability is not on by default. |
| C-only ACL option | `TestRunRejectsMetadataACLFlagForNonC` | Removing target/checkout checks no longer gives the required usage refusal before launch. |

### Dev.19 verification

- Go **1.23.12** on Linux: `go vet ./...`, `go test -count=1 ./...`,
  `go test -race -count=1 ./...`, and `go build ./cmd/mdev`. Release
  builds target Linux amd64, Darwin arm64, Windows amd64, and FreeBSD amd64.
- Tests used temporary checkout artifacts and synthetic processes only.
  No real Movian or window was started; live C/M7 capture and recapture
  on the migrated core still need a separate run.

## Changes (0.2.0-dev.20)

- The explicit `run --bypass-ecmascript-acl` launch option also works
  for a configured Movian Go target and standalone `--core none`. It is
  off by default and is not enabled by preview. The start URL remains the
  final argument.
- An explicit `--binary` overrides the selected target's executable,
  not its runtime identity. Standalone launches can declare
  `--runtime c|movian-go` without probing or guessing. Named session
  state retains that identity for attached commands, including preview's
  storage URI and the smoke navigation transition check. Go launch does
  not use a C checkout as its working directory.
- `--lang-dir` validates the requested language before seeding; it does
  not select runtime resources. Smoke distinguishes the lack of C's exact
  `Opening <URL>` line on older Go direct HTTP open paths from the absence
  of other navigator traces. Missing fresh per-plugin evidence after
  `ReloadData` still fails; if no owned plugin list is available, the
  action is not sent. In the dev.20 live follow-up on Go
  `8.4.6.270.g9cb02`, `ReloadData` refreshed the page but did not pick up
  an edit to the loaded dev plugin's JS, even after reopening the route.
  This observation applies to that older build; the dev.24 entry records
  successful reload and watch on Go `0b50419`.
- Failed smoke runs add Go goroutine stacks to their private evidence
  bundle only for a fresh, witnessed Go session that invocation started.
  The request has a 1.2 s deadline; the 0600 file is capped at 1 MiB
  including its truncation marker. `failure.json` records a separate
  `goroutines` status and either the dump path or a reason. Reactive GDB
  reporting and cleanup remain separate; no goroutine request goes to
  attached, reused, replaced, or C targets.

### Dev.20 regressions

| Behavior | Test | Reversion checked |
| --- | --- | --- |
| Explicit ACL option on configured Go or standalone; unchanged default and last start URL | `TestRunGoAndStandaloneACLArgv`, `TestRunCMetadataOracleRecipeArgv`, `TestDev10NamedPreview` | Restoring the Go/standalone refusals rejects both opt-in recipes; default launches and preview keep the ACL enabled. |
| Explicit launch runtime retained for named consumers | `TestDev10NamedPreview/go-binary-runtime`, `TestDev10NamedPreview/go-binary-target`, `TestRunRuntimeSelectionGuards` | Dropping either runtime selection loses the saved identity used by preview and smoke. Invalid or conflicting selectors and a C checkout for Go are rejected. |
| Go-specific, bounded, private failure artifact | `TestSmokeGoroutineFailureEvidence`, `TestSmokeGoroutineOwnedRuntimeCLI` | Removing capture loses evidence; dropping freshness or runtime checks queries a reused or non-Go instance. Tests also guard witness replacement, redirects, timeout, HTTP failures, size and file mode. |
| Diagnostics name the specific path; no stale or unrelated evidence | `TestSmokePopupLifecycle/go-same-page`, `TestSmokeReloadEvidence`, `TestSmokeReloadAttachedGoDiagnostic` | Accepting an unrelated Go navigator event falsely verifies a same-page open. Restoring old wording hides whether `ReloadData` was sent or simply lacked fresh evidence. |
| Language-directory help states validation only | `TestRunLangDirHelpValidationOnly` | Restoring the old help omits that the directory is not passed to the runtime. |

### Dev.20 verification

- Go **1.23.12** on Linux: `go vet ./...`, `go test -count=1 ./...`,
  `go test -race -count=1 ./...`, and `go build ./cmd/mdev`. Release
  builds target Linux amd64, Darwin arm64, Windows amd64 and FreeBSD amd64.
- The launch, preview, navigation and post-failure HTTP tests used only
  fixtures; no Movian binary or window was started. Live checks on Movian
  Go master are for the coordinator. In particular, source support for
  the flag and the endpoint does not establish end-to-end plugin,
  resource, or wedge behavior.

## Changes (0.2.0-dev.21)

- Restore the Python harness's launch-time GDB opt-in for owned C
  Movian on Linux, including named runs and smoke/preview auto-start.
  C `src/arch/linux/linux_misc.c:158-175` checks
  `MOVIAN_MDEV_ALLOW_GDB=1` before permitting local debugger attachment
  to that process. The Python harness sets it at
  `support/devtools/mdevlib/harness.py:35,1161`. Dev.21 did not set the
  opt-in for Go; dev.24 extends it to owned Go launches. Attached processes
  and host sysctls are untouched; existing ownership checks still govern
  GDB capture.
- `smoke run` accepts `--runtime c|movian-go` with `--binary` or
  `--launch-target`. New named sessions persist that runtime; Go's
  navigation, reload and post-failure diagnostics can use the correct
  branch. A configured target cannot be relabeled and conflicting
  selectors exit 2. `--core none` disables core discovery; a C checkout
  can still provide scenario assets for a Go launch.
- Keep failing a JS reload without fresh per-plugin evidence. The
  dev.20 follow-up records page refresh without JS reload on the tested
  Go build only.

### Dev.21 regressions

| Behavior | Test | Reversion checked |
| --- | --- | --- |
| Dev.21 Linux owned C child gets the GDB opt-in; external attach unchanged (dev.24 extends the test to owned Go) | `TestOwnedRuntimeGDBEnvironment` | Removing the opt-in fails the named C and fresh C smoke tests. |
| Explicit Go binary works with `--core none`, saves Go identity, verifies a route without C's log trace, and captures goroutine evidence | `TestSmokeExplicitRuntimeCLI` | Dropping the pass-through fails the Go route and loses Go diagnostics; restoring the old core resolver rejects `none`. |
| Invalid, empty, missing-source and conflicting runtime selectors are rejected | `TestSmokeRuntimeSelectionGuards` | Dropping smoke's explicit-selector validation or launch conflict check fails the corresponding cases. |
| Packaged version tracks the latest ledger heading | `TestVersionMatchesPortLedger` | Restoring the dev.20 version fails the version match. |

### Dev.21 verification

- Go 1.23.12: `go vet ./...`, `go test -count=1 ./...`,
  `go test -race -count=1 ./...`, and `go build ./cmd/mdev`. Release
  builds: Linux amd64, Darwin arm64, Windows amd64 and FreeBSD amd64.
- Headless fixtures only. No real Movian, debugger, or window was
  started in the delivery build. The subsequent live checks are recorded
  in the dev.22 summary below.

## Changes (0.2.0-dev.22)

- Updated the parity table from the supplied dev.20 and dev.21 headless
  live reports. Movian Go was `8.4.6.270.g9cb02`; the reports identify
  the C runtime as M7 without giving its exact build ID. The dev.21
  reactive-GDB numbers are from the recheck **without** `--gdb-collector`,
  distinct from the initial launch-attached dump. The only named-preview
  live evidence in those reports is on Go. The earlier dev.10 Go result
  also covered a relative include.
- Documented the current `movian6` tooling after [PR #300][core-retirement]
  (`08cbfc5`): DevKit is the native mdev/LSP tool, CI pins its binary
  digest, and the older `gdb/` path remains a compatibility fallback.
  The historical Python baseline is unchanged.
- Help/error audit of `cmd/mdev`: no text directs users to the old core
  Python mdev, so none was changed. Remaining Python references describe
  the optional Python-enabled GDB; `legacy_executable` is an explicit,
  generic delegation option, not a fallback.
- The version constant is the only production code change.
  `TestVersionMatchesPortLedger` fails when that change is reverted.
  Go 1.23.12 gates: vet, test, race and builds for Linux amd64,
  macOS arm64, Windows amd64 and FreeBSD amd64. No Movian or window was
  started in this round.

## Changes (0.2.0-dev.23)

- Collector-owned startup readiness failures now report elapsed time,
  the last port or HTTP check, and paths to the runtime log and
  `events.jsonl`. Ordinary named `run` keeps its existing warning.
  Diagnostics go to stderr; they omit the witness,
  control token, raw route URLs and property bodies. The readiness deadline
  and the port, identity, frame-width and exact-route checks are unchanged.
- Source comparison: named `run` and S3 both drain runtime/debugger output
  to `movian.log` and discover the port for the owned runtime PID.
  The collector waits for, pins and acknowledges the inferior before the
  shared port/HTTP readiness code runs; it includes that wait in the same
  budget (`cmd/mdev/runtime_session_unix.go:466,572–590,634–661`).
  Both paths use the same UI-directory and navigation predicates
  (`cmd/mdev/runtime_named_unix.go:325–395`). The Linux socket witness
  still runs before the HTTP request (`cmd/mdev/attached_target_linux.go:22–70`).
  S3 uses `--no-preview-helper` and the lifecycle fixture. The supplied
  dev.22 report finds the 119-entry inventory, logs
  `lscen145: plugin loaded, resources created: 5`, and records 210 events
  before SIGINT cleanup. It does not include the port result or individual
  HTTP responses. That is evidence of a running inferior and loaded plugin,
  not of a working listener, a positive GLW width or the expected route.
  **Root cause is not isolated; no speculative fix or longer wait.**
- The same dev.22 probe verifies named C M7 preview on
  `5.0.1107.g6a1b1` with a non-uniform 1280×720 screenshot containing the
  fixture title, relative include and PNG. It refused a view outside the
  session's dev plugin dirs and a named session without a helper
  (`--no-preview-helper`). Attached preview passed with an already-loaded
  helper and allowed input paths. Remote shared paths and Windows/macOS
  were not tested.

### Dev.23 regressions

| Behavior | Test | Reversion checked |
| --- | --- | --- |
| S3 still refuses unready startup; stderr identifies the last port, frame or route check, elapsed time and both log paths; ownership is cleaned up | `TestGDBScenarioStartupDiagnostics` | Restoring the dev.22 readiness path loses the specific diagnostics in all three fixture cases. |
| Packaged version matches the latest ledger entry | `TestVersionMatchesPortLedger` | Restoring the dev.22 version fails the check. |

### Dev.23 verification

- Go 1.23.12: vet, test, race; Linux amd64, Darwin arm64, Windows amd64
  and FreeBSD amd64 builds. Tests use fixtures only: no Movian, GDB or
  window was started.
- Live follow-up: rerun S3 on C M7 with the migrated core and the same
  private Xvfb setup. If readiness still fails, retain stderr and the
  named `movian.log` and `events.jsonl` to locate the failed check. A
  readiness fix must still prove the actual startup route and frame,
  then reach reload/Quit with the expected ordered lifecycle evidence.
  **Follow-up completed (reported with dev.27):** a supplied independent
  dev.23 live check passed S3 twice on C M7, verifying reload and clean
  exit. The dev.22 readiness failure did not recur; its cause remains
  unknown. No new live S3 run was performed for dev.27.

## Changes (0.2.0-dev.24)

- On Linux, the existing owned-runtime launch path sets
  `MOVIAN_MDEV_ALLOW_GDB=1` for C and Movian Go; no other launch guard
  changed. No version probe, global environment mutation, sysctl change,
  or attached-target opt-in. Go builds predating the hook in private
  master `0b50419` ignore the variable. The C lifecycle collector remains
  C-only.
- Supplied **2026-12-21 dev.23 live probe**, DevKit `5a4e09f`,
  Movian Go private master `0b5041906422b7dbab50ab3ed5dc6692587e24e4`
  (`8.4.6.290.g0b504`, includes #145/#147/#149), C control
  `5.0.1107.g6a1b1`, isolated Xvfb: `reload --js` changed the title
  from ONE to TWO, `watch --js` observed further edits to THREE and FOUR;
  each had fresh per-plugin `Reloaded dev plugin:` evidence. The
  same-page `page:home` smoke returned “route, title and loading verified”
  using a fresh `Opening page:home` log. C reload and same-page control
  passed. Unlike smoke, `mdev open` itself uses property witnesses and
  does not consume that log.
- In that report, dev.23 omitted the GDB variable on an owned Go child;
  a caller-exported value reached the Go child, and the owned C control
  received `1`. The Movian Go lead verified GDB and dlv attach with the
  variable set. Actual GDB capture on a Go child through DevKit had not
  been run-tested when dev.24 was written; it was verified afterwards on
  2026-12-24 (see dev.25).
- Help/error audit of `cmd/mdev`: no outdated assertion that Go ignores
  the GDB opt-in or requires only `ReloadUI`. Updated a stale smoke
  source comment about the missing navigation trace on older Go.
  The C-only collector guard, missing-owned-plugin-list refusal and
  missing-fresh-evidence diagnostics are still valid and unchanged.

### Dev.24 regressions

| Behavior | Test | Reversion checked |
| --- | --- | --- |
| Owned Linux C and Go receive `1`; independently launched C and Go keep `0` when attached | `TestOwnedRuntimeGDBEnvironment/{named-c,named-go,fresh-c-smoke,external-attach-m7,external-attach-movian-go}` | Restoring the dev.23 C-only condition fails named-go (observes 0); the other paths remain green. |
| Packaged version matches latest ledger entry | `TestVersionMatchesPortLedger` | Restoring dev.23 fails the version match. |

### Dev.24 verification

- Go 1.23.12: vet, test, race and builds for Linux amd64, Darwin arm64,
  Windows amd64 and FreeBSD amd64. Fixture tests only; no Movian, GDB,
  or window was started in this round. The live evidence above is from
  the supplied dev.23 report, not a new live dev.24 run at the time of
  writing. The subsequent independent check is recorded below.

## Changes (0.2.0-dev.25)

- Documentation only, plus the version constant. Independent live check
  on 2026-12-24: DevKit `bfa0b20` (dev.24), Movian Go `0b50419`
  (`8.4.6.290.g0b504`), headless Linux with private Xvfb and Yama
  `ptrace_scope=1`. An intentional smoke failure produced successful
  reactive GDB capture: 15 threads / 230 frames (64 unresolved, `??`);
  capture released, target alive afterwards. `goroutines.txt` contained
  54 goroutines. The dev.23 control with the same smoke and Go binary
  failed to attach under `ptrace_scope` (0 threads / 0 frames).
  `--gdb-collector` remains refused on Go by design; it requires an
  owned named C Movian session. A truly hung Go process and non-Linux
  runtime behavior were not tested.
- Removed stale/unverified wording in the README and parity ledger,
  preserving the historical dev.24 verification scope.

### Dev.25 verification

- `TestVersionMatchesPortLedger` guards the version bump: the new ledger
  entry with the old constant fails.
- Go 1.23.12: vet, test, race and builds for Linux amd64, Darwin arm64,
  Windows amd64 and FreeBSD amd64; fixture tests only, no Movian
  or window started. The live GDB evidence is the independent check
  above, not a new live dev.25 run.

## Changes (0.2.0-dev.26)

- Test-only LSP deadline correction: the initial diagnostic for
  `TestLSPMacroSymbolsLinear` has 40 s and the final worker join has
  15 s. The 1.5 s combined outline/hover budget, 400-entry count,
  hidden-macro exclusions, intact framing, shutdown acknowledgement,
  clean exit, empty stderr and no post-shutdown frames remain required.
  Other LSP tests still use the one-second exit deadline, including
  `TestLSPDebounceGenerationAndFraming` with a deliberately blocked
  analyzer and snapshot cleanup.
- Investigation on dev.25, Go 1.23.12/Linux: three isolated instrumented
  macro runs took 4.01–5.48 s to receive initial diagnostics. With two
  race-instrumented test processes pinned to one CPU (two runs each),
  diagnostics took 16.51–21.70 s, exceeding the old 8 s setup budget.
  These diagnostic probes used an extended setup deadline, not a
  weakened outline/hover assertion. A separate temporary synchronization
  probe initiated shutdown precisely as a cached dependency poll began.
  All three runs exceeded the old 1 s exit deadline; goroutine stacks
  showed the server in `workers.Wait` and the analysis worker in Go's
  regexp engine via `lspLiteralIncludes`/`includeFingerprint`. Each
  returned code 0 roughly 0.42–0.47 s after the old deadline, without
  an analyzer process stuck or a reported data race. The bounded
  half-megabyte scan finishes before the worker sees cancellation.
  This reproduces the timeout mechanism, not proof of the exact original
  run's stack. No deadlock was observed in these probes; no production
  LSP behavior or analyzer timeout was changed. Temporary diagnostic
  instrumentation was removed.
- Linux GDB fixture helper waits for a nonempty result rather than
  returning when a writer has only created the file. Audited all callers:
  `budget`, `return`, `sent` and `child-display` are expected to
  contain data; guards for deliberately absent files use `os.Stat` or
  `os.ReadFile` directly. The existing 10 s deadline is unchanged.
  `TestCollectorSupervisorFixtureWaitsForNonEmptyResult` creates an
  empty exit-code file, writes 0 after a short delay and requires 0.
  With the original helper it failed with `read incomplete exit-code
  file: ""`; with the change it passed.

### Dev.26 regressions

| Behavior | Test | Evidence |
| --- | --- | --- |
| Large macro fixture completes setup and shutdown without conflating dependency scan time with outline latency | `TestLSPMacroSymbolsLinear` | Contended dev.25 setup exceeded 8 s; synchronized dev.25 shutdown exceeded 1 s in 3/3 probes, then returned 0; 1.5 s performance budget unchanged. |
| Cancellation of a deliberately blocked analyzer and snapshot cleanup | `TestLSPDebounceGenerationAndFraming` | Existing one-second exit guard retained. |
| Wait for the supervisor result, not just an empty file | `TestCollectorSupervisorFixtureWaitsForNonEmptyResult` | Original helper failed; fixed helper passed. |
| Packaged version matches latest ledger entry | `TestVersionMatchesPortLedger` | Existing version guard. |

### Dev.26 verification

Go 1.23.12, Linux amd64, five consecutive full uncached
`go test -race -count=1 ./...` runs (no test retries, no additional skips,
no other gate run in parallel):

| Run | Result | Package test duration |
| --- | --- | --- |
| 1 | PASS | 200.222 s |
| 2 | PASS | 197.627 s |
| 3 | PASS | 200.299 s |
| 4 | PASS | 197.738 s |
| 5 | PASS | 201.971 s |

No failures or race reports in the five full runs. `go vet ./...`,
`go test -count=1 ./...` (176.419 s), and `go build ./cmd/mdev`
also passed. The red diagnostic probes before the fix are recorded
above; they were not part of these five full runs. Tests use fixtures;
no actual Movian runtime or window was started. Cross-platform binaries
are built for Linux amd64, Darwin arm64, Windows amd64 and FreeBSD amd64
and are not claims of native runtime testing on those platforms.

## Changes (0.2.0-dev.27)

- Runtime commands `open`, `props`, `key`, `shot`, `log`,
  `reload`, `watch`, `run`, `stop` and `session` now report
  positional-argument mistakes, flag limits and invalid run/stop
  arguments that previously returned exit 2 silently. All existing
  checks, accepted arguments, flag order, exit codes and JSON output
  remain unchanged. Flag-parser failures in these commands now use a
  static one-line usage diagnostic instead of echoing invalid flag
  names or values. Explicit help still prints the option listing;
  the already-diagnostic non-Unix session refusal is unchanged.
- Corrected the SDK doctor distinction, retired Python smoke comparison
  and supplied dev.23 C M7 S3 evidence in this ledger. Marked the
  historical S3 follow-up complete without claiming a cause for the
  dev.22 failure or a new live test. Updated TESTING and ARCHITECTURE
  to match the removed CI workflow, current native runtime commands
  and SDK dependency on DevKit.

### Dev.27 regressions

| Behavior | Test | Reversion checked |
| --- | --- | --- |
| Argument errors return 2, emit one static stderr line, leave stdout empty, do not expose argument contents | `TestRuntimeArgumentErrors` (41 cases) | On the dev.26 code, 29 silent cases and five flag-parser cases failed the table; after the fix all 41 pass. Existing non-silent limits and the platform refusal remain guarded. |
| Explicit command help survives the changed flag-error reporting | `TestRuntimeArgumentHelp` | Existing help preserved; exit 0 with option listing. |

### Dev.27 verification

Go 1.23.12 on Linux amd64: `go vet ./...`,
`go test -count=1 ./...` (170.732 s),
`go test -race -count=1 ./...` (203.326 s) and
`go build ./cmd/mdev` passed. The cross-platform packaging gate builds
Linux amd64, Darwin arm64, Windows amd64 and FreeBSD amd64. No actual
Movian runtime or window was started. The S3 evidence in the corrected
ledger is supplied prior live evidence, not a new dev.27 live run.

## Changes (0.2.0-dev.28)

- Known flag-parser failures now name the registered flag, without
  printing the supplied value or raw parser error. The parser is still
  Go's `flag.Parse` with the same options and exit codes. Recognize its
  defined-flag value/missing-argument errors, consume quoted values as
  whole literals, and emit only a name found in the FlagSet. Unknown
  names and unrecognized syntax retain the generic usage line.
- Removed the second key count/action checks and open/props positional
  checks: the first switch checks them before target resolution, and
  no code changes the parsed arguments afterwards. The only production
  callers are the CLI dispatch and preview's internal open/shot calls;
  the direct test caller also goes through the same checks. Folded the
  unsupported-command guard into the final switch default, preserving
  its original exit 1 and message and removing the unreachable exit 2.
  Both stop argument-refusal branches use one usage string; selectors,
  control-file checks, and all acceptance rules remain unchanged.
- Corrected rollback instructions with the SDK shim's
  `lib/devkit.pin` version and release hash checks (read
  `lib/devkit.sh`); clarified the core retirement scope in this ledger.
  The tree at core `08cbfc5` still contains
  `support/devtools/metadata/gen.py`,
  `check_reference_dts.py` and the metadata diagnostic capture script.
  The SDK and core were not changed.

### Dev.28 regressions

| Behavior | Test | Reversion checked |
| --- | --- | --- |
| Defined flags are identified; malformed values (including quoted text containing a different flag-like string), unknown flags and malformed syntax remain redacted; exit 2, one stderr line, empty stdout | `TestRuntimeArgumentErrors` (49 cases) | On dev.27, 10 expected specific flag messages failed; the updated checks also require exact lines without argument content. |
| Both stop argument-refusal branches give identical usage | `TestRuntimeArgumentErrors` | Three socket/selector cases failed on dev.27's different usage; all pass with the shared text. |
| Original key/open/props guards and help retained | `TestRuntimeArgumentErrors`, `TestRuntimeArgumentHelp`, `TestRuntimeAttachOperations` | Existing invalid-argument and valid-operation coverage retained; no change to parsing or supported commands. |

### Dev.28 verification

Go 1.23.12 on Linux amd64: `go vet ./...`,
`go test -count=1 ./...` (169.680 s),
`go test -race -count=1 ./...` (192.713 s) and
`go build ./cmd/mdev` passed. The packaging gate builds Linux amd64,
Darwin arm64, Windows amd64 and FreeBSD amd64. Tests use fixtures; no
actual Movian runtime or window was started.

## Changes (0.2.0-dev.29)

- When an agent runs `mdev`, a player starts only on a display served by
  a process named `Xvfb`; otherwise `mdev` refuses before launch and
  prints a private-display command. `--allow-desktop` lifts the check.
  `legacy` is refused the same way. See README, "Agents and the
  desktop" (#1).
- A forced X11 display also drops `WAYLAND_SOCKET` and sets
  `GDK_BACKEND=x11` (#1).
- `reload`, `watch` and the smoke reload step fail when Movian Go cannot
  open a view file. Before, they reported success (#2).
