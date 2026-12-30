# Changelog

All notable changes to oriel are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- LaunchAgent plist uses `ProcessType = Interactive` instead of `Background` so
  `bd` subprocesses are not throttled into timeouts under load.
- `bd` invocations are capped at two concurrent processes, and background work
  runs through a priority two-worker queue instead of spawning goroutines per
  request. User-facing views jump ahead of prewarm/low-priority refreshes.
- A snapshot refresh is now one `bd list` call; counts are derived from the
  issue list instead of a second `bd status` invocation, cutting cold-load
  latency and bd work roughly in half.
- Project data (overview, issues, board, graph, epics, health, memories, issue
  detail/panels, and home cards) loads in the background. Pages render a
  skeleton shell immediately (shimmering slate placeholders in the real layout)
  and app.js swaps in the fragment when it is ready; derived views and issue
  details are cached asynchronously too.
- Revision polling for snapshot views swaps the page region in place instead
  of reloading the whole document.

## [0.1.0] - 2026-12-22

Initial public release.

### Added

- Read-only local web UI ("project window") for Beads projects, served as a
  single Go binary with server-rendered `html/template` pages and embedded
  assets (no Node, no database, no frontend build step). The backend shells
  out to `bd --readonly --json` (Beads 1.3.4).
- Project registry and roots scanner: `oriel add`, `oriel remove`, `oriel pin`,
  and `oriel list`. The registry stores references only (project id, name,
  path); Beads projects under the configured roots can be added from the
  Projects page.
- Project pages: overview, issues, issue detail, dependency graph, status
  board, epics, project health, and memories. Views are cached and refreshed
  from `bd` on a configurable poll interval, with a current-revision endpoint
  for polling.
- Issue filters for epic, label, and type on the board and issue lists.
- `oriel serve` with `--host` (comma-separated list, loopback default),
  `--port` (default 4139), `--roots`, `--state-dir`, and `--bd`, plus
  `ORIEL_HOST`, `PORT`, `ORIEL_ROOTS`, `ORIEL_BD`, `ORIEL_STATE_DIR`, and
  `~/.config/oriel/config.json`. CLI flags beat environment variables, which
  beat `config.json`, which beats defaults.
- Castle switcher links shared with [gatehouse](https://github.com/matglas/gatehouse)
  (port 4137) and [barbican](https://github.com/matglas/barbican) (port 4138)
  through `$XDG_CONFIG_HOME/gatehouse/tools.json`, with built-in defaults and
  an `oriel castle` command to print oriel's entry.
- `oriel service install|uninstall|restart|status` for a per-user macOS
  LaunchAgent (`~/Library/LaunchAgents/oriel.plist`), with `--dry-run`,
  `--print`, `--force`, and startup + hourly copy-truncate log rotation
  (5 MiB or 24 hours, 7 archives, 7-day retention by default).
- Docker image and `compose.yaml`: multi-stage build with a static oriel
  binary and the Linux `bd` release, running as an unprivileged `oriel` user;
  compose publishes loopback only (`127.0.0.1:4139:4139`).
- OSS publication scaffolding: Apache-2.0 `LICENSE`, `NOTICE`,
  `THIRD_PARTY_NOTICES.md`, vendored Go modules with license files, community
  and process docs, GitHub CI and templates, and a privacy pass over the
  public tree.

### Security

- Every `bd` invocation uses `--readonly`; oriel exposes no write endpoints for
  Beads data.
- `oriel serve` binds loopback by default. oriel has no authentication, so
  additional `--host` addresses are for trusted private networks only.
- POST requests are protected by `Host`/origin checks, including an
  opaque-origin allowance for the OpenCode side panel.

### Fixed

- Unknown issues return 404 instead of a blank page; project health checks race
  on warnings.
- Project add expands `~`, resolves names under roots, and hints at nested
  projects.
- Live polling, graph scoping, host checks, and UI history behavior hardened.
- POST origin checks accept the local names of the same oriel instance and
  opaque-origin form posts from the OpenCode side panel.

[0.1.0]: https://github.com/matglas/oriel/releases/tag/v0.1.0
