# Architecture Specification

## 1. What it is

A lean, file-based task tracker. Issues, dependencies, and ready-work computation
live as plain files in a directory tree under version control — no database, no
daemon, no merging sync engine.

---

## 2. Design goals

1. **File-based.** A task is a file; the store is a directory tree. Sharing is
   whatever the surrounding version control already does.
2. **Small and legible.** Only issues and the relationships between them. Every
   artifact is human-readable text that diffs cleanly.
3. **One writer.** A single engine owns all file access. Centralizing writes is
   what makes it possible to validate every change and guarantee that nothing
   malformed or half-written reaches disk
   ([decision 0002](../decisions/0002-one-engine-is-the-only-code-that-touches-a-store.md)).
4. **Minimal dependencies.** The engine pulls in almost nothing, so it can be
   embedded by other programs without weight.

---

## 3. Layered structure

The system is one storage engine with thin front ends over it. Nothing reaches
the files except through the engine.

```
                 ┌────────────────────┐
                 │   taskmgr (CLI)    │   front end (thin)
                 └─────────┬──────────┘
                           ▼
                 ┌────────────────────┐
                 │  sdk/tasks (engine)│   validation · locking · atomic writes
                 └─────────┬──────────┘
                           ▼
                 ┌────────────────────┐
                 │   .tasks/ on disk  │   files under version control
                 └────────────────────┘
```
**Every front end goes through the engine — and only the engine.** A front end
never reads or writes files directly; it calls SDK functions. The CLI (`taskmgr`) is
the only consumer. Any Go program may import `sdk/tasks`; there is no subprocess or
wire protocol between a consumer and the engine.

- **Engine (`sdk/tasks`)** — the only code that reads or writes issue files, publishing
  them to a git mirror included ([SDK-SPEC](SDK-SPEC.md) §8). It
  enforces the on-disk format, validates input, computes ready/blocked and derived
  edges, and serializes concurrent writers.
- **CLI (`taskmgr`)** — a command-line front end for agents and humans; a thin
  wrapper that parses flags and calls the engine ([CLI-SPEC](CLI-SPEC.md)).

---

## 4. Modules

Two Go modules:

```
github.com/hk9890/task-manager            root module — the taskmgr CLI (cobra)
├── cmd/                                 command groups + output rendering
│   └── taskmgr/                         package main — wires command execution
├── scripts/                             repo tooling shipped in neither binary
│   ├── checkdocs/                       package main — the doc gate, stdlib only
│   └── checkgo/                         package main — the Go patch check, stdlib only
└── sdk/                                 separate module — the engine
    └── tasks/                           package tasks: storage engine + public API
```

- **`sdk` is its own module** so consumers import
  `github.com/hk9890/task-manager/sdk/tasks` without inheriting the CLI's
  dependencies.
- **Module wiring.** The root `go.mod` carries **no `replace`**: it requires the
  published `…/sdk vX.Y.Z`, which consumers and release builds resolve from the
  `sdk/vX.Y.Z` tag. The committed `go.work` (`use . ./sdk`) points *local* builds at
  the in-tree copy and is ignored by `go install <module>@<version>`. A release
  therefore bumps the pin; it never removes a directive. No module in this
  repository uses a `replace` directive.
- **`main` is at `cmd/taskmgr/`**, not the module root, so
  `go install …/cmd/taskmgr@latest` yields a binary named `taskmgr`.

---

## 5. The engine

`sdk/tasks` is divided into a **pure core** (no filesystem access) and an
**imperative shell** that bridges the core to the three seams (`internal/vfs`,
`internal/env`, `internal/exec`).

### Package layout

| Package | Kind | Responsibility |
|---|---|---|
| `tasks` (facade) | imperative shell | Public API for consumers: `Store` CRUD, `Marshal`/`Unmarshal`, locking. Composes pure core with the vfs seam. |
| `tasks/internal/query` | pure | Filter-expression language (QUERY-SPEC). Compiles a query to a `Predicate` over a `Row` interface; no disk, no `tasks` import. |
| `tasks/internal/vfs` | disk seam | One of three packages that call `os`/`syscall`. `FS` interface + `osFS` (real: `WriteAtomic`, `WriteInPlace` (a lock file's content, no rename), `Append`, `flock` (`Lock` blocks, `TryLock` does not; `LockDir` and `TryLockDir` lock a store directory with its lock file), `Remove`/`RemoveAll`, `MoveTree` (a rename; `ErrCrossDevice` between filesystems), `CopyTree`, `Watch` over `fsnotify`) + `Mem` (in-memory, for tests). |
| `tasks/internal/exec` | process seam | Another `os`/`syscall` package: runs the processes the engine spawns — hooks (HOOK-SPEC; kill semantics §7.1) and git for publishing the central stores (SDK-SPEC §8). `Runner` interface + OS runner + `Fake` (scripted, for tests). |
| `tasks/internal/env` | environment seam | The third `os`/`syscall` package: reads the user environment (CONFIG-SPEC) — `UserHomeDir`, `Getenv`, `Hostname`, `Getpid` — to locate the taskmgr home for store resolution and for the machine-wide hook packages a write inherits (HOOK-SPEC §3.5). `Environment` interface + OS impl + `Fake` (for hermetic tests, no real `HOME`). |
| `tasks/internal/storetest` | test support | Fixture builder: constructs a populated store into `vfs.Mem` (L2) or a real `t.TempDir()` (L3) from a declarative spec, plus `RawFixture` for raw on-disk bytes. Reaches disk through the `vfs` seam, and is held to the seam rule like any other package. |

### Imperative-shell files

A **closed set**: a new non-test file in `sdk/tasks` is pure core unless it is added
to the guard's lists in `TestImportBoundary_PureCoreNoSeams`
(`sdk/tasks/importboundary_test.go`). The test holds the lists, and they are read there.
Only a file on `mayDeclareStoreMethods` may declare a `*Store` method. Importing a seam
is a separate exemption, and each of the three seams carries its own list:
`mayImportVFS` (disk), `mayImportEnv` (user environment) and `mayImportExec`
(processes: hooks and git).

The lists are separate because each rule exempts different files. One shared list was
rejected: it lifts every check at once, so a file added for its `*Store` methods would
stop having its imports checked as well. `packageload.go` shows the split: it imports
the seams but declares no `*Store` method.

| File | Responsibility |
|---|---|
| `store.go` | Discovery, CRUD, ID allocation over the directory listing it reads via the seam, and the four dependency/related edge mutations; routes every file op through `internal/vfs`. |
| `comments.go` | Comment sidecar: the `Comments`/`AddComment`/`EditComment`/`DeleteComment` methods, plus append and `replaces`/tombstone resolution to the effective log. |
| `content.go` | Body-overflow sidecar I/O: the two-file write ordering, sidecar read/removal, `ResolveBody` (TASK-STORAGE-SPEC §4.6). The rule it applies is pure and lives in `overflow.go`. |
| `config.go` / `registry.go` | Load/persist the global config (`LoadGlobalConfig`/`SaveGlobalConfig`) and the central registry (CONFIG-SPEC §2–§3); gather the resolution inputs (home/env via `internal/env`, walk-up + symlink canonicalization via `internal/vfs`) and feed them to `resolve.go`; central store creation. |
| `list.go` | `Ready`, `Blocked`, `Graph`, `Detail`, `Details`, `List`, `ListPage`: read the hot index and the `closed/` partition through the seam, then apply the pure rules in `ready.go`. |
| `mutation.go` | `MutationResult` and the gated-write sequence every mutation shares — validate+index (§6 step 3), pre-hooks around the write (step 4), hints/warnings after post-hooks (step 7). |
| `import.go` | The `Import` primitive: a direct write of a complete externally-sourced end-state (caller supplies status and timestamps, unlike `Create`). |
| `hookrun.go` | Runs hooks for a transition via the `internal/exec` seam; applies the timeout and interprets the gate verdict (§6 steps 4 and 7). |
| `log.go` | `WithLogger` and the `slog` plumbing; the no-op default. |
| `publishrun.go` | `InitPublish`, `Publish`, `PublishStatus`, `CheckPublish` (SDK-SPEC §8): runs git in the central stores' work tree via the `internal/exec` seam and takes the publish, central-root and store locks, and `CheckPublish`'s lock on `.publish.attempt`. Declares no `*Store` method: it locks a store by its directory, as a move does. |
| `packageload.go` | Reads a package directory through the vfs seam and merges the two `use:` lists into the chain a mutation runs (HOOK-SPEC §3.5). Declares no `*Store` method: everything is a function over the seams and the directories. |
| `packagerepo.go` | `PackageRepos`, `PackageReposDir`, `PackageRepoDir`, `RemovePackageRepo`: the installed package repositories under `<home>/packages` (HOOK-SPEC §3.5), read and removed through the vfs and env seams. Declares no `*Store` method. |

### Pure-core files (no filesystem access)

The complement of the shell files above, and what `TestImportBoundary_PureCoreNoSeams`
enforces. A pure-core file may not import `os` or any of the three seams, **and may not
declare a method on `*Store`**: a method reaches the seam through a field of the
store, which no import list reveals, and cannot be called without constructing a
store — which is the property that makes L1 testing impossible.

| File | Responsibility |
|---|---|
| `model.go` | `Issue`, `Comment`, `Ref`, `Detail`; status/type enums; priority bounds. |
| `ids.go` | Collision-resistant base36 ID allocation over a name list. |
| `frontmatter.go` | File ⇄ `Issue` (de)serialization (`Marshal` / `Unmarshal`). |
| `overflow.go` | The body-overflow rule: the split/join watermarks (`layoutFor`) and rendering an issue into its `.md` and sidecar halves (`renderForWrite`). Decides from a byte count and a bool; the I/O is in `content.go`. |
| `validate.go` | Single-issue field invariants, and which violations a write introduces. |
| `refs.go` | The reference and edge rules: references that name no issue, refused cycles, and the message for a fault that an edge list already stores. Plain functions over an issue index, an "is this closed?" predicate and a lookup of the stored issue; the methods that supply them are in `store.go`. |
| `batch.go` | The rules of a `CreateBatch` set: local refs to allocated IDs and the referenced-first write order. `store.go` writes the set. |
| `ready.go` | The graph rules: open-blocker computation, cycle detection (blockers, and the parent chain of a set), sort and window. Plain functions over an issue index and an "is this closed?" predicate; the methods that supply both are in `store.go`. |
| `link.go` | The link grammar (CLI-SPEC "Links"): `ParseLink`, `Link.String`, `Link.Filter`, `QueryLink`, and the exact-then-case-fold match of a link's store name against the registered names; no FS. |
| `resolve.go` | Canonical path matching and store-resolution precedence (CONFIG-SPEC §4): lexical canonicalization, ancestor/longest-prefix match, local-then-central decision; no FS. |
| `transition.go` | Classifies an old/new `Issue` pair into a transition and derives its `pre-`/`post-` event names; issue cloning and equality. |
| `query.go` / `search.go` | The query surface: the `*Issue`→`query.Row` adapter and the `ParseError` alias, and `SearchExpr` free-text→expression. |
| `criteria.go` | The `Criteria` builder and `Build`, which compiles it to a filter expression. A caller passes the result as `Filter.Expr` to `List` or `ListPage`, in `list.go`. |
| `hooks.go` | Hook types (`Hook`) and their compilation into the runnable chain (HOOK-SPEC §3). Pure: it takes a resolved chain and returns a validated one. |
| `packages.go` | The hook-package format (HOOK-SPEC §3.6) as pure core: manifest decoding, `use:` entry resolution, the `argv[0]` rule, and the check of a `use:` change, which checks only what a write introduces. |
| `hookpayload.go` | Builds the JSON payload handed to a hook process (HOOK-SPEC §5). |
| `publish.go` | The pure half of publishing: the machine-ID grammar and hostname derivation (CONFIG-SPEC §2), the exclude patterns built from the engine's own file names, the fixed git settings and identity, how a git exit reads, the publish lock holder's content, and the publish state record. |
| `configdoc.go` | Renders a config change back into an existing `config.yaml`, leaving unknown keys and comments as the author wrote them. Maps bytes to bytes. |
| `watch.go` | Merges the changed paths of a watch into the change signals of `Watch` (SDK-SPEC §4) — the quiet period, the one-signal channel, the lock-file filter. A function over a channel of paths; the method that feeds it from the vfs seam is in `store.go`. |
| `doc.go` | Package documentation. |

### Seams and os/syscall confinement

`internal/vfs` (disk), `internal/exec` (processes: hooks and git), and `internal/env`
(user environment) are the **only** three locations for `os`/`syscall` calls. Every
other package — pure core and imperative shell alike — reaches the filesystem via
the `vfs.FS` interface, spawns processes via the `exec.Runner` interface, and
reads the environment via the `env.Environment` interface, so all three can be
swapped for in-memory/scripted/fake implementations in tests. Store resolution
(CONFIG-SPEC) therefore reads `HOME` and the environment **only** through the `env`
seam — keeping it hermetically testable with no real `HOME` touched — which is why
the engine, not a front end, can own resolution without sacrificing test isolation.
`cmd/`, which cannot import `internal/env`, reads the environment only through
`cmd/env.go`, enforced by `TestEnvReads_GoThroughTheSeam`
([CODING.md § Where changes go](../CODING.md#where-changes-go)).

**A store carries the seams its resolution used**, rather than reaching for the OS
ones once it is built. A write reads the per-user config through the `env` seam to
inherit machine-wide hook packages (HOOK-SPEC §3.5), so a store that swapped in `env.NewOS()`
after an injected resolution would read the developer's real home — which makes
that inheritance untestable anywhere else, and quietly undoes the isolation the
seam exists for.

This confinement is enforced at two levels:

- **Code rule**: [CODING.md](../CODING.md) — `os`/`syscall` calls go through the
  three seams.
- **Guard test** (`importboundary_test.go`): `TestImportBoundary_OnlyVfsImportsOS`
  fails the test run if any non-test file outside those three seams imports `os` or
  `syscall`; `TestImportBoundary_PureCoreNoSeams` fails if a pure-core file gains
  an import of any of the three.

  The rule has **no exception for test support**: `internal/storetest` reaches disk
  through `vfs.NewOS()` and is checked like every other package.

---

## 6. Write path

Every mutation follows the same path, which is where the "one writer" guarantee is
enforced:

1. **Acquire the store lock** — an in-process mutex, then an exclusive `flock` on
   the store directory and `.lock` in it (TASK-STORAGE-SPEC §4.5); concurrent writers serialize here, whether goroutines in one
   process or separate processes. A store opened `WithLockTimeout` leaves here with
   `ErrStoreBusy` and writes nothing when the wait runs out ([SDK-SPEC](SDK-SPEC.md) §7).
   A write of a store that is gone from its path leaves with `ErrStoreMoved`
   ([SDK-SPEC](SDK-SPEC.md) §6).
2. **Apply** the change to an in-memory `Issue`.
3. **Validate** field invariants and referential integrity (referenced IDs exist;
   no cycles).
4. **Run pre-hooks** for the transition ([HOOK-SPEC.md](HOOK-SPEC.md) §4). These are
   gates: the first hook that denies or errors aborts the mutation — the lock is
   released and nothing is written. The same holds when the store directory went away
   while the hooks ran.
5. **Write atomically**: temp file + `fsync` + `rename` over the target (the
   append-only comment sidecar is the one exception — `O_APPEND` + `fsync`). A
   body that overflows writes a second file, the content sidecar; each write is
   individually atomic but the pair is not a transaction, so the order is fixed
   to make every crash point readable
   ([TASK-STORAGE-SPEC.md](TASK-STORAGE-SPEC.md) §4.6).
6. **Release the lock.**
7. **Run post-hooks** outside the lock ([HOOK-SPEC.md](HOOK-SPEC.md) §4): non-vetoing
   notifications that cannot change the committed outcome.

A **set** (`CreateBatch`, [SDK-SPEC.md](SDK-SPEC.md) §4) takes this path once for all its
issues, and `Create` is a set of one: steps 2–4 run for every issue before step 5 for
any, so a refusal writes nothing. Step 5 then writes one file after another, each issue
after the issues of the set it references. The files are individually atomic and the set
is not a transaction: a failed write removes the files already written, and a process
killed between two writes leaves the earlier issues, every edge of which resolves.

Reads take a fresh snapshot of the directory and never hold the lock.

---

## 7. Core invariants

- **One writer.** All file access funnels through the engine, the git that publishes
  the central stores included; every mutation
  serializes against all others — goroutines via an in-process mutex, processes via
  an exclusive store-wide `flock` — and the `git add` of a publish serializes against
  every mutation of a central store and every registry change, by taking the
  central-root `flock` and then each store's. This is the
  precondition for validation and atomicity
  ([decision 0002](../decisions/0002-one-engine-is-the-only-code-that-touches-a-store.md)).
- **Derived inverse edges.** Only `parent`, `blocked_by`, and `related` are stored,
  on the dependent issue. Children, "blocks", and the inverse of `related` (which is
  symmetric) are always computed by scanning
  ([decision 0006](../decisions/0006-only-one-direction-of-a-relationship-is-stored.md)).
- **No counter file.** IDs are random base36 tokens checked against existing IDs
  ([decision 0005](../decisions/0005-an-issue-id-is-a-random-token-with-no-counter.md)).
- **Bounded hot files.** No issue file the engine writes exceeds ~64 KiB; a larger
  body moves to a content sidecar ([TASK-STORAGE-SPEC.md](TASK-STORAGE-SPEC.md) §4.6).
  One exception: a file written before overflow existed keeps its inline body until
  its next mutation splits it. The inline-comment migration (TASK-STORAGE-SPEC §4.4
  rule 7) rewrites such a file without the inline comments and does not split it.
- **Hot/cold separation.** Active issues and closed history are physically
  separated so the common path stays proportional to open work, not total history.
  The partition axis is **open-vs-closed only** — deferred or long-parked issues
  stay in the hot set; there is no `parked/` partition
  ([decision 0004](../decisions/0004-a-store-partitions-issues-into-open-and-closed-only.md)).

---

## 8. Consumers

- **`taskmgr`** — stateless: each invocation opens the store, performs one operation,
  and exits.

---

## 9. Non-goals

Deliberately out of scope. Where a decision record holds the reason, the item links it;
where an item gives no reason, it is unused weight:

- a **knowledge base**: no retrieval layer, no indexing, no embedding, no
  "prime"-style context assembly. `type: doc` stores a document *as an issue* —
  it gets an ID, a lifecycle, `related` edges, and the same query language as
  everything else, and nothing more
  ([decision 0012](../decisions/0012-taskmgr-is-not-a-knowledge-base.md));
- external tracker integrations (Jira, Linear, GitHub);
- a database or SQL backend
  ([decision 0001](../decisions/0001-a-store-is-plain-text-files-with-no-database.md));
- a **sync engine or federation** — `taskmgr sync` only publishes a machine's central
  stores as a read-only mirror ([SDK-SPEC](SDK-SPEC.md) §8;
  [decision 0003](../decisions/0003-sync-publishes-a-read-only-mirror-that-one-machine-pushes.md));
- swarms, configurable status/type catalogs, and **policy baked into the core** — rules
  like "tests must pass before close" are not engine features; they live in the hook
  extension system ([HOOK-SPEC.md](HOOK-SPEC.md)), which runs user scripts at
  transitions and keeps the core free of policy
  ([decision 0007](../decisions/0007-policy-lives-in-hooks-and-the-engine-holds-none.md));
- **multi-project workspaces** — a store still tracks exactly **one** project; there
  is no enclosing workspace that aggregates several projects, and no `--project`
  selection. A store may live outside its repo under a per-user central root and be
  found by path ([CONFIG-SPEC.md](CONFIG-SPEC.md)), but that resolves to a single
  store — it is not a workspace;
- a **REST / HTTP API** or other remote front end;
- a **metrics, TSDB or tracing backend** — no Prometheus endpoint, no OpenTelemetry, no
  spans. Structured `slog` records are the only monitoring mechanism; a number is
  aggregated from them ([MONITORING.md](../MONITORING.md));
- always-on **telemetry** or phone-home;
- an **audit log** as a feature — the git history of `.tasks/` already records every
  committed change, and logs are for diagnosis, not a second source of truth.

A small **filter-expression language** for selecting issues (QUERY-SPEC.md) is in
scope; a general SQL/query engine backed by a database is not.

---

## 10. Dependencies & philosophy

The engine has two dependencies: `go.yaml.in/yaml/v3` for YAML encoding, and
`github.com/fsnotify/fsnotify` for the file notifications behind `Store.Watch`
(SDK-SPEC §4), which brings in `golang.org/x/sys`. The CLI adds a command
framework.

`fsnotify` is imported by `internal/vfs` alone. The alternative with no
dependency was to poll file modification times: its idle cost grows with
`closed/`, which has no bound, and its latency is the poll interval. The watch
has that same growth on macOS and the BSDs alone (SDK-SPEC §4), and there it is
a cost at the start, not one paid each second. A watcher
written here against each operating system's own interface would be the same
code as `fsnotify`, maintained in this repository.
