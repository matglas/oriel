# The castle switcher

gatehouse, barbican, and oriel make up the local "castle". Each tool's page
carries the same small switcher menu (the castle map) that links to the other
tools. All three read the same file:

```
$XDG_CONFIG_HOME/gatehouse/tools.json      (default ~/.config/gatehouse/tools.json)
```

The switcher is **links only**. No tool proxies another. oriel renders the
menu from `tools.json` and links out; a missing or invalid file simply yields
the built-in entries.

## Ports and roles

| Tool | Role | Port |
|---|---|---|
| gatehouse | human gate | 4137 |
| barbican | command guard | 4138 |
| oriel | project window | 4139 |

## Entry for oriel

`oriel castle` prints the entry:

```json
{"name": "oriel", "role": "project window", "url": "http://localhost:4139/"}
```

A complete file with all three tools (gatehouse is always present and is
inserted first if omitted):

```json
{
  "tools": [
    { "name": "gatehouse", "role": "human gate", "url": "/" },
    { "name": "barbican", "role": "command guard", "url": "http://localhost:4138/" },
    { "name": "oriel", "role": "project window", "url": "http://localhost:4139/" }
  ]
}
```

## How each tool picks it up

- gatehouse reads `tools.json` for its castle menu and the mobile `/m/tools`
  page.
- barbican reads the same file for its switcher.
- oriel reads the same file for its switcher. `oriel serve` is read-only with
  respect to this file.

Running `oriel castle` only prints the entry. To install a complete map
through the normal approval flow, write a small gatehouse runbook that
installs your `tools.json` to `~/.config/gatehouse/tools.json` (for example
`gatehouse request <runbook>.yml --wait`). Use your private
network address in the template; the examples here use the RFC 5737 test
address `192.0.2.10`.

## Rules

- `url` is a relative path (`/...`) or an absolute `http`/`https` URL.
  `javascript:`, `data:`, `file:`, and protocol-relative `//host` values are
  rejected.
- Gatehouse hides loopback entries from a remote session, because on a phone
  `127.0.0.1` is the phone, not this machine. oriel renders the map as written;
  for remote use, configure a private-network URL (for example the ZeroTier
  address) for any tool that should be reachable from another device.
- `XDG_CONFIG_HOME` is respected by all tools. oriel's own config lives at
  `$XDG_CONFIG_HOME/oriel/config.json`; its state lives at
  `$ORIEL_STATE_DIR` or `~/.local/share/oriel/registry.json`.

## Loopback rule

All three tools bind loopback by default. oriel listens on `127.0.0.1:4139`
and has no authentication because it is not meant to leave the machine or a
private network. To expose it on a private network (for example ZeroTier),
bind loopback and that interface explicitly:

```sh
oriel serve --host 127.0.0.1,192.0.2.10
```

Then use `http://192.0.2.10:4139/` in `tools.json` so remote castle links
reach the machine instead of their own loopback. In Docker, compose publishes
`127.0.0.1:4139:4139` only.
Inside the container, `XDG_CONFIG_HOME=/config`, so the switcher file is
mounted at `/config/gatehouse/tools.json` (read-only) and oriel's optional
config at `/config/oriel/config.json`. An oriel-specific config directory on
the host, containing both `gatehouse/tools.json` and `oriel/config.json`, can
be mounted at `/config` instead of mounting single files.
