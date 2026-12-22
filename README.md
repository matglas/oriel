# oriel

[![License: Apache-2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![CI](https://github.com/matglas/oriel/actions/workflows/ci.yml/badge.svg)](https://github.com/matglas/oriel/actions/workflows/ci.yml)

A read-only local web UI ("project window") for Beads projects.

Source: <https://github.com/matglas/oriel>.

An *oriel* is the projecting window of a castle: it lets you look into a room
without entering it or changing anything in it. oriel applies the same rule to
Beads workspaces. It is the third tool in the castle alongside
[gatehouse](https://github.com/matglas/gatehouse) (port 4137, human gate) and
[barbican](https://github.com/matglas/barbican) (port 4138, command guard).
oriel's role is **project window** and its default port is **4139**.

Single Go binary. Server-rendered `html/template` with embedded assets. No Node,
no database, no build step for the frontend. The backend shells out to the
Beads CLI (`bd --readonly --json`, Beads 1.3.4) through `exec`.

See [CONTRIBUTING.md](CONTRIBUTING.md) for development setup,
[SECURITY.md](SECURITY.md) for vulnerability reporting and the security model,
[CHANGELOG.md](CHANGELOG.md) for release notes, and [LICENSE](LICENSE) for the
Apache-2.0 license.

## Read-only guarantee

- Every `bd` invocation uses `--readonly`.
- oriel exposes no write endpoints for Beads data. The POST routes only manage
  the project registry (`/projects/add`, `/projects/remove`, `/projects/pin`)
  and re-read state from `bd` (`/p/{id}/refresh`); none of them change a
  Beads database.
- The registry (`~/.local/share/oriel/registry.json`) stores references only
  (project id, name, path). oriel never copies, moves, or deletes project
  files.
- `oriel serve` binds loopback (`127.0.0.1`) by default.

## Castle context

gatehouse, barbican, and oriel share a castle switcher: a small menu of links
to each tool, read from `~/.config/gatehouse/tools.json`. `oriel castle` prints
the entry to add:

```json
{"name": "oriel", "role": "project window", "url": "http://localhost:4139/"}
```

See [docs/CASTLE.md](docs/CASTLE.md) for the full tools.json format, ports, and
loopback rules.

`~/.config/gatehouse` is outside the normal nono sandbox. If you use
gatehouse, install the map through a reviewed gatehouse runbook that writes
only `~/.config/gatehouse/tools.json` instead of widening the sandbox. Use your
private network address for any tool that should be reachable from another
device (the examples in this repository use the RFC 5737 test address
`192.0.2.10`).

## Install

Requires Go 1.24+ and `bd` on `PATH` (Beads CLI, tested with 1.3.4).
Dependencies are vendored, so `make build` needs no network access.

```sh
git clone https://github.com/matglas/oriel.git
cd oriel
make build          # builds bin/oriel
make install        # installs bin/oriel into ~/.local/bin (PREFIX overrides)
```

`make install` installs the binary only. It does not touch the registry,
`config.json`, or gatehouse's `tools.json`.

### Run at login (macOS launchd)

Like gatehouse, oriel can run as a per-user LaunchAgent named `oriel`. The
sandbox cannot write `~/Library/LaunchAgents`, so run this from a terminal
outside nono:

```sh
cd oriel
make install
~/.local/bin/oriel service install --host 127.0.0.1,192.0.2.10 --port 4139
```

That writes `~/Library/LaunchAgents/oriel.plist`, logs to
`~/Library/Logs/oriel/serve{,.err}.log`, and loads it with `launchctl`.
`oriel service status`, `restart`, `uninstall`, and `install --dry-run` work the
same way as `gatehouse service`. The service rotates its logs daily or at
5 MiB, keeps 7 archives and deletes archives older than 7 days (checked hourly).
See [docs/SERVICE.md](docs/SERVICE.md) for the plist flags, log policy, and
registry notes.

## Usage

```sh
oriel serve [--host HOST[,HOST...]] [--port PORT] [--roots dir1,dir2] [--state-dir DIR]
```

`--host` defaults to `127.0.0.1`. Pass a comma-separated list to bind a private
network interface while keeping loopback, for example
`oriel serve --host 127.0.0.1,192.0.2.10`. oriel has no authentication, so
only bind trusted private networks (such as ZeroTier) — never a public
interface.

Then open <http://localhost:4139/>. `oriel add <path>` registers a project;
Beads folders under the configured root (`~/Projects` by default) are offered
for one-click adding on the Projects page. Explicitly added paths are allowed
anywhere the oriel process can read a `.beads/metadata.json`.

Full command set:

| Command | Purpose |
|---|---|
| `oriel serve` | Start the web UI (default `127.0.0.1:4139`) |
| `oriel add <path>` | Register a Beads project folder |
| `oriel remove <id>` | Remove a project from the registry (does not touch files) |
| `oriel pin <id> [--off]` | Pin or unpin a project in the switcher |
| `oriel list` | List registered projects |
| `oriel castle` | Print the castle tools.json entry for oriel |
| `oriel service install\|uninstall\|restart\|status` | macOS LaunchAgent management (run outside nono) |
| `oriel version` | Print version |

UI routes:

| Route | Page |
|---|---|
| `/` | Project list |
| `/p/{id}` | Project overview |
| `/p/{id}/issues` | Issues |
| `/p/{id}/issues/{issue}` | Issue detail |
| `/p/{id}/graph` | Dependency graph |
| `/p/{id}/board` | Status board |
| `/p/{id}/epics` | Epics |
| `/p/{id}/health` | Project health |
| `/p/{id}/memories` | Memories |
| `/healthz` | JSON health check |
| `/api/projects/{id}/revision` | Current revision for polling |
| `POST /p/{id}/refresh` | Force re-read from `bd` |

## Configuration

State lives in `~/.local/share/oriel/` (`registry.json`).

Optional config file `~/.config/oriel/config.json`:

```json
{
  "roots": ["~/Projects"],
  "port": 4139,
  "host": "127.0.0.1",
  "poll_seconds": 5,
  "bd": "bd"
}
```

Environment variables:

| Variable | Meaning |
|---|---|
| `ORIEL_STATE_DIR` | Override state directory (default `~/.local/share/oriel`, XDG `XDG_DATA_HOME` respected) |
| `ORIEL_HOST` | Bind host override (default `127.0.0.1`) |
| `PORT` | Listen port override (default `4139`) |
| `ORIEL_ROOTS` | Comma-separated project roots |
| `ORIEL_BD` | Path to the `bd` binary |
| `XDG_CONFIG_HOME` | Base for config (`oriel/config.json`, `gatehouse/tools.json`) |

Precedence: CLI flags beat environment variables, which beat `config.json`,
which beats defaults.

## Docker

```sh
make docker-build    # or: docker build -t oriel:local .
docker compose up -d # mounts ${HOME}/Projects and a state volume
```

The image is multi-stage: `golang:1.24-bookworm` builds a static
(`CGO_ENABLED=0`) oriel from the vendored dependencies; a Debian stage
downloads the Linux `bd` release
(`beads_${BD_VERSION}_linux_${TARGETARCH}.tar.gz`, `BD_VERSION=1.3.4`); the
runtime is `debian:bookworm-slim` with `ca-certificates`, running as the
unprivileged user `oriel` (uid/gid 1000 by default, overridable with
`--build-arg APP_UID=... APP_GID=...`).

Caveats:

- **The project mount must be read-write.** Even with `--readonly`, `bd` opens
  lock files under `.beads/` (`.beads/embeddeddolt/.../LOCK`,
  `.beads.gate.lock`). Safety comes from oriel only ever calling
  `bd --readonly` and exposing no write endpoints, not from a read-only mount.
- **Bind-mount permissions.** On Linux, the container user must be able to
  open those lock files; rebuild with `APP_UID`/`APP_GID` matching the host
  owner if needed. Docker Desktop on macOS remaps ownership and works with the
  defaults.
- **Host-native is faster.** Every page read shells out to `bd`; running
  `bd` inside a container against a bind-mounted tree adds latency, especially
  on macOS. Use Docker when you want isolation or a reproducible image, not for
  speed.
- **Publishing is loopback-only** in `compose.yaml` (`127.0.0.1:4139:4139`).
  Do not expose it on a public interface.
- **Castle switcher in the container.** `XDG_CONFIG_HOME=/config`, so
  `compose.yaml` mounts `~/.config/gatehouse` read-only at
  `/config/gatehouse`; if the folder does not exist Docker creates an empty
  one and oriel falls back to its built-in gatehouse/barbican/oriel defaults.
  An optional `~/.config/oriel/config.json` can likewise be mounted at
  `/config/oriel/config.json`.
- In compose, projects are at `/projects` (`ORIEL_ROOTS=/projects`) and the
  registry lives on the named volume `oriel-data` at `/data`.

## Project layout

```
cmd/oriel/           CLI entry point
internal/bd/         bd --readonly --json client
internal/config/     XDG paths, config.json, env overrides
internal/graph/      dependency graph layout
internal/model/      shared types
internal/projects/   registry and roots scanner
internal/service/    read/revision/refresh layer
internal/ui/         templates and embedded assets
docs/CASTLE.md       castle switcher documentation
docs/SERVICE.md      macOS launchd LaunchAgent setup
vendor/              vendored Go dependencies (with license files)
scripts/smoke.sh     end-to-end smoke test
.github/             CI workflow, issue/PR templates, CODEOWNERS
```

## Development

```sh
make fmt
make vet
make test
make build
make run             # builds and runs ./bin/oriel serve
make smoke           # scripts/smoke.sh
```

Smoke test:

```sh
./scripts/smoke.sh [project-path]   # default ~/Projects/example
```

It builds `bin/oriel` if missing, uses a temporary state directory and a free
high loopback port, registers the project, waits for `/healthz`, checks `/`,
`/p/<id>`, issues, graph, and board for HTTP 200, and kills the server on
exit.

See [CONTRIBUTING.md](CONTRIBUTING.md) for the development workflow, DCO
sign-off, and PR process.
