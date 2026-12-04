# Contributing to task-manager

Thanks for your interest in improving task-manager! This guide is the
human-readable on-ramp; the deeper engineering rules live in [`docs/`](docs/).

## Project layout

Two Go modules over one storage engine (see [docs/OVERVIEW.md](docs/OVERVIEW.md)):

- root (`.`) — the `taskmgr` CLI (cobra).
- `sdk/` — the dependency-light storage engine and SDK (`sdk/tasks`).

## Prerequisites

- **Go 1.27+** (the exact toolchain is pinned in `go.work`).
- [`mise`](https://mise.jdx.dev): `mise install` provisions the toolchain CI uses,
  golangci-lint included. The gate a pull request needs, `mise run quality:full`,
  runs only through it.

## Build & test (the green gate)

```bash
mise run build         # -> ./bin/taskmgr  (or: make build)
make install           # build and put `taskmgr` on your $PATH
mise run quality:full  # the green gate; docs/TESTING.md lists what it runs
```

Run `quality:full` before pushing. [docs/TESTING.md](docs/TESTING.md) owns the gate and
names the two CI checks it leaves out.

## Where changes go

**Only the SDK (`sdk/tasks`) writes the store**; the CLI calls it. Read
[docs/CODING.md](docs/CODING.md) before you touch code.

## Keep the docs in sync

The behaviour of the CLI, SDK, storage format, query language, hooks, and config
is specified under [docs/specs/](docs/specs/). If you change behaviour, update the
relevant spec in the same change; no test catches a stale spec
([docs/REVIEWING.md](docs/REVIEWING.md#blocking)). A change a user would notice
also updates the page covering it in [docs/user-guide/](docs/user-guide/README.md).

`mise run check:docs` is the gate over the doc set; it runs inside `quality`.
Conventions: [docs/DOCUMENTING.md](docs/DOCUMENTING.md).

## Pull requests

- **No direct commits to `main`.** Branch, push, and open a PR
  (see [docs/CHANGE-WORKFLOW.md](docs/CHANGE-WORKFLOW.md)).
- Fill in `.github/PULL_REQUEST_TEMPLATE.md`.

## Reporting bugs & requesting features

Use the GitHub issue templates. For security issues, **do not** open a public
issue — follow [SECURITY.md](SECURITY.md) instead.

## License of contributions

This project is licensed under the Apache License 2.0. By submitting a
contribution, you agree that it is licensed under the same terms (Apache-2.0
§5 — inbound = outbound). No separate CLA is required.
