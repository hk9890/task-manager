# Overview

The map of this repository: where things live, the invariants a design has to respect,
and the expressions that find the rest.

## Repository layout

```
github.com/hk9890/task-manager     root module — the taskmgr CLI (cobra)
├── cmd/                          one file per command group, plus rendering
│   ├── root.go                   the command tree and the three persistent flags
│   ├── render.go                 human tables, detail blocks, and the JSON DTOs
│   ├── guide.go                  the how-to that ships inside the binary
│   ├── commands.go               the machine catalog, derived from the live tree
│   └── taskmgr/                  package main
├── sdk/tasks/                    separate module — the storage engine and the public API
│   ├── internal/vfs/             the disk seam: the FS interface, the OS implementation, and Mem for tests
│   ├── internal/exec/            the process seam: hooks, and git for publishing
│   ├── internal/env/             the environment seam: HOME, TASKMGR_*, the hostname and the PID
│   ├── internal/query/           the filter-expression engine — pure, imports nothing of tasks
│   └── internal/storetest/       fixture builder; every test store is built through it
├── scripts/checkdocs/            the doc gate (DOCUMENTING.md)
├── scripts/checkgo/              the Go patch check on go.work's toolchain line (TESTING.md)
└── docs/
    ├── decisions/                one record per design decision in force
    ├── specs/                    the normative contract — the table below
    ├── implementation/           orientation maps that own nothing; the specs are normative
    └── user-guide/               the pages for someone who installed taskmgr (DOCUMENTING.md)
```

## Key concepts

- The engine is a pure core and an imperative shell over three seams: disk, process,
  environment — [ARCHITECTURE-SPEC §5](specs/ARCHITECTURE-SPEC.md#5-the-engine).
- Ready and blocked come from the `blocked_by` graph, not from the `status` field —
  [TASK-STORAGE-SPEC §9](specs/TASK-STORAGE-SPEC.md#9-ready--blocked-semantics).
- The invariants a design has to respect are
  [ARCHITECTURE-SPEC §7](specs/ARCHITECTURE-SPEC.md#7-core-invariants) and the records
  in [decisions/](decisions/).

## Specifications

The specs are **normative**. Which one owns a subject:

| Spec | Owns |
|---|---|
| [ARCHITECTURE-SPEC](specs/ARCHITECTURE-SPEC.md) | The layers, the two modules, the pure-core/shell split, the write path, the invariants |
| [TASK-STORAGE-SPEC](specs/TASK-STORAGE-SPEC.md) | The on-disk format: directory layout, every file type, IDs, validation, the partitions |
| [CONFIG-SPEC](specs/CONFIG-SPEC.md) | The per-user home, the central store root and registry, and the store-resolution algorithm |
| [CLI-SPEC](specs/CLI-SPEC.md) | The `taskmgr` command surface — commands, options, exit codes, and the JSON DTOs |
| [SDK-SPEC](specs/SDK-SPEC.md) | The public `sdk/tasks` Go API |
| [QUERY-SPEC](specs/QUERY-SPEC.md) | The filter-expression language: grammar, fields, operators, evaluation scope |
| [HOOK-SPEC](specs/HOOK-SPEC.md) | Lifecycle-gate hooks: the eight events, the payload, the decision contract |

Two documents under [implementation/](implementation/) orient without owning anything:
[PACKAGE-OVERVIEW](implementation/PACKAGE-OVERVIEW.md) maps the packages,
[TESTING-STRATEGY](implementation/TESTING-STRATEGY.md) the four test layers.

## Finding things

```bash
rg -n 'Use:\s+"' cmd/                                    # every command the CLI serves
rg -n '^func \(s \*Store\)' sdk/tasks/                   # every operation the engine offers
rg -n '^\tErr\w+' sdk/tasks/*.go                         # the error sentinels callers match with errors.Is
rg -n 'kind: field' sdk/tasks/internal/query/parse.go    # every query field and the operators it allows
rg -n 'mayImport\w+ :=|mayDeclareStoreMethods :=|^\t\t"\w+\.go":' sdk/tasks/importboundary_test.go  # the four shell exemption lists
rg -n 'add\("' sdk/tasks/validate.go                    # every field constraint enforced before a write
rg -n 'MaxInlineBody|joinInlineBody' sdk/tasks/overflow.go      # the body-overflow watermarks
rg -n '<field-name>' sdk/tasks/frontmatter.go            # how a stored field is read and written
```

Start from `sdk/tasks/store.go` for the engine's entry points and `cmd/root.go` for the
command tree. `sdk/tasks/doc.go` is the package's own orientation.

## External resources

| Resource | Where |
|---|---|
| Published SDK reference | https://pkg.go.dev/github.com/hk9890/task-manager/sdk/tasks |
| Git remote and releases | https://github.com/hk9890/task-manager |
| The hook packages, and their own tests | https://github.com/hk9890/task-manager-packages — installed with `taskmgr package repo add`, never vendored here |
| Command framework | [`spf13/cobra`](https://pkg.go.dev/github.com/spf13/cobra) (resolved version: `go.mod`) |
| YAML encoder — one of the SDK's two dependencies | [`go.yaml.in/yaml/v3`](https://pkg.go.dev/go.yaml.in/yaml/v3) |
| File notifications behind `Store.Watch` — the other | [`fsnotify/fsnotify`](https://pkg.go.dev/github.com/fsnotify/fsnotify) |
