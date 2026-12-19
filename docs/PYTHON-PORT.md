# Python port ledger

Baseline for behavioral comparison (read only):

- [Movian 6 core at 6a1b1f7](https://github.com/Buksa/movian/tree/6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d/support/devtools)
- [SDK at c9080c6](https://github.com/Buksa/movian-plugin-sdk/tree/c9080c606dc0671f9b893015fe922617d264da3a)

The Go paths do not dispatch into a Python executable. `legacy` is an
explicit compatibility bridge and is not a native path. This ledger
distinguishes command coverage from equivalent behaviors. Don't migrate
automation off the old tool just because the Go command has the same name.

| Family | Go preview | Remaining parity gate |
| --- | --- | --- |
| SDK resolver / doctor | `core`, `core-doctor`, portable target `doctor` | Exact SDK doctor outcomes, built checkout gates, bindir/reachability, freshness details and editor checks differ. |
| SDK types / viewdoc | `types`, `typefloor`, `viewdoc` | Verify Windows launchers/symlinks and test more doc drift cases; TypeScript compiler stays external. |
| Runtime ownership | `run --binary …`, foreground supervisor on Unix, `stop --socket CONTROL_FILE` | Old named/background sessions, force/reuse, live socket-to-PID readiness, and descendant cleanup; Windows not implemented. |
| Attached runtime | `open`, `key`, `shot`, `props`, `log`, `reload`, `watch` | Old argument/JSON contracts differ. A queued action is not proof it took effect. Reload needs exact plugin generation checks. Preview requires the JS helper already loaded; no implicit install. |
| GLW | `preview --config FILE --target NAME --log-file FILE --fixture JSON FILE.view` | Verify with actual runtime(s), including missing/invalid view and the widget/scene state. Check remote shared-path behavior before claiming support. |
| Agent / STPP / diagnostics | `agent`, `stpp`, `diag` | Wider HTTP audit / STPP echo and raw-query probes, exact JSON contract, platform/device matrix. |
| Smoke | `smoke list`, attached `smoke run` including preview | Auto-start and plugin lifecycle, popup parked-route teardown, JS reload assertions, native GDB wedge collection. |
| X11 helpers | `x11 key/move/drag/wheel` with xdotool on a chosen local X11 display | Optional xdotool backend (not bundled); not a generic Wayland/Win/macOS input backend. |
| Language server | `lsp --stdio`, `lsp doctor` | Native movian-analyze remains external; parity still requires async edits, included-file diagnostics, source fingerprints, and broader completion/indexing checks. |
| Metadata | `metadata verify --artifacts DIR` | This checks finished artifacts only. No source scanner, template generator, runtime-oracle adoption or reference .d.ts compiler calibration yet. |
| Embedded GDB helpers | Not ported | GDB's embedded Python scripts/debugger orchestration are a separate remaining family used by collector-enabled legacy runs. |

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
