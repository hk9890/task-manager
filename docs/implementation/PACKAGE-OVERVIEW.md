# Package Overview

**This file owns nothing.** The package table, the pure-core/shell split, and the
seam rule are normative in [ARCHITECTURE-SPEC §5](../specs/ARCHITECTURE-SPEC.md#5-the-engine).
Test layers: [TESTING.md § Layers](../TESTING.md#layers).

A one-screen orientation map of the SDK module (`sdk/tasks` + its internal
packages) and the CLI module (`cmd`).

## Layout

```
sdk/tasks/                  package tasks — public facade + imperative shell
  internal/query/           pure filter-expression engine
  internal/vfs/             the disk seam: FS interface · OS impl (osFS) · Mem (test + faults)
  internal/exec/            the process seam: Runner interface · OS runner · Fake
  internal/env/             the environment seam: Environment interface · OS impl · Fake
  internal/storetest/       fixture builder ("make a store") — test-only support package
cmd/                        taskmgr CLI (cobra); reaches a store through sdk/tasks
                            Run(args, stdout, stderr) int is the entry point;
                            Execute is os.Exit(Run(...)) and nothing else
  taskmgr/                  package main — the binary entrypoint
```

The files of `sdk/tasks` and their roles are in the ARCHITECTURE-SPEC §5 file
tables. List them with `rg --files sdk/tasks --max-depth 1 -g '*.go' -g '!*_test.go'`.

## What each package holds

- **`tasks`** — the only package consumers import. Public types
  (`Issue`/`Comment`/`Ref`/`Detail`), `Store` CRUD, `Marshal`/`Unmarshal`. The
  *imperative shell*: it composes the pure core with the `vfs` seam under the lock.
- **`internal/query`** — the QUERY-SPEC language. **Pure**: no disk, no `tasks`
  import. Compiles an expression to a `Predicate` over a `Row` interface and
  returns `*ParseError`. `tasks` adapts `*Issue`→`Row` and re-exports
  `ParseError` (`type ParseError = query.ParseError`).
- **`internal/vfs` · `internal/exec` · `internal/env`** — the three seams (disk,
  processes — hooks and git — and user environment) and the only SDK packages that call
  `os`/`syscall`. Each has a real implementation and a test double. `vfs.FS`
  (`sdk/tasks/internal/vfs/fs.go`) is the disk interface; its OS implementation
  (`osFS`: the non-`Mem` files in that directory) encapsulates temp+fsync+rename,
  flock, the copy of a tree between filesystems and the `fsnotify` watcher; `Mem` adds fault injection.
- **`internal/storetest`** — builds a populated store from a declarative spec into
  *either* `vfs.Mem` or a real `t.TempDir()`. A normal (non-`_test.go`) package so
  black-box tests in the sdk module can import it; because only test files import
  it, it never ships in a binary.
- **`cmd`** — flag parsing + JSON DTO rendering. Goes through `Store`.

## Rules

The seam and single-writer rules are in
[CODING.md § Single-writer rule](../CODING.md#single-writer-rule); the pure-core rule is in
[ARCHITECTURE-SPEC §5](../specs/ARCHITECTURE-SPEC.md#5-the-engine), and the write path in
[§6](../specs/ARCHITECTURE-SPEC.md#6-write-path).
