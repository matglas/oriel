# Security policy

oriel is a read-only local web UI ("project window") for Beads projects. It
renders Beads data fetched through `bd --readonly` and exposes no write
endpoints for Beads data. Reports about the read-only guarantee, host checks,
or rendering of untrusted content are taken seriously.

## Supported versions

| Version | Supported |
|---|---|
| `0.1.x` (current release) | Yes |
| `main` | Best effort, for issues that affect the next release |
| Older snapshots or forks | No |

This is a young project; only the current release line receives security fixes.
Fix releases are published from the `main` branch.

## Reporting a vulnerability

**Do not open a public issue, discussion, or pull request for a
vulnerability.**

Use GitHub's private vulnerability reporting:

1. Open <https://github.com/matglas/oriel/security/advisories/new>.
2. Describe the issue and its impact.
3. Include a minimal reproduction if you can, using a **temporary state
   directory** (`ORIEL_STATE_DIR=$(mktemp -d)`) and a loopback host/port.

If GitHub Security Advisories are unavailable, contact the maintainer,
[@matglas](https://github.com/matglas), through GitHub to arrange a private
channel before sharing details.

We will acknowledge the report, investigate, and coordinate disclosure and a
fix. Please give us a reasonable window before publishing.

## Security model

- **Read-only by construction.** Every `bd` invocation runs with `--readonly`.
  oriel exposes no write endpoints for Beads data. The only POST routes manage
  the project registry (`/projects/add`, `/projects/remove`, `/projects/pin`)
  and re-read state from `bd` (`/p/{id}/refresh`).
- **References only.** The registry (`registry.json`, default
  `~/.local/share/oriel/registry.json`) stores a project id, name, and path.
  oriel never copies, moves, or deletes project files.
- **No authentication.** oriel listens on loopback (`127.0.0.1`) by default. It
  has no login, API key, or session auth. Binding additional addresses
  (`--host 127.0.0.1,<private-ip>` or `ORIEL_HOST`) is for trusted private
  networks only, such as ZeroTier. Never bind a public interface or publish the
  port on one.
- **Host and origin checks.** The HTTP server validates the `Host` header and
  rejects cross-origin POSTs, with an opaque-origin allowance for the local
  editor side panel. These checks keep a web page in your browser from driving
  the local UI; they are not a substitute for network isolation.
- **Untrusted content.** Beads issue text, comments, paths, and memories are
  treated as untrusted input. Templates are auto-escaped, Markdown rendering
  uses the vendored `github.com/yuin/goldmark` parser, and project paths are
  validated before use.

## Scope

In scope:

- The read-only guarantee: any path where oriel could change Beads data, run
  `bd` without `--readonly`, or copy/move/delete project files.
- Host and origin checks on the HTTP server, including the loopback/private
  network binding rules and opaque-origin handling for POST requests.
- Untrusted content handling: HTML/JS injection through Beads issue text,
  comments, labels, memories, project names, paths, or castle tool entries.
- The registry and state/config file handling, including path traversal or
  unexpected file writes outside the state directory and logs.
- The macOS LaunchAgent installer (`oriel service install`) writing files or
  invoking `launchctl` with unexpected arguments.

Out of scope, by design:

- Anyone who can reach the bound port on a trusted private network or on
  loopback. oriel has no authentication; do not expose it to an untrusted
  network.
- A same-user process that can already read the project files, the registry,
  or the config file, or write the state directory.
- Bugs in `bd` or Beads itself. Report those to the
  [Beads project](https://github.com/gastownhall/beads).
- Issues in gatehouse, barbican, or other tools linked from the castle
  switcher. The switcher is links only; oriel never proxies another tool.
- A user who explicitly configures `--host 0.0.0.0` or publishes the container
  port publicly and exposes an unauthenticated UI.

## What not to include in reports

- Real registry files, state directories, logs, or project databases.
- Real private network addresses, hostnames, user paths, or secrets from your
  machine. Redact them or use placeholders such as `192.0.2.10` and
  `example.test`.
- Public proof-of-concept that targets a live oriel instance on a real port or
  a real Beads workspace. Reproduce with a temporary state directory and a
  throwaway test project.

## Agent policy

If you are an AI agent contributing to or testing this repository, the rules in
[AGENTS.md](AGENTS.md) apply. In short: oriel is read-only; never add a `bd`
write path, never remove `--readonly`, never add authentication bypasses or
weaken host/origin checks, and use temporary state directories for any
end-to-end testing.
