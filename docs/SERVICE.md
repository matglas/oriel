# Run oriel at login (macOS launchd)

`oriel service` installs a per-user macOS **LaunchAgent** so `oriel serve`
starts at login and keeps running. The job is named `oriel`, so it appears in
System Settings → General → Login Items and Allow in Background.

This is a login service, not a boot service. It starts in the Aqua session
(`LimitLoadToSessionType = Aqua`), not before login.

The plist sets `ProcessType = Interactive`. oriel is a local web UI whose
requests launch `bd` (embedded Dolt) subprocesses; the `Background`
classification throttles CPU and I/O hard enough that `bd` calls can exceed
oriel's 20s timeout on a loaded machine. `Standard` still applies light
resource limits, so the interactive classification matches the app-like
responsiveness the UI needs.

## Run install yourself, outside nono

The agent sandbox cannot write `~/Library/LaunchAgents` or talk to your launchd
domain, so install the service yourself from a terminal **outside nono** as
your normal user.

Install the binary to a stable path first if you want the job to survive
`make clean` in the checkout:

```sh
cd oriel
make install                      # ~/.local/bin/oriel
~/.local/bin/oriel service install --host 127.0.0.1,192.0.2.10 --port 4139
```

The plist records the absolute path of the executable you ran. If you run
`./bin/oriel service install` instead, the job points into the checkout.

This:

1. writes `~/Library/LaunchAgents/oriel.plist` (mode `0644`);
2. creates `~/Library/Logs/oriel/`;
3. runs:

```sh
/bin/launchctl bootout gui/$(id -u)/oriel        # best effort
/bin/launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/oriel.plist
/bin/launchctl enable gui/$(id -u)/oriel
/bin/launchctl kickstart -k gui/$(id -u)/oriel
```

An existing plist is not overwritten unless you pass `--force`.

### Preview without changing anything

```sh
oriel service install --dry-run
oriel service install --print      # same as --dry-run
```

The dry run prints the plist and the launchctl commands but does not write the
plist, create directories, or call launchctl.

### Host, port, roots, state, bd binary

Defaults come from the current environment and then the normal `serve`
defaults: host `127.0.0.1`, port `4139`, roots `~/Projects`, state directory
`~/.local/share/oriel`, and `bd` from `PATH`.

The flags are passed as `serve` arguments inside the plist:

```sh
oriel service install --force \
  --host 127.0.0.1,192.0.2.10 --port 4139 \
  --roots "$HOME/Projects" \
  --state-dir "$HOME/.local/share/oriel"
```

`--host 127.0.0.1,192.0.2.10` keeps loopback and adds the ZeroTier
interface, matching the castle `tools.json` entry
`http://192.0.2.10:4139/` (replace `192.0.2.10` with your private network
address). oriel has no authentication: only bind trusted private networks.

The service uses the persistent registry at `~/.local/share/oriel/registry.json`
(unless `--state-dir` says otherwise). Project folders under `~/Projects` are
offered for one-click adding on the Projects page, or register them from the
CLI:

```sh
oriel add ~/Projects/example
```

The registry of a `./bin/oriel serve` session started with a temporary
`--state-dir` is not shared with the service.

## Status

```sh
oriel service status
```

It reports whether the plist exists and whether launchd has the job loaded.
Inside nono the plist is reported as *not visible in this sandbox* when
unreadable; `launchctl` state is still printed when available.

Raw launchd checks:

```sh
launchctl print gui/$(id -u)/oriel
launchctl list oriel
```

## Logs

The LaunchAgent redirects stdout and stderr to:

```
~/Library/Logs/oriel/serve.log
~/Library/Logs/oriel/serve.err.log
```

Follow them with:

```sh
tail -f ~/Library/Logs/oriel/serve.log ~/Library/Logs/oriel/serve.err.log
```

### Automatic purge

launchd itself never rotates `StandardOutPath` files, so the served process
does it. The plist sets `ORIEL_LOG_DIR=~/Library/Logs/oriel`; `oriel serve`
checks that directory at startup and hourly, using **copy-truncate** rotation
(launchd keeps its descriptor open, so the live file is copied to `.1` and
truncated in place).

Sensible defaults for a local read-only viewer:

| Setting | Default | Env override (set when running `service install`) |
|---|---|---|
| Rotate when | 5 MiB **or** 24 hours old | `ORIEL_LOG_MAX_MB`, `ORIEL_LOG_ROTATE_HOURS` |
| Archives kept | 7 per file (`.1` … `.7`) | `ORIEL_LOG_KEEP` |
| Hard retention | 7 days; older archives are deleted | `ORIEL_LOG_RETENTION_DAYS` |
| Check interval | every hour, plus at startup | fixed |

That bounds the two streams to at most 8 × 5 MiB = 40 MiB each (80 MiB total)
in a pathological loop; normal usage is a few KiB per day. Only the numbered
archives `serve.log.N` / `serve.err.log.N` are managed; other files in the log
directory are left alone.

To change the policy, reinstall the plist so the environment is recorded:

```sh
ORIEL_LOG_MAX_MB=10 ORIEL_LOG_RETENTION_DAYS=14 \
  oriel service install --force --host 127.0.0.1,192.0.2.10 --port 4139
```

A manual `./bin/oriel serve` does not touch logs unless `ORIEL_LOG_DIR` is set.
To apply this to an existing LaunchAgent, install the new binary (`make
install`) and rerun `oriel service install --force` with your flags.

## Restart or stop

```sh
oriel service restart        # launchctl kickstart -k gui/$(id -u)/oriel
```

If the job is not loaded but the plist exists, `restart` bootstraps and enables
it instead. `--dry-run` prints the planned commands. Run it from a terminal
outside the job; it refuses from inside the oriel LaunchAgent unless `--force`
is passed (which kills the caller before it can report).

Temporarily stop it:

```sh
launchctl bootout gui/$(id -u)/oriel
```

Start it again without reinstalling:

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/oriel.plist
launchctl kickstart -k gui/$(id -u)/oriel
```

Remove the job completely:

```sh
oriel service uninstall
```

Uninstall boots the job out (best effort) and removes
`~/Library/LaunchAgents/oriel.plist`. It keeps the registry and logs.

## If the port is already taken

A manually started `oriel serve` on the same port will make the LaunchAgent
exit; launchd retries every `ThrottleInterval` seconds. Stop the manual copy
before installing or restarting the service.
