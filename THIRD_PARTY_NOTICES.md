# Third-party notices

oriel is distributed under the Apache License 2.0 (see `LICENSE`). It includes
the Go module listed below, vendored under `vendor/` so that the default build
is offline and reproducible. The module remains under its own license; the full
license text is kept next to the vendored source at the path shown. The
`vendor/` license files must not be removed.

This inventory follows `go.mod` and `vendor/modules.txt`.

## Direct dependencies

| Module | Version | License | Copyright notice | Vendored license |
|---|---|---|---|---|
| `github.com/yuin/goldmark` | v1.7.13 | MIT | Copyright (c) 2019 Yusuke Inuzuka | `vendor/github.com/yuin/goldmark/LICENSE` |

## Transitive dependencies

None. `go.mod` has no indirect requirements beyond the direct dependency above,
and `vendor/modules.txt` lists only `github.com/yuin/goldmark`.

## Notes

- `github.com/yuin/goldmark` is the Markdown parser used to render issue and
  memory descriptions. It is vendored under `vendor/github.com/yuin/goldmark/`
  with its MIT license text.
- The Docker image downloads the Linux `bd` release binary from the Beads
  project at build time; it is not part of this Go module or `vendor/` tree.
  Beads is distributed under its own license.
- No third-party code is copied into the project outside `vendor/`. If a
  dependency changes or is added, update this file and retain its license text
  in `vendor/`.
