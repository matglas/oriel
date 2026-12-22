# Agent Instructions

oriel is a read-only local web UI ("project window") for Beads projects. It
reads project databases only through `bd --readonly --json` and exposes no write
endpoints for Beads data. The read-only guarantee is the product. Treat it as a
security boundary, not a suggestion.

Start with [CONTRIBUTING.md](CONTRIBUTING.md) for development setup and
[SECURITY.md](SECURITY.md) for vulnerability reporting. Do not open a public
issue or pull request for a vulnerability.

## Core rules

- Every `bd` invocation must use `--readonly`. Never add a code path that
  writes to Beads data, runs `bd` without `--readonly`, or copies, moves, or
  deletes project files. The registry stores references only (project id, name,
  path).
- oriel has no authentication and binds loopback (`127.0.0.1`) by default.
  Keep loopback as the default; additional `--host` addresses are for trusted
  private networks only. Never bind or publish it on a public interface.
- Do not weaken `Host`/origin checks on POST routes or the opaque-origin
  handling for the OpenCode side panel.
- Issue text, comments, labels, memories, paths, and castle tool entries are
  untrusted input. Keep templates escaped; do not introduce `template.HTML`
  for untrusted data.
- Do not run or test `oriel service install|restart|uninstall|status` against a
  real LaunchAgent or the live service. Unit tests use fake runners and
  temporary home directories.
- Do not commit registry files, state directories, logs, or real Beads
  databases. Use temporary state for end-to-end testing:
  `ORIEL_STATE_DIR=$(mktemp -d)`.

## Development flow

`main` is review-only. Every change lands through a pull request that the human
reviews and merges.

- Start on a topic branch: `git switch -c <area>/<short-name>` (for example
  `ui/board-filter` or `fix/host-check`).
- Sign every commit off: `git commit -s -m "<area>: <summary>"`. See
  [CONTRIBUTING.md](CONTRIBUTING.md) for the DCO.
- Push the branch and open the PR with the template in
  `.github/pull_request_template.md`; fill in testing and security-impact
  sections honestly.
- Never push to `main`, never force-push a branch you do not own, and never
  merge, close, or reopen a PR. Merging is the human's decision even when CI is
  green and the review is approved.
- Keep vendored dependencies and `THIRD_PARTY_NOTICES.md` in sync. Run
  `go mod tidy && go mod vendor` after changing `go.mod`; never remove license
  files from `vendor/`.
- CI (`.github/workflows/ci.yml`) runs on every PR. A red PR is not ready for
  review.

## Build and test

Go 1.24 or newer; `bd` 1.3.4 on `PATH` for smoke testing. Dependencies are
vendored; a normal build needs no network.

```sh
make build          # Go binary (bin/oriel); offline, -mod=vendor
make fmt
make vet
make test           # go test -mod=vendor -count=1 ./...
./scripts/smoke.sh /path/to/test-project
```

The checks are the same ones CI runs (CI covers Linux; the launchd tests run on
macOS as well). See [CONTRIBUTING.md](CONTRIBUTING.md) for the full commands.

## Non-interactive shell commands

Always use non-interactive flags so a command cannot hang on a confirmation
prompt:

```sh
cp -f source dest
mv -f source dest
rm -f file
rm -rf directory
```

For tools that prompt, use their batch flags (for example
`ssh -o BatchMode=yes`, `scp -o BatchMode=yes`, `apt-get -y`,
`HOMEBREW_NO_AUTO_UPDATE=1 brew ...`).
