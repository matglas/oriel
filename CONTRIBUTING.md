# Contributing to oriel

Thanks for helping improve oriel. This project is a read-only local web UI
("project window") for Beads projects. The read-only guarantee is the product:
oriel never changes a Beads database. Changes that weaken it need an explicit
design discussion.

By participating you agree to the [Code of Conduct](CODE_OF_CONDUCT.md).

## Development setup

Prerequisites:

- **Go 1.24 or newer** (`go version`).
- **`bd` on `PATH`** (the Beads CLI, tested with 1.3.4) for end-to-end and
  smoke testing.
- **Python 3** (optional, used by `scripts/smoke.sh` to pick a free loopback
  port and read the registry; the script falls back to a fixed port if it is
  absent).
- **Docker** only when exercising the container image or `compose.yaml`.

Dependencies are vendored, so a normal build needs no network access or module
cache.

```sh
git clone https://github.com/matglas/oriel.git
cd oriel
make build          # go build -mod=vendor -trimpath -o bin/oriel ./cmd/oriel
```

`make build` is Go-only. `make install` installs `bin/oriel` into
`$(PREFIX)/bin` (default `~/.local/bin`). It does not touch the registry,
`config.json`, or gatehouse's `tools.json`.

## Test and vet

```sh
make fmt
make vet
make test           # go test -mod=vendor -count=1 ./...
make build
```

If you change `bd` parsing, the UI, or the service layer, also run the smoke
test against a Beads project. Use a dedicated test project, not a live Beads
workspace you care about:

```sh
./scripts/smoke.sh /path/to/test-project
```

The smoke test builds `bin/oriel` if missing, uses a temporary state directory
and a free high loopback port, registers the project, waits for `/healthz`,
checks `/`, `/p/<id>`, issues, graph, and board for HTTP 200, and kills the
server on exit. It never writes to the Beads project; oriel only calls
`bd --readonly`.

For the macOS LaunchAgent tests (run locally; CI only covers Linux):

```sh
make test
go test -count=1 ./internal/launchd/... ./cmd/oriel/...
```

`internal/launchd` tests use a fake command runner and temporary home
directories. They never install, load, or restart a real LaunchAgent.

## Read-only and deployment policy

- Every `bd` invocation must use `--readonly`. Do not add a code path that
  writes to Beads data or calls `bd` without `--readonly`.
- oriel exposes no write endpoints for Beads data. The only POST routes manage
  the project registry (`/projects/add`, `/projects/remove`, `/projects/pin`)
  and re-read state from `bd` (`/p/{id}/refresh`). Do not add routes that change
  a Beads database.
- The registry stores references only (project id, name, path). oriel never
  copies, moves, or deletes project files.
- `oriel serve` binds loopback (`127.0.0.1`) by default. It has no
  authentication, so keep the default loopback-only bind and never publish it
  on a public interface. Additional bind addresses are for trusted private
  networks (such as ZeroTier) only.
- `make build`, `make install`, and `oriel service install` do not run `bd`.
  Service installation is a human action run outside nono on macOS; do not
  install or restart a real LaunchAgent from tests.
- Do not commit real registry files, state directories, logs, or project
  databases.

## Pull requests

- Keep changes focused. Separate product behavior changes from refactors.
- Match the surrounding package layout, naming, and error handling.
- Add or update tests for behavior changes. Run the gates above before
  opening the PR.
- Do not change the read-only guarantee or authentication model casually. If
  you do, explain the impact in the PR description and link the relevant issue.
- Describe what changed, why, how it was tested, and any user-visible or
  security-relevant impact.
- Update documentation when behavior, build steps, or configuration change.
- Keep vendored dependencies and `THIRD_PARTY_NOTICES.md` in sync. If you add or
  upgrade a Go module, run `go mod tidy && go mod vendor` and update the
  notices file. Do not remove license files from `vendor/`.

Use the pull request template and link the issue it closes (for example
`Closes #123`). Maintainers may ask for a narrower change or a design note
before review.

## Developer Certificate of Origin and sign-off

This project uses the [Developer Certificate of Origin](https://developercertificate.org/)
(DCO), not a CLA. Every commit must be signed off:

```sh
git commit -s -m "your message"
```

The sign-off certifies that you have the right to submit the contribution under
the project's license. If you forgot, amend the commit:

```sh
git commit --amend -s --no-edit
```

## License of contributions

Unless you explicitly state otherwise, any contribution intentionally submitted
for inclusion in oriel is licensed under the Apache License, Version 2.0,
without additional terms or conditions, as described in Section 5 of the
license. You retain copyright in your contribution; you grant the project the
rights in the Apache License. See [LICENSE](LICENSE).

## Security reports

Do **not** open a public issue for a vulnerability. Follow
[SECURITY.md](SECURITY.md) and use GitHub Security Advisories. Reports about the
read-only guarantee, bind/origin checks, untrusted Beads content rendering, or
the HTTP surface are in scope.
