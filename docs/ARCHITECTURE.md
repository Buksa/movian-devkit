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
   identity. For a future plugin smoke test, verify an expected transition,
   not simply a nonempty property.
4. **Legacy adapter:** forward commands only to an explicitly configured
   legacy executable. Preserve argv, streams and normal exit code. The child
   handles terminal Ctrl+C in the same process group; parent cancellation
   must not force-kill it before cleanup. Report a signal exit as 130. The old SDK
   still owns core/types resolution. Child Python/Bash/runtime prerequisites
   still apply to delegated commands, not to native probe and prop.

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

## Expansion gates and rollback

- Add screenshot only for a known raw endpoint. Validate returned PNG
  origin, content and dimensions without external egress. Never fall back
  to the legacy upload endpoint.
- For owned local startup, require a disposable profile, listener-to-process
  proof and explicit OS-specific process ownership. Exercise port collision,
  stale PID, Ctrl+C, timeout and descendant cleanup. Attach must never kill
  a user process. A launcher differs from a probe.
- Promote navigation, plugin install/reload, STPP/MGPP and smoke only after
  a separate comparison on pinned builds with a synthetic plugin. Check
  route changes and version-specific errors; do not infer them from success
  of the existing HTTP endpoint.
- Keep the Movian Go private → fork → upstream pipeline unchanged. Roll back
  by running the old SDK mdev; nothing migrates old config or profile data.
