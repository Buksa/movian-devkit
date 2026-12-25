# Architecture and migration

This repository is the native Go entry point for Movian development. The Movian
Plugin SDK remains the canonical home for plugin authoring guidance, templates
and types. This repository does not vendor a Movian runtime or SDK code.

## Distinct responsibilities

1. **Target registry:** read an explicit, versioned config and select an exact
   target. Do not scan for checkouts, resolve an arbitrary binary, or silently
   fall back to a different target. Use distinct targets for WSL, Windows,
   Linux and forwarded device sessions.
2. **Transport:** send bounded requests only to the configured endpoint,
   without a proxy, a redirect, background discovery, or a cloud call. The
   loopback address is relative to the DevKit network namespace. To reach a
   remote device, set up an authenticated tunnel separately. DevKit does not
   configure or authenticate the tunnel or claim that the target port is safe
   to expose on its LAN.
3. **Runtime contract:** HTTP 200, an empty systemname, and a nonempty
   "(void)" response are not readiness. Check known property values, and
   distinguish a configured target and a matching witness from proof of process
   identity. For plugin smoke tests, verify an expected transition,
   not simply a nonempty property.
4. **Legacy adapter:** forward commands only to an explicitly configured
   legacy executable. Preserve argv, streams and normal exit code. The child
   handles terminal Ctrl+C in the same process group; parent cancellation
   must not force-kill it before cleanup. Report a signal exit as 130.
   Native DevKit provides core/types resolution; the SDK handles plugin
   authoring guidance and its own doctor. Child Python/Bash/runtime
   prerequisites still apply to delegated commands, not native probe
   and prop.

## What the pilot proved

The existing Python client successfully read the navigator URL and model type
from the official Movian Go 8.4.6 Linux build in an isolated profile under Xvfb.
It read page:home and home at both the default port and a fallback port chosen
when 42000 was occupied. The fixture verified process/socket ownership outside
the client. The same build returned HTTP 200 with "(void)" for an unknown
property, and an empty systemname. A foreign HTML server also returned HTTP
200; its response failed the property checks.

Movian 6 and M7 have related HTTP property implementations, not an established
compatibility guarantee. Keep each device/build explicit and verify it in its
own test. A Windows or macOS cross-build proves nothing about the Movian runtime,
the collector, or the attached device on that platform.

## Runtime gates and rollback

- `shot` uses a known raw screenshot endpoint and validates returned image
  content and dimensions without external egress. Never fall back to the
  legacy upload endpoint.
- `run`, `stop` and `session` manage owned Unix runtimes and isolated
  profiles. Retain listener-to-process proof and explicit OS-specific
  ownership guards; exercise port collision, stale PID, Ctrl+C, timeout and
  descendant cleanup. Attach must never kill a user process.
- Native navigation, reload/watch, STPP/MGPP and smoke commands are available.
  Verify route changes, fresh reload evidence and version-specific errors
  on pinned builds with a synthetic plugin; do not infer them from HTTP
  success alone. See the parity ledger for verified cases and remaining gates.
- Keep the Movian Go private → fork → upstream pipeline unchanged. The SDK
  now requires DevKit. For rollback through its shim, select a compatible
  prior DevKit binary and the matching SDK pin in `lib/devkit.pin`
  (version, commit and release asset hashes), or use an SDK checkout already
  pinned to that version. The shim checks the version and the hash of
  marked release downloads. Do not invoke the frozen Python mdev.
  Nothing migrates old config or profile data.
