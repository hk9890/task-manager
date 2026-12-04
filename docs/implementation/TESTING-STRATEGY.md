# Testing Strategy

**This file owns nothing.** The command surface, the gates, and which one makes a
change green are normative in [docs/TESTING.md](../TESTING.md); the conventions a
test follows are in [TESTING.md § Conventions](../TESTING.md#conventions). This is
the one-screen map of how the layers sit on the tree.

Four layers, split by *what they touch*. The seam that makes the split possible is
`sdk/tasks/internal/vfs.FS` (see [PACKAGE-OVERVIEW.md](PACKAGE-OVERVIEW.md)): pure
logic needs no disk, the shell is tested on an in-memory FS, and a real temp dir is
the source of truth for durability.

## Layers

| Layer | Touches | Covers |
|---|---|---|
| **L1 pure unit** | nothing (no `os`, no `vfs`) | query lex/parse/eval (fake `Row`s), frontmatter byte round-trips, validate tables, ready/blocked graph, comment `resolve` |
| **L2 store on Mem** | `vfs.Mem` | `Store` CRUD orchestration, `nextID` across partitions, close/reopen, **fault injection** (forced rename/append failure → no torn state) |
| **L3 integration** | real `t.TempDir()` (`osFS`) | real `fsync`/`flock`/`rename`; full lifecycle; **reload via a fresh `Open()` and re-assert** |
| **L4 CLI** | temp store + cobra | command → printed output and JSON DTOs |

L1, L2 and in-process L4 run untagged; L3, forked L4 and the few cost-tagged L2
tests sit behind the `integration` tag ([TESTING.md](../TESTING.md)).

L4 runs at two speeds, in-process through `cmd.Run` or as a forked binary; when to
use each is in [TESTING.md § Conventions](../TESTING.md#conventions).

## What Mem can and cannot prove

Assert durability on a real disk (L3) and cross-process locking with forked
processes (L4); `vfs.Mem` proves logic and error handling. `vfs.Mem` fails like `osFS` when a parent directory is missing
(`requireParentDir` in `sdk/tasks/internal/vfs/mem.go`). `Mem.Rename` moves files
only; production code renames only single files (an issue `.md`, a staged content
sidecar) and moves directories with `MoveTree`, which `Mem` supports.

`vfs.Mem` **cannot** prove:

- **Crash durability**: `fsync` is a no-op in memory. A "crash" after `WriteAtomic`
  but before the parent-dir `fsync` — the rename-then-parent-dir-fsync sequence in
  `sdk/tasks/internal/vfs/os.go` — cannot be modelled in `Mem`.
- **Atomic-append tearing**: `Mem.Append` is a single map update — it cannot
  model a partial write at the boundary of an OS append. L3 is required to prove
  `O_APPEND` durability on the comment sidecar.
- **Cross-process locking**: `Mem.Lock` is an in-process mutex. `flock` behaviour
  is proven only by `cmd/lock_cli_test.go`, which contends the lock from separate
  processes.

  What `Mem.Lock` *does* model is the acquisition **failure** path, via
  `FailOn("Lock", …)`: a mutation whose lock cannot be taken must return the
  error and write nothing.

## Fixtures — one builder, two backends

`sdk/tasks/internal/storetest` builds a populated store from a spec, materialized
into `vfs.Mem` (L2, instant) or a real `t.TempDir()` (L3). Same fixture, both layers:

```go
st := storetest.New(t).
    Issue("agt-3k9f2x", storetest.Open, storetest.Parent("agt-8mq04b")).
    Closed("agt-8mq04b").
    Comment("agt-3k9f2x", "hans", "first note")
memStore := st.Mem()          // L2
diskStore := st.TempDir(t)    // L3
```

`storetest` is internal, so only `sdk`-module tests can import it; tests in
`cmd/` use the public `Store` API, `cmd.Run` for in-process assertions, or the
built binary for the subprocess cases.

## Which test package a file belongs in

A `_test.go` file in `sdk/tasks` is either **black-box** (`package tasks_test`,
sees only the exported API) or **white-box** (`package tasks`, sees unexported
identifiers too). The rule:

> **Default to black-box.** Write `package tasks` only when the test must reach
> an unexported identifier — `s.cfg`, `s.now`, `s.fs`, path helpers like
> `s.closedFilePath`, or a pure function such as `findCycle`.

Each package has **one** store fixture, and they are not interchangeable:

| Test package | Fixture | Why |
|---|---|---|
| `tasks_test` (black-box) | `storetest.New(t).Mem()` / `.TempDir(t)` | `storetest` imports `tasks` |
| `tasks` (white-box) | `newMemStore(t)` in `memstore_test.go` | importing `storetest` back would be a cycle |

`storetest` has a **third** form, for the states no builder can express:
`NewRawFixture(t, root)` creates a `.tasks/` skeleton and writes raw bytes
straight into it — `WriteIssue("closed/tst-0099.md", …)`, `WriteSidecar(…)` — so a
test can produce input the store would never write itself: malformed frontmatter,
a truncated document, a hand-seeded `closed/` entry. Like the builder, it reaches
disk through the `vfs` seam.

`newMemStore` returns the store **and** its `vfs.Mem`, so fault injection needs no
second helper: `s, m := newMemStore(t)`, then `m.FailOn(…)`. Use `newMemStore` for
every white-box store and its `vfs.Mem`.

The one duplication the split does force is `unwrap`, which exists in both
packages (`unwrap_white_test.go`, `unwrap_black_test.go`) because its signature
names types that are spelled differently on each side. That pair is deliberate;
nothing else should be.
