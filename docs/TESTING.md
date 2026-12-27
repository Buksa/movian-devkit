# Verification notes

Run `go test ./...`, `go vet ./...`, and `go build ./cmd/mdev`. The test
suite covers both Go package behavior and the command-line entry point.
Tested local toolchain: Go 1.27.5, Linux amd64. The project's Go directive
is the minimum required version (Go 1.23), checked in the local build
and test gates. There is no GitHub Actions workflow; the disabled workflow
was removed in `936fbb2`.

The suite clears the variables that identify an agent, so its result does not
depend on who runs it. `TestAgentPlayerDisplay` and
`TestGDBOwnedDisplayEnvironment` start a fixture player on every launch path
and check that an agent cannot put it on a desktop display. A socket owned by
the test stands in for the desktop; no real display is used.

## 0.1.1 regression checks

- A Linux test starts the real CLI and sends SIGINT to its foreground
  process group. The legacy child can finish cleanup and retain its own
  exit status. If it dies from the signal, the CLI returns 130.
- A local HTTP fixture waits six seconds before sending headers. The probe
  succeeds with a ten-second deadline, while a separate short-deadline
  case still verifies cancellation.
- The config remains strict, and a symlink to the invoking CLI is still
  rejected as a legacy executable.

## 0.1.0 live Linux attach smoke (18 December 2026 UTC)

Tested the new native mdev against the official Movian Go 8.4.6 Linux amd64
release. Verified the Movian Go binary against its published SHA-256. Ran
with Xvfb/llvmpipe in an isolated network namespace with only loopback and
temporary home, persistent and cache directories. The test runner, not
mdev, owned the Movian processes and matched ports to their socket inodes.

| Scenario | Observed result |
| --- | --- |
| Movian Go on 42000 | probe matched the configured witnesses; prop returned page:home |
| Unknown property on Movian Go | mdev failed; Movian itself returned HTTP 200 and (void) |
| Foreign HTML server on 42000 | mdev failed even though the server returned HTTP 200 |
| Movian Go with 42000 occupied | Movian chose a fallback port; explicit attach there passed |
| Cleanup | Only the test runner's isolated instances were stopped |

The two witness properties were
`global/navigators/current/currentpage/url` = `page:home` and
`global/navigators/current/currentpage/model/type` = `home`.
These are suitable for this fixture on the home screen, not for all
sessions or for proving device/build identity.

To repeat against your own **disposable** Movian Go instance, explicitly
set the correct loopback port and navigate to its home page before using
the example witnesses. Keep the legacy and native executable paths
distinct. Do not use a control endpoint exposed to the public internet.
No native startup/session ownership, plugin install/reload, STPP, playback,
or M7 device result is implied. Windows/macOS binaries are cross-built
unless separately described as run-tested.
