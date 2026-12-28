# Repository instructions

## Language

Keep this repository entirely in English: all text, code, identifiers, comments, log messages, documentation, commit messages, branch names, pull request titles and descriptions, issues, and review comments. This applies even when the conversation with the user is in another language.

## Project

A Go service that asks every host of the local networks for its MAC address with ARP and stores the table in Redis, where [TinyMacDns](https://github.com/kwitsch/TinyMacDns) reads it. It is shipped only as the container image `ghcr.io/kwitsch/arprediscollector`. `README.md` describes the behavior and every setting.

| Path                     | Content                                                           |
| ------------------------ | ----------------------------------------------------------------- |
| `cmd/arprediscollector/` | the service: wiring, signal handling, exit codes                  |
| `internal/config/`       | reads the `ARC_*` environment variables and Docker secrets        |
| `internal/network/`      | selects the local networks and lists their addresses              |
| `internal/arp/`          | ARP client with the raw socket                                    |
| `internal/collector/`    | sweeps the networks, computes the lifetime of the entries         |
| `internal/store/`        | connection to Redis and the format of the shared ARP table        |
| `.github/scripts/`       | smoke test of the container image, used by CI                     |

Data flow: `collector` asks `arp` for one address after the other and publishes each answer through `store`. After a sweep it pauses for one interval.

## Commands

```bash
go test ./...                                # unit tests
go test -race ./...                          # as in CI
golangci-lint run                            # linters and format check
golangci-lint fmt                            # format
go mod tidy -diff                            # go.mod and go.sum are tidy
shellcheck .github/scripts/*.sh
actionlint                                   # workflows
hadolint Dockerfile
docker build -t arprediscollector . && .github/scripts/smoke-test.sh arprediscollector
```

The race detector needs a 48-bit address space on arm64. On a Raspberry Pi it fails with `unsupported VMA range`; run the tests without `-race` there and leave the race check to CI.

## Go

- The binary is static (`CGO_ENABLED=0`) and runs in a `scratch` image: no shell and no other files.
- Prefer the standard library; a new dependency needs a reason.
- Fix a linter finding instead of silencing it. A `//nolint` names its linter and gives the reason.
- Log with `log/slog`. Never log the Redis password.

## Behavior to preserve

- The Redis format is shared with TinyMacDns: key `1a:2b:3c:4d:2a:4b` (lower case, colons, no prefix), value `192.168.0.10`. `TestFormatForTinyMacDns` pins it, and TinyMacDns has the matching test. Change it only in both repositories together.
- An entry must live longer than the time until the next sweep has renewed it, however large the network is.
- A host that does not answer, a failing request and a failing Redis write never end the service.
- The image runs as root, because Docker gives `CAP_NET_RAW` only to a root process. The service needs no other capability.
- Names of environment variables (including the misspelled `ARC_ARP_INTERVALL`), secrets in `/run/secrets`, exit codes and the path `/arprediscollector` in the image are the public interface. Do not change them without need, and name a change in the pull request.
- A new or changed setting is documented in the table in `README.md` in the same change.

## Tests

- Write the test before the logic wherever possible. A bug fix starts with a regression test that fails without the fix.
- Unit tests never send ARP traffic and need no privileges: a fake `net.PacketConn` replaces the raw socket, and `collector.Resolver` the ARP client. `miniredis` replaces Redis, `testing/synctest` the real time.
- Real ARP traffic belongs in the smoke test, which stays inside its own Docker network. Do not run the service in a network that is not yours to scan.

## CI and releases

- `ci.yml` runs on every pull request: linters, tests with the race detector, smoke test of the image, build for all platforms. It needs no secrets.
- `publish.yml` runs the same checks and then pushes to `ghcr.io`: the branch `development` becomes `edge`, a tag such as `v1.2` becomes `v1.2` and `latest`. A push to `main` publishes nothing.
- Actions are pinned to a commit with the version as a comment; Dependabot updates them. The versions of `golangci-lint`, `actionlint` and `hadolint` in `ci.yml` are raised by hand.

## Commits and pull requests

- Do not commit to `main`. Work on a branch and open a pull request.
- Before the pull request, run the service the way a user does where that is possible and state in the description what was tried and what it showed.
- Do not add a `Co-authored-by:` trailer or a `Generated with` footer.
