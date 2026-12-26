# SDK Specification — `sdk/tasks`

This document specifies the public Go API of the storage engine, the package every
consumer imports to read and write a `.tasks` store. It is the single owner of file
access; the on-disk format it produces is defined in
[TASK-STORAGE-SPEC.md](TASK-STORAGE-SPEC.md).

```go
import "github.com/hk9890/task-manager/sdk/tasks"
```

The package is its own Go module ([ARCHITECTURE-SPEC](ARCHITECTURE-SPEC.md) §4).

---

## 1. Opening a store

```go
func Resolve(opts ResolveOptions, sopts ...Option) (*Store, ResolveInfo, error) // the front-end entry point
func ResolveLink(l Link, sopts ...Option) (*Store, ResolveInfo, error) // open the central store a link names
func ParseLink(s string) (Link, error)                          // read a taskmgr:// link
func QueryLink(store string, f Filter) Link                     // the query link of a Filter
func Open(start string, opts ...Option) (*Store, error)          // low-level: local walk-up only
func Init(root, prefix string, opts ...Option) (*Store, error)   // create a local store
func InitCentral(projectPath, name, prefix string, opts ...Option) (*Store, error) // create + register
func MoveToCentral(projectPath, name string, opts ...Option) (*Store, error) // promote a local store
func RenameCentral(oldName, newName string) (string, error)      // rename folder + entry
func RelinkCentral(projectPath, name string) (string, error)     // re-point an entry at a moved project
func Stores() ([]StoreEntry, error)                              // enumerate the central registry
func InitPublish(remote string, opts ...Option) (PublishInfo, error) // make <central_root>/stores a work tree publishing to remote
func Publish(opts ...Option) (PublishResult, error)               // commit the central stores and push machine/<id>
func PublishStatus() (PublishState, error)                        // read the sync state; runs no sync and no git
func CheckPublish(opts ...Option) (PublishCheck, error)           // between commands: whether to start a publish, whether to warn
func DerivePrefix(path string) string                            // project path → default ID prefix

type Option func(*Store)
func WithLogger(l *slog.Logger) Option   // structured observability sink (MONITORING.md)
func WithLockTimeout(d time.Duration) Option // bound a write's wait for the write lock (§7)
func WithClock(now func() time.Time) Option  // stamps issue and comment times; nil leaves the clock unchanged
```

The link types (CLI-SPEC "Links"):

```go
const LinkScheme = "taskmgr://"
type LinkKind string
const LinkIssue LinkKind = "issue"
const LinkQuery LinkKind = "query"
type Link struct {
    Store         string    // the registry name of a central store
    Kind          LinkKind  // LinkIssue or LinkQuery
    ID            string    // the issue ID of a LinkIssue link
    Expr          string    // LinkQuery: q, as the Filter field of the same name
    IncludeClosed bool      // LinkQuery: all
    Sort          SortField // LinkQuery: sort
    Reverse       bool      // LinkQuery: reverse
    Limit         int       // LinkQuery: limit; 0 = no limit
}
func (l Link) String() string           // the one written form of the link
func (l Link) Filter() (Filter, error)  // the Filter a query link runs; ErrInvalidLink for another kind
```

Package-level constants naming the on-disk layout (TASK-STORAGE-SPEC §2), so a
consumer can locate a store's files without hard-coding the names:

```go
const DataDirName    = ".tasks"      // the data directory under a project root
const ConfigFileName = "config.yaml" // the store config inside it
const FileExt        = ".md"         // the per-issue file extension
```

- **`Resolve`** is the single function a front end calls to get "the store for here".
  It runs the full resolution algorithm of [CONFIG-SPEC.md](CONFIG-SPEC.md) §4 —
  explicit override → local walk-up → central-registry fallback — reading the global
  config, the registry, and the environment through the engine's seams (using built-in
  config defaults when none is on disk; `Resolve` is a read and never writes), and
  returns the opened store plus a `ResolveInfo` saying how it was chosen. Returns
  `ErrNoStore` when nothing matches, and `ErrStoreNotRegistered` when an explicit
  `StoreName` has no entry. This makes every front end resolve identically.
- **`Open`** is the low-level local discovery used as step 2 of `Resolve`: it walks
  up from `start` (or the current working directory if `start == ""`) for a `.tasks/`
  and loads its config. It consults **no** central registry or global config. Returns
  `ErrNoStore` if none is found. Consumers that want central fallback call `Resolve`.
- **`ParseLink`** reads a link in the grammar of CLI-SPEC "Links": the scheme in any
  case, one trailing `/` dropped, a valid store name, and either the `issue` kind with a
  valid issue ID or the `query` kind with its parameters. Anything else — an unknown kind
  included, so a kind added later is refused rather than misread — returns an error
  wrapping `ErrInvalidLink`; a `q` that does not parse also wraps its `*ParseError`. An
  unknown query parameter is ignored, because only `q` selects
  ([decision 0015](../decisions/0015-a-query-link-selects-only-through-its-expression.md)).
  It is pure: a link handler parses with it and so reads the grammar the CLI reads.
- **`Link.Filter`** returns the `Filter` a query link runs: its fields, with no offset.
  A handler runs it with `List` or `ListPage`. Switch on
  `Kind` first: for an issue link `Filter` returns an error wrapping `ErrInvalidLink`,
  never the zero `Filter`, which would select every open issue.
- **`QueryLink`** is the query link of `store` that selects and orders what a `Filter`
  does, for a viewer that offers its current list as a link. `Offset` is not carried.
  Its `String` is the one written form: parameters in key order, each at its default
  left out.
- **`ResolveLink`** opens the central store `l.Store` names, by registry name and from
  no working directory: the exact name, else the one entry whose name differs only in
  case (CONFIG-SPEC §4, step 1). Returns `ErrStoreNotRegistered` when no entry matches.
  The caller then reads `l.ID`, or runs `l.Filter()`, on the store it returns.
- **`Init`** creates a new **local** project store under `root` with the given ID
  `prefix` and returns it open. Fails if a store already exists (`ErrStoreExists`) or
  the prefix is invalid.
- **`InitCentral`** creates a **central** store at `<central_root>/stores/<name>` (an
  ordinary store) **and** writes its registry entry `{path: projectPath, store: name}`
  in one operation (CONFIG-SPEC §5). `name` must match the store-name grammar
  (CONFIG-SPEC §3). Fails if the subfolder or a registry entry for that path already
  exists, and if `projectPath` is not a directory. A path that is registered is reported before a name that is taken, and is not
  `ErrStoreExists`: another name does not help a project that has a store.
- **`MoveToCentral`** promotes an existing local store: it registers `name` for
  `projectPath` and moves `<projectPath>/.tasks` to `<central_root>/stores/<name>`,
  returning the store open at its new location (CONFIG-SPEC §5). The store's
  `config.yaml` moves verbatim, so the prefix and hooks survive. Returns `ErrNoStore`
  when there is no local store to promote, and `ErrStoreExists` when the name or the
  subfolder is taken. The registry entry is written **before** the files move, so an
  interrupted promote on one filesystem leaves the local store working; between two,
  resolution can fail until the store is moved back (CONFIG-SPEC §5). The entry is **rolled back** when the
  move returns an error, so the call can be retried (CONFIG-SPEC §5). A `.tasks` that is
  a symbolic link, a store that does not open and a project below another local store are
  refused before anything is written.
- **`RenameCentral`** renames the central store `oldName` to `newName` — the subfolder
  under `stores/` and the registry entry both — and returns the new store directory.
  The folder moves first and is **moved back** if the registry write fails. Returns
  `ErrStoreNotRegistered` for an unknown `oldName`, `ErrNoStore` when its subfolder is
  missing, and `ErrStoreExists` when `newName` is taken.
- **`RelinkCentral`** re-points the registry entry `name` at `projectPath`, for a
  project that moved on disk, and returns the canonical path recorded. It touches no
  files. `projectPath` must be **absolute** — a relative path is resolved against the
  central root, not the caller's working directory. Returns `ErrStoreNotRegistered` for
  an unknown name, `ErrNoStore` when the store subfolder is missing (it will not write
  an entry resolution would skip), and an error when `projectPath` does not exist
  (canonicalization falls back to the lexical form, so an unchecked typo would silently
  point a live entry at nothing).
- **`Stores`** reads the central registry and returns its entries (it does **not**
  resolve against a working directory — `where` uses `Resolve`; `store list` uses this).
  It reads through the same seams as `Resolve` and never writes; a missing registry
  yields an empty slice, a corrupt one an error. It takes **no arguments**: the
  registry is global, so there is nothing a working directory or a store-name
  override could select.
- **`InitPublish`** and **`Publish`** publish the central stores to a git remote, the
  operation behind `taskmgr sync init` and `taskmgr sync`; **`PublishStatus`** reads
  what they left, and **`CheckPublish`** tells a front end when to start the next one
  ([§8](#8-publishing-the-central-stores)).

  ```go
  type PublishInfo struct {
      Machine    string // the machine ID
      Branch     string // machine/<Machine>
      Path       string // <central_root>/stores, the git work tree
      Remote     string // the URL of the remote RemoteName, without its user and password
      RemoteName string // the git remote's name, "origin"
  }

  type PublishResult struct {
      Machine    string
      Branch     string
      RemoteName string // the git remote's name, "origin"
      Committed  bool   // this run made a commit
      Commit     string // its full SHA; "" when Committed is false
      Pushed     bool   // this run pushed
  }

  type PublishState struct {
      SetUp        bool      // stores/ holds a .git and an init or a publish recorded its remote
      Machine      string    // the machine ID
      Branch       string    // machine/<Machine>
      Remote       string    // origin's URL as the last init or successful publish read it, without its user and password
      LastSync     time.Time // when the last successful publish of Branch ended, whole seconds; zero when none is recorded
      Commit       string    // HEAD after that publish; "" when the branch had no commit
      Running      bool      // a publish or an init holds the publish lock now
      RunningPID   int       // its process ID; 0 when the lock file does not name one
      RunningSince time.Time // when it took the lock; zero when the lock file does not name it
  }

  type PublishCheck struct {
      Start     bool          // a publish is due and this call recorded the attempt: the caller starts one now
      Stale     bool          // no successful publish is recorded, or the last one is older than WarnAfter
      LastSync  time.Time     // when the last successful publish ended; zero when none is recorded
      WarnAfter time.Duration // the sync_warn_after in force
  }
  ```

  `RemoteName` is in both so a front end that names the remote prints the engine's
  value rather than a copy of it.

  Both take the store's `Option` values and apply two of them: `WithLogger` (see
  `Option` below) and `WithClock`, which stamps the publish lock and times the run. The
  others configure a store, and neither call opens one. Without `WithClock` the clock is the wall clock at full resolution,
  not the store's whole-second one, because it measures durations.

  `InitPublish` resolves a relative local `remote` against the working directory, as
  `ResolveOptions.WorkDir` is resolved: git runs in the stores directory and would resolve
  it there instead. A URL with a scheme, or in scp form (`host:path`), is kept as given;
  an empty one is a `*ValidationError` on `remote`.
- **`DerivePrefix`** turns a project path into the default ID prefix by the rule of
  CONFIG-SPEC §5. `Init` and `InitCentral` apply it when `prefix` is empty. It is
  exported so a front end can *show* the default before creating anything, and so no
  front end has to re-implement it. That matters because the prefix is stamped into every
  ID the store ever allocates and cannot be changed retroactively — two callers
  deriving it differently is unrecoverable.
- **`Option`** values configure the store. `WithLogger` supplies the `log/slog`
  logger the store writes observability records to (hook timing, writes, IO errors,
  each publish run; see [MONITORING.md](../MONITORING.md)); without it the store is silent.
  Any `*slog.Logger` works, so the caller picks the format and sink; most records are
  debug, so a handler at `slog.LevelDebug` sees them all. The SDK does
  not read *logging* configuration — a front end maps `TASKMGR_LOG` to a level and
  injects the logger. (The SDK reads the environment — `HOME`, `TASKMGR_*`, the
  hostname — only through the `internal/env` seam, and a hook or git child gets its
  environment through the process seam, `internal/exec`
  ([ARCHITECTURE-SPEC](ARCHITECTURE-SPEC.md) §5), so it stays hermetically testable.)

  `WithLockTimeout` bounds how long each write waits for the store write lock (§7);
  without it, or with `d <= 0`, a write waits without a limit, so a later
  `WithLockTimeout(0)` clears an earlier bound. It bounds the writes of the returned
  `Store`, not the registry locks that `InitCentral` and `MoveToCentral` wait for. It
  is a store option, not a `context.Context` on each write: per-call variants would
  double the write API, and a front end that must not hang on a save needs a bound,
  not a cancel.

  `WithClock` supplies the store's clock, at construction and never afterwards. A
  setter after construction was rejected: it would write the clock unsynchronized on a
  type that is safe for concurrent use. Construction-time injection also reaches the
  stores a caller never builds directly: `Resolve` and `Open` pass their options down
  (CONFIG-SPEC §4), where a setter could only reach a store already handed back. A
  caller that must move time mid-run gives the closure its own state.

```go
type ResolveOptions struct {
    WorkDir   string // resolution origin; "" → process working directory
    StoreName string // explicit central store-name override (--store-name); via the registry
}

type ResolveInfo struct {
    Kind        ResolveKind // how the store was chosen
    StorePath   string      // the resolved store directory
    ProjectPath string      // the project the store tracks (the store's parent for a local store)
}

type ResolveKind int
const (
    ResolvedLocal        ResolveKind = iota // local .tasks found by walk-up
    ResolvedCentral                         // central registry match
    ResolvedOverrideName                    // explicit store-name
)
func (k ResolveKind) String() string

type StoreEntry struct {
    Path      string      // the project path the entry maps (canonicalized)
    Store     string      // the registry name == subfolder under <central_root>/stores
    StorePath string      // the resolved store directory, <central_root>/stores/<Store>
    Health    StoreHealth // whether that directory is a usable store
    Detail    string      // why the directory could not be read; empty otherwise
}

type StoreHealth int
const (
    StoreOK       StoreHealth = iota // a finished store
    StoreDangling                    // no subfolder at all — resolution skips the entry
    StoreBroken                      // a subfolder holding no config.yaml, or one that
                                     // could not be read — resolution reports it
)
func (h StoreHealth) String() string
```

`ResolveKind.String()` returns the stable tokens `local` / `central` /
`override_name`, which are the CLI's JSON contract (CLI-SPEC §6).

`StoreHealth` carries the three cases resolution already acts on (CONFIG-SPEC §3),
so a listing and a resolution can never disagree about an entry: a client that
enumerates the registry sees the dangling and broken entries **before** opening
them, rather than discovering them as an error per row. Classifying an entry costs at
most two `stat` calls: the directory and its `config.yaml`. `String()` returns the
stable tokens `ok` / `dangling` / `broken`, which are the CLI's JSON contract
(CLI-SPEC §6).

When `Stores` fails, and what one unreadable directory costs, is
[CONFIG-SPEC §3](CONFIG-SPEC.md#3-central-root--registry--mappingyaml). A store
directory whose `stat` fails for any reason other than "no such file or directory" is
`StoreBroken` with the failure in `Detail`. `Detail` is empty for every other entry, a
broken store that merely lacks its `config.yaml` included.

One further symbol is exported but **not part of the consumer API**, because its
argument type lives under `internal/` and no outside package can name it:

```go
func InitWithVFS(root, prefix string, fs vfs.FS, opts ...Option) (*Store, error)
```

`InitWithVFS` is the in-memory creation seam used by `internal/storetest` and the
engine's own tests. It routes through the same creation path as `Init`, so it
applies the identical `ErrStoreExists` guard, prefix validation and `Option`
values — a fixture must not be able to construct a store production could not.

`Store` is the single gateway to a project's files; every read and write goes
through it. It is safe for concurrent use within a process and across processes; the
write path serializes writers (§7).

```go
func (s *Store) Root() string     // project root (parent of the data dir)
func (s *Store) Dir() string      // absolute path to the data directory
func (s *Store) Name() string     // central-registry name, "" for a local store
func (s *Store) Prefix() string   // configured ID prefix

func (s *Store) Config() Config                              // a copy, the use: list included
func (s *Store) UpdateConfig(mutate func(*Config) error) error // read-modify-write under the lock
func (s *Store) SetConfig(cfg Config) error                  // replace the file wholesale

func (s *Store) Packages() ([]PackageInfo, error)   // every use: entry that gates this store
func (s *Store) HookChain() ([]HookInfo, error)     // the effective hook chain, in run order
func (s *Store) GuideTopics() ([]GuideTopic, error) // the guide fragments those packages contribute
func (s *Store) InspectPackage(ref PackageRef) PackageInfo // what one entry would resolve to, unwritten
```

`Name` reports the registry name the store was opened under — set by `Resolve` for
a central or `--store-name` match, and by `InitCentral` / `MoveToCentral` for the
store they create. It is empty for a local store, which has no registry entry to
take a name from. It is what identifies a store across projects; an issue ID does
not, because a prefix is derived from the project directory name, so two projects
whose directories share a name share a prefix (CONFIG-SPEC §5).

`Config` returns a copy, its `Use` slice included, so a caller editing the result cannot
reach the configuration the store is already running with.

`Packages` reports the per-user config's `use:` entries and then the store's, each with
the directory it resolves to and a status of `PackageOK`, `PackageMissing` or
`PackageBroken` — the vocabulary the registry uses for its own entries (CONFIG-SPEC §3).
It also reports a defect in a file's package *keys* rather than in one entry: a `use:`
value that is not a list, a repeated `use:` key, or the withdrawn `hooks:` block ([HOOK-SPEC](HOOK-SPEC.md)
§3.4). Such a row is named for the key and carries the file's path. It never fails on an
entry that will not load; reporting those is what it is for.

`HookChain` is the same two lists resolved into the hooks they contribute, in the order
they run ([HOOK-SPEC](HOOK-SPEC.md) §3.5). It does not fail on a package that will not
load either: it returns the hooks that did. This is the same rule as `Packages` and
`GuideTopics`, so one broken entry never hides the gates still running. What is
wrong with an entry is `Packages`' to report, and it reports all of them rather than the
first.

`InspectPackage` answers what one `use:` entry *would* resolve to, writing nothing, so a
command can refuse a package that could never run at the point it was named rather than at
the next unrelated mutation. It resolves the entry against the two lists that already
apply, so a name or a directory a configured entry has already claimed is reported
`Shadowed` here and not discovered later.

`GuideTopics` is the same two lists resolved into the guide fragments they contribute
([HOOK-SPEC](HOOK-SPEC.md) §3.7), each with its text already read. A fragment with
`Overview` set came from the manifest's `overview:` key: it belongs in the guide's
overview rather than waiting to be asked for, and is held to the tighter
`MaxGuideOverviewBytes`. `Into` is carried **verbatim and unresolved**: which topics
exist is the front end's knowledge, not the engine's, so the caller printing the
guide matches it against its own and reports one that names nothing. It fails on neither
a package that will not load nor a fragment that cannot be read — an unreadable
fragment is reported in its own `Detail` — because a caller asking for the guide is
asking what it can learn, and answering nothing because one document is missing
teaches it less than the fragments that did load. A broken package is `Packages`' to
report.

`UpdateConfig` is how a caller changes one key. The read, the mutation and the write
all happen inside one hold of the store lock, so two processes editing different keys
keep both edits; `mutate` receives the configuration as it is on disk, not the snapshot
the `Store` was opened with. `SetConfig` replaces the file wholesale and is therefore
last-writer-wins: `cfg` was built from a read that happened outside the lock.

Both reject a `Prefix` that is empty or differs from the store's — the prefix is part of
every filename and every stored reference, so it is immutable — and both check a `use:`
entry the write **introduces**: one that could never resolve would fail every later
mutation ([HOOK-SPEC](HOOK-SPEC.md) §3.4), so it is refused at the call that caused it.
A `hook_timeout` the write changes must parse. Neither re-checks a `use:` entry or a
`hook_timeout` already on disk, which is what leaves a bad value removable. A
config file declares hooks only through `use:` entries
([decision 0011](../decisions/0011-a-configuration-takes-hooks-only-from-packages.md)).
On success the store's compiled hook set is invalidated, so a long-lived handle runs
the hooks it just wrote rather than the ones it opened with.

---

## 2. Core types

### `Issue`

The complete in-memory model of one task file.

```go
type Issue struct {
    ID       string
    Title    string
    Status   Status
    Type     Type
    Priority int
    Assignee string
    Creator  string   // who filed the issue; set at creation, never edited
    Agent    string   // coding agent that filed it on Creator's behalf, "" for a person
    Session  string   // that agent's session id; opaque, local to the machine that made it
    Labels   []string

    Parent    string   // grouping/epic issue ID
    BlockedBy []string // IDs that must close before this is ready
    Related   []string // non-blocking references

    Created     time.Time
    Updated     time.Time
    Closed      time.Time // zero value == not closed
    CloseReason string

    Description string   // the markdown body, stored verbatim after the frontmatter
}

func (i *Issue) IsClosed() bool
```

Only the outgoing edges (`Parent`, `BlockedBy`, `Related`) are stored. Inverse
edges are derived (see `Detail`;
[decision 0006](../decisions/0006-only-one-direction-of-a-relationship-is-stored.md)). `Description` is the issue's markdown body
(everything after the frontmatter); it round-trips through `Marshal` / `Unmarshal`
and is the text the `text` query field searches (QUERY-SPEC.md §2). Comments are
**not** carried on `Issue`; they live in the sidecar and are loaded on demand
(§4, `Detail` / `Comments`).

**`Description` is not populated by every read.** A body over `MaxInlineBody`
lives in a content sidecar (TASK-STORAGE-SPEC §4.6), and `Description` is empty for
such an issue on the bulk read paths ([§4 Body resolution](#body-resolution)). Where
the body is stored is otherwise not exposed on `Issue`: the flag is an internal
storage detail, so a caller can never construct an `Issue` whose flag disagrees with
its `Description`.

### `Actor`

Who a write is attributed to, and what made it on their behalf.

```go
type Actor struct {
    Name    string // the person; the CLI defaults it to $USER
    Agent   string // coding-agent slug, "" when a person acted directly
    Session string // that agent's session id, "" when it publishes none
}
```

The SDK **never fills these in from its own environment**. Recognising a harness is
the front end's job ([CLI-SPEC.md](CLI-SPEC.md) §1.1), so a long-running embedder
records the provenance it was handed rather than the environment it started in, and
an import records the provenance of the system it is importing from.

### `Comment`

```go
type Comment struct {
    ID       string    // opaque random token, ^[0-9a-z]{8}$ (self-assigned on append)
    Author   string
    Agent    string    // provenance of THIS document (TASK-STORAGE-SPEC §4.4 rule 8)
    Session  string
    Created  time.Time
    Replaces string    // "", or the id of a comment this one supersedes
    Deleted  bool      // true → tombstone retracting Replaces (Body is empty)
    Body     string
}
```

### `Ref` and `Detail`

```go
type Ref struct { ID, Title string; Type Type; Status Status; Priority int }

type Detail struct {
    Issue
    ParentRef     *Ref   // resolved parent   (vs the embedded Issue.Parent ID)
    BlockedByRefs []Ref  // resolved blockers (vs the embedded Issue.BlockedBy IDs)
    RelatedRefs   []Ref  // symmetric related: forward (Issue.Related) ∪ inverse, deduped
    Blocks        []Ref  // derived: issues blocked by this one
    Children      []Ref  // derived: issues whose parent is this one
    Comments      []Comment
    BodyExternal  bool   // the body came from the content sidecar, not the .md
}
```

`Detail` always carries a fully resolved `Description`. `BodyExternal` only says
where the bytes were stored (TASK-STORAGE-SPEC §4.6) — it is the one public place
that reports this, and is informational: a viewer can use it to say where the
content lives, or to warn before rendering a very large body. It reports the
stored layout regardless of the issue's status: a closed issue reaches `Detail`
by a different path than a hot one, and both must answer the same.

### Enums and bounds

```go
type Status string
const ( StatusOpen; StatusInProgress; StatusBlocked; StatusDeferred; StatusClosed )
var Statuses []Status
func (s Status) Valid() bool
func (s Status) IsClosed() bool

type Type string
const ( TypeTask; TypeBug; TypeFeature; TypeEpic; TypeChore; TypeDoc )
var Types []Type
func (t Type) Valid() bool
func (t Type) IsWork() bool   // false only for TypeDoc

const ( PriorityMin = 0; PriorityMax = 4; PriorityDefault = 2 )

// Body storage bounds (TASK-STORAGE-SPEC §4.6).
const (
    MaxInlineBody  = 65536 // above this, an issue body moves to the content sidecar
    MaxCommentBody = 65536 // hard cap: comments are rejected above this, never overflowed
)
```

`TypeDoc` is an ordinary issue type in every respect except that `IsWork` reports
false, which is what keeps documents out of `Ready` and `Blocked` (§4).

### `Config`

```go
type Config struct {
    Prefix      string       `yaml:"prefix"`                 // prepended to allocated issue IDs
    HookTimeout string       `yaml:"hook_timeout,omitempty"` // per-hook wall-clock limit ("2s"); "" = the global hook_timeout, else 2s; "0" = disabled
    Use         []PackageRef `yaml:"use,omitempty"`          // the hook packages this store uses
}

// Hook is one entry of a package manifest, never of a config file.
type Hook struct {
    ID    string   `yaml:"id,omitempty"`   // required; effective id is "pkg:<package>:<id>"
    Event string   `yaml:"event"`          // the lifecycle event that fires it
    When  string   `yaml:"when,omitempty"` // optional QUERY-SPEC filter over the new issue
    Run   []string `yaml:"run"`            // argv, executed directly (no shell); required
}

// PackageInfo is one use: entry and what it resolves to on this machine — or one
// defect of the file's own package keys, named for the key (HOOK-SPEC §3.4).
type PackageInfo struct {
    Name, Path, Scope string // the package, its directory, and "global" | "store"
    Status, Detail    string // one of the three constants below, and why when it is not ok
    Hooks             int    // how many hooks it contributes
    Guide             int    // how many guide fragments it contributes
    Shadowed          bool   // an earlier entry already claimed this name or directory
}

const PackageOK = "ok"           // the directory is there and its manifest loads
const PackageMissing = "missing" // nothing at the resolved path
const PackageBroken = "broken"   // there, but not a finished package

// HookInfo is one hook of the effective chain.
type HookInfo struct {
    ID, Event, When  string   // ID is the effective "pkg:<package>:<hook>"
    Run              []string // argv, with argv[0] already resolved inside the package
    Package, Scope   string   // which package supplied it, and which file named that package
}

// GuideEntry is one guide section declared in a package manifest (HOOK-SPEC §3.7).
type GuideEntry struct {
    ID   string `yaml:"id,omitempty"`   // effective topic is "pkg:<package>:<id>"; no ':' in it
    File string `yaml:"file"`           // a path inside the package directory
    Into string `yaml:"into,omitempty"` // a built-in topic it also prints inside; no ':' in it
    Summary string `yaml:"summary,omitempty"` // one line for the job list; at most MaxGuideSummaryBytes
}

// GuideTopic is one fragment with its text read.
type GuideTopic struct {
    ID, Package, Scope string // ID is "pkg:<package>:<id>"; Scope is "global" | "store"
    Overview           bool   // the manifest's overview: fragment, not a guide: entry
    Into               string // the topic it prints inside, verbatim and unresolved
    Summary            string // the entry's one-line summary:, empty when it declared none
    Path               string // the fragment file on this machine
    Text, Detail       string // the text, or why it could not be read — never both
    Truncated          bool   // cut to its cap, on a line boundary
}

const PackageManifestName = "taskmgr-package.yaml"
const MaxGuideFragmentBytes = 8 << 10 // a guide: section's cap (HOOK-SPEC §3.7)
const MaxGuideSummaryBytes = 96       // a guide: entry's summary: cap (HOOK-SPEC §3.7)
const MaxGuideOverviewBytes = 1 << 10 // an overview: fragment's cap — every caller gets it
const GuideOverviewID = "overview"    // the reserved id the overview: key declares
```

`HookTimeout` and `Use` are read lazily on the first write, not on read, so an unusable
package never breaks queries. Semantics: [HOOK-SPEC](HOOK-SPEC.md) §3, package format
§3.6.

### `GlobalConfig`

The per-user configuration ([CONFIG-SPEC](CONFIG-SPEC.md) §2) — one file for the
whole machine, not part of any store.

```go
type GlobalConfig struct {
    Version     int    `yaml:"version"`
    CentralRoot string `yaml:"central_root,omitempty"` // registry + central stores; "" = the taskmgr home
    HookTimeout string `yaml:"hook_timeout,omitempty"` // fallback limit for a store that sets none
    Use         []PackageRef `yaml:"use,omitempty"`    // hook packages applied to every store on this machine
    MachineID   string `yaml:"machine_id,omitempty"`   // this machine's name to Publish; "" = derived from the hostname
    SyncInterval  string `yaml:"sync_interval,omitempty"`   // CheckPublish's interval; "" = 2h, "0" = never
    SyncWarnAfter string `yaml:"sync_warn_after,omitempty"` // CheckPublish's stale limit; "" = 24h, "0" = never
}

// PackageRef is one entry of a use: list. Exactly one field is set.
type PackageRef struct {
    Name string `yaml:"name,omitempty"` // <taskmgr home>/packages/<repo>/<name>, in whichever repo provides it
    Path string `yaml:"path,omitempty"` // relative to, and inside, the directory holding the config file
}

func LoadGlobalConfig() (GlobalConfig, error)  // built-in defaults when the file is absent
func UpdateGlobalConfig(mutate func(*GlobalConfig) error) error // read-modify-write under the home lock
func SaveGlobalConfig(cfg GlobalConfig) error  // replace the file wholesale
func GlobalConfigPath() (string, error)        // absolute path, whether or not it exists
func GlobalPackages() ([]PackageInfo, error)   // the per-user use: list and what it resolves to
func GlobalPackageUses() ([]PackageUse, error) // its entries that resolve, each with its directory; nothing loaded
func GlobalGuideTopics() ([]GuideTopic, error) // the guide fragments its packages contribute
func InspectGlobalPackage(ref PackageRef) (PackageInfo, error) // InspectPackage for this file

// PackageUse is one use: entry that resolves, with the directory it resolves to.
type PackageUse struct {
    Ref PackageRef // the entry as the config spells it
    Dir string     // the directory it resolves to
}

// PackageRepo is one installed package repository under <taskmgr home>/packages:
// the directory a name: entry is resolved against, and the packages it provides.
type PackageRepo struct {
    Name     string   // directory name under <home>/packages
    Path     string   // that directory
    Packages []string // the packages it provides, sorted
    Detail   string   // why it provides none
}

func PackageRepos() ([]PackageRepo, error)      // what is installed, sorted by name
func PackageReposDir() (string, error)          // <taskmgr home>/packages
func PackageRepoDir(name string) (string, error) // one repository's directory, installed or not
func RemovePackageRepo(name string) (string, error) // delete one; returns the directory removed
```

The packages named here contribute hooks **before** a store's own on every mutation, and
every hook's effective id is `pkg:<package>:<hook>` ([HOOK-SPEC](HOOK-SPEC.md) §3.5), so
the package that supplied a gate is readable from the id alone. Guide fragments follow
the same order and the same id shape, so a package's prose and its gates are read the
same way round.

`GlobalGuideTopics` needs no store, so it answers in a directory where nothing
resolves. That is the case the guide has to serve: an agent runs it before it knows
whether it is standing in a project at all. `InspectGlobalPackage` is `Store.InspectPackage`
for this file and needs no store either; it resolves a candidate entry against this
file's own list, which is the only one that runs earlier (HOOK-SPEC §3.5 rule 1).

`GlobalPackageUses` returns its rows in list order.
It exists beside `GlobalPackages` because a caller matching directories
cannot use that call's `Path`: for an entry that does not resolve it is the `path:` text
as written, which counts as a directory in use wherever the text spells one. It also
spares the manifest reads `GlobalPackages` makes to report a status. A `path:` entry
resolves lexically, so its directory is returned whether or not anything is there. The
row carries the entry because a caller that tells the user how to remove it needs the
config's own spelling: `package rm <name>` for a `name:` entry, `package rm --path <path>`
for a `path:` one.

The four repository functions are the SDK's whole share of installing a package: they
read the directory and remove one, and know nothing of URLs, revisions or networks.
Cloning is the CLI's (`taskmgr package repo add`, [CLI-SPEC](CLI-SPEC.md) §2.4), so an SDK
consumer reaches git only by calling `InitPublish` or `Publish`, and never on the hook path.
`RemovePackageRepo` takes a name rather than a path, so nothing outside
`<taskmgr home>/packages` is reachable through it.

`UpdateGlobalConfig` and `SaveGlobalConfig` are the store pair's counterparts, over the
home's own lock: the first is a read-modify-write inside it, the second replaces the file
from a snapshot read outside it. Both check a `use:` entry the write introduces — one
that could never resolve would fail mutations in every store on the machine, so it is
refused at the call that caused it — and neither re-checks one already on disk, which is
what leaves a bad entry removable.

Both also refuse a `machine_id` the write introduces that fails the machine-ID grammar
(CONFIG-SPEC §2), with a `*ValidationError` on `machine_id`. A value already on disk is
not re-checked by a write, for the same reason as a `use:` entry; `InitPublish` and `Publish` refuse it
where it is read. A `sync_interval` or `sync_warn_after` the write introduces that is not a
Go duration of zero or more is refused the same way, with a `*ValidationError` on its key;
`CheckPublish` refuses a hand-edited one where it reads it.

---

## 3. Inputs

```go
type CreateInput struct {
    ID          string    // optional explicit ID (import/migration); empty → store allocates
    Title       string
    Description string
    Type        Type
    Priority    *int      // nil → PriorityDefault
    Assignee    string
    Creator     string    // who filed the issue (caller-resolved identity); recorded once
    Agent       string    // coding agent filing on Creator's behalf; recorded once
    Session     string    // that agent's session id; recorded once
    Labels      []string
    Parent      string
    BlockedBy   []string
    Related     []string
}

type UpdateInput struct {
    Title        *string   // nil pointer → field unchanged
    Description  *string
    Status       *Status
    Type         *Type
    Priority     *int
    Assignee     *string
    Parent       *string
    SetLabels    []string  // replace the whole set
    AddLabels    []string
    RemoveLabels []string
    ClearLabels  bool      // start from no labels; Set, Add and Remove then apply
}

type ImportInput struct {
    ID          string    // optional explicit ID; empty → store allocates
    Title       string
    Description string
    Type        Type
    Priority    *int
    Status      Status    // final status (incl. closed); empty → StatusOpen
    Assignee    string
    Creator     string
    Agent       string
    Session     string
    Labels      []string
    Parent      string    // edges: taskmgr IDs that must already exist
    BlockedBy   []string
    Related     []string
    Created     time.Time // zero → now()
    Updated     time.Time // zero → Created
    Closed      time.Time // required when Status == closed; zero → Updated
    CloseReason string
    RunHooks    bool      // run lifecycle hooks on this import; default false (bulk import omits hooks)
    Comments    []ImportComment
}

type ImportComment struct {
    Author  string
    Agent   string
    Session string
    Created time.Time // zero → the issue's Created
    Body    string
}
```

`Creator`, `Agent` and `Session` are absent from `UpdateInput`: they are provenance —
set once at creation and never edited afterward. The SDK applies no identity default:
an empty `CreateInput.Creator` is stored as empty. A front end that wants one fills
`Creator` itself (the CLI's default: [CLI-SPEC.md](CLI-SPEC.md) §4). `Agent` and
`Session` have no default at any layer: an empty pair is the ordinary case (a person
acting directly), so there is nothing to fall back to.

### Filtering

```go
type Filter struct {
    Expr          string    // filter expression (QUERY-SPEC.md); closed-scope auto-detected
    IncludeClosed bool      // scope: include closed issues (reads closed/ partition)
    Sort          SortField // presentation order
    Reverse       bool
    Offset        int       // matches to skip after sort/reverse, before Limit (0 = none)
    Limit         int       // 0 = no limit
}

type SortField string
const (
    SortWork     SortField = "" // priority then created (default)
    SortID; SortPriority; SortCreated; SortUpdated; SortClosed
)
func ParseSortField(name string) (SortField, error) // by the --sort name: "work" or "" is SortWork
// Every sort is total — it ends with an `id` tie-break — so the order is
// deterministic for a given store state. This is what makes Offset/Limit paging
// stable across windows (see ListPage, §4).
```

All filtering (by status, type, priority, assignee, creator, label, text, ready/blocked, dates)
is expressed via the `Expr` field using the filter-expression language
(see [QUERY-SPEC.md](QUERY-SPEC.md)). The empty expression is the always-true predicate.

`Offset` and `Limit` are presentation paging applied after sort/reverse: skip
`Offset` matches, then return at most `Limit` (0 = all remaining). Negative values
are clamped to 0. To page a large result set (e.g. virtual scrolling) use
`ListPage` (§4), which returns the window together with the total match
count from a single snapshot.

**Scope semantics (TASK-STORAGE-SPEC §5, QUERY-SPEC.md §5):**
- By default (`IncludeClosed:false`, no closed-referencing `Expr`)
  only the hot (active) set is scanned. The `closed/` partition is never opened.
- `IncludeClosed:true`: reads both hot and cold partitions.
- `Expr` satisfies the cold-scope predicate (QUERY-SPEC.md §5): the cold partition is
  auto-included; `IncludeClosed` need not be set explicitly.
- Callers must never rely on the cold partition being scanned silently — they must
  explicitly opt in.

### Structured criteria

`Criteria` is a typed, composable description of a selection. It **compiles** to a
canonical filter expression (QUERY-SPEC.md) that is fed to the existing engine — it
is a convenience for structured callers, **not** a second selection engine.

```go
type Criteria struct {
    Text        string   // matched against id+title+description (per TextMatch)
    TextMatch   TextMatch
    Statuses    []Status // OR within the group
    Types       []Type   // OR within the group
    Labels      []string // combined per LabelMatch
    LabelMatch  LabelMatch
    Assignee    string   // assignee == "..."
    Creator     string   // creator == "..."
    Agent       string   // agent == "..."
    Session     string   // session == "..."
    Parent      *string  // parent == "id"; a non-nil "" means "no parent"
    Work        WorkState
    PriorityMin *int     // priority >= n
    PriorityMax *int     // priority <= n
    CreatedFrom, CreatedTo *time.Time
    UpdatedFrom, UpdatedTo *time.Time
    ClosedFrom,  ClosedTo  *time.Time
}

type LabelMatch int
const (
    LabelMatchAll LabelMatch = iota // every listed label present (default)
    LabelMatchAny                   // at least one listed label present
)

type TextMatch int
const (
    TextPhrase   TextMatch = iota // Text is one contiguous substring (default)
    TextAllWords                  // each whitespace-separated word AND-ed (order-independent)
)

type WorkState int
const (
    WorkAny WorkState = iota // no ready/blocked constraint
    WorkReady                // -> bare `ready`
    WorkBlocked              // -> bare `blocked`
)

// Build compiles the criteria to a canonical filter expression. It is the single
// owner of value quoting/escaping and precedence. Pure; no filesystem access. The
// zero value compiles to "" (the always-true predicate). For well-formed input the
// result always parses (it never yields a *ParseError); invalid input — an unknown
// Status or Type, or a negative priority bound — is reported as a *ValidationError
// (§6), naming the offending field.
func (c Criteria) Build() (string, error)

// QuoteQueryValue returns s as a string literal of the expression language
// (QUERY-SPEC.md §3). Build quotes with it; a caller that writes an expression
// by hand uses it for every value it did not type itself.
func QuoteQueryValue(s string) string

// QueryFields returns the comparison fields of the expression language
// (QUERY-SPEC.md §2), sorted. A front end that names fields of its own checks
// its list against this one.
func QueryFields() []string
```

Compilation: every non-empty group is AND-ed at the top level, and each multi-value
group is wrapped in parentheses to protect precedence under the surrounding `&&`.
All user-supplied string, enum, and date values are emitted **quoted** (with
`"`→`\"` and `\`→`\\` escaping per QUERY-SPEC.md §3); the numeric `priority` is
emitted bare.
`Agent` and `Session` are plain equality clauses, and an empty one adds none — so
`Criteria` cannot express "filed by no agent". That selection is `agent == ""` passed
to `List` directly, the same escape a `Parent` of `nil` versus a non-nil `""` avoids
needing here: `Parent` is a pointer because "no parent" is a common selection, and
"no agent" is not.
`LabelMatch` defaults to `LabelMatchAll` (the issue must carry every listed label).
`TextMatch` defaults to `TextPhrase`: `Text` compiles to a single `text ~ "..."`.
Under `TextAllWords` the `Text` value is split on whitespace and each word emits its
own `text ~ "word"` clause AND-ed together (order-independent); empty or
whitespace-only `Text` adds no clause.
Date bounds are **half-open on the instant**: `*From` emits `field >= From`
(inclusive), `*To` emits `field < To` (exclusive); to cover a whole day `D` pass `To`
as the start of the next day. `PriorityMin` / `PriorityMax` are emitted bare as
`priority >= n` / `priority <= n`. A `priority` literal is a **non-negative** integer
(QUERY-SPEC.md §3, grammar `number = digit {digit}`); a bound *above* the storable
range (`>= 5`) is emitted as-is and harmless — it matches all or none rather than
erroring. A **negative** bound is rejected with a `*ValidationError` naming the field:
the grammar cannot express it, and clamping it to `0` would silently change its
meaning (`priority <= -1` selects nothing, but `priority <= 0` selects the criticals).
Rejecting rather than clamping keeps `Build` total over the storable range and free of
`*ParseError`s.

### Free-text search

```go
func SearchExpr(query string) string
```

`SearchExpr` is the single shared entry point for user-facing text search. It turns
a free-text query into the canonical filter expression using the AND-of-words
semantic (`Criteria{Text: query, TextMatch: TextAllWords}.Build`): the query is split
on whitespace and every word must appear in the issue's id/title/description
(order-independent). Matching is per-word **substring** (inherited from `~`), so
`cat dog` also matches "category dogma" — not whole-word/token matching. An empty or
whitespace-only query yields `""` (the always-true predicate). The result is always a
valid expression usable as `Filter.Expr`, so the CLI `search`
command and any UI share one definition of search. `SearchExpr` is **total** — it
never returns an error (a search box must not reject input), which is why it returns a
bare `string` rather than mirroring `Build`'s `(string, error)`. To combine search
with structured facets, build a `Criteria` with `TextAllWords` and call `Build` rather
than concatenating expression strings. A front end that joins facets to a raw expression
its user typed may write them as strings, since no `Criteria` holds a raw expression: it
quotes each value but a `priority`, which stays bare, with `QuoteQueryValue`, and puts the
raw expression and each `||` group in parentheses, as the `taskmgr` field flags do
([CLI-SPEC](CLI-SPEC.md) §3.1).

---

## 4. Store methods

### Read (lock-free)

```go
func (s *Store) Get(id string) (*Issue, error)        // one issue (falls through to closed/)
func (s *Store) All() ([]*Issue, error)               // hot (active) set only, sorted by ID
func (s *Store) List(f Filter) ([]*Issue, error)      // select by expression + scope/sort/offset/limit
func (s *Store) ListPage(f Filter) (Page, error)      // List window + total match count (paging)
func (s *Store) Ready() ([]*Issue, error)             // open work, no open blockers (never docs)
func (s *Store) Blocked() ([]BlockedIssue, error)     // non-closed work with an open blocker (never docs)
func (s *Store) Graph() ([]GraphNode, error)          // every hot issue with its ready/blocked marks, work order
func (s *Store) Detail(id string) (*Detail, error)    // issue + resolved + derived edges + comments
func (s *Store) Details(ids ...string) ([]*Detail, error) // Detail per ID, in order, over one read of the hot set
func (s *Store) Labels() ([]string, error)            // distinct labels, sorted
func (s *Store) Comments(id string) ([]Comment, error)// the issue's comment log
func (s *Store) ResolveBody(iss *Issue) error         // fill in an overflowed body; no-op otherwise
```

#### Body resolution

Reads split into two classes:

| Method | `Description` for an overflowed issue |
|---|---|
| `Get`, `Detail`, `Details` | **resolved** — the full body, read from the content sidecar |
| `All`, `List`, `ListPage`, `Ready`, `Blocked`, `Graph` | **empty** |

A bulk path never reads a content sidecar, so listing a thousand issues can never
materialize gigabytes no matter what they contain. `ResolveBody` is how a caller
fills in one of them; it is safe on any issue and a no-op when the body is
already inline. An issue that `Get` or `Detail` returns, or that `ResolveBody` has
filled, is safe to hand to `Marshal`.

The one exception to "bulk paths do not read sidecars" is invisible from the
outside: an expression that uses the `text` field is evaluated against a resolved
copy, because `text` spans the body (QUERY-SPEC.md §2). The issues *returned* are
still unresolved, so the table above holds unconditionally.

```go
type BlockedIssue struct {
    Issue     *Issue
    BlockedBy []Ref
}

// GraphNode is an issue of the hot set with its place in the dependency graph.
// BlockedBy holds the open blockers of a blocked issue.
type GraphNode struct {
    Issue     *Issue
    Ready     bool
    Blocked   bool
    BlockedBy []Ref
}
```

`Ready` and `Blocked` are each a selection of `Graph`. A caller that needs both
marks calls `Graph`: two separate reads can disagree when a write lands between
them. `Details` fails as a whole on the first ID that fails, so a caller never
holds a partial answer.

```go
// Page is a windowed List result plus the total number of matches in scope
// (before Offset/Limit) — the value a viewer needs to size a scrollbar.
type Page struct {
    Issues []*Issue // the window: matches[Offset : Offset+Limit] (matches[Offset:] when Limit == 0)
    Total  int      // total matches in scope, before Offset/Limit
}
```

- **`All`** returns only the hot (active) set — it never descends into `closed/` or
  `comments/`. It is the cheapest scan: O(open issues), regardless of how many
  closed issues exist. Use `List(Filter{IncludeClosed:true})` to read history.
- **`List`** parses and evaluates the **filter-expression language**;
  the engine is its sole implementation (the CLI just forwards a string). The
  grammar, fields, operators, and error semantics are defined in
  [QUERY-SPEC.md](QUERY-SPEC.md); a malformed expression returns a `*ParseError`
  (§6), not a match. Its scope is the Filter scope semantics of [§3](#filtering).
- **`ListPage`** runs the same selection/sort/paging as `List` and additionally
  returns `Total` — the count of all matches in scope **before** `Offset`/`Limit`
  are applied. The window and the total come from one directory snapshot, so a
  paging viewer never races a separate count against the page. Every sort has an `id`
  tie-break, so ordering is **deterministic for a given store state**; but each call
  is its own snapshot, so paging is not isolated across calls — a store mutated
  between page fetches can skip or repeat an item at a window boundary.
- A structured caller reaches the same place through `Criteria.Build`:
  `List(Filter{Expr: c.Build(), …})`. Cold scope is derived from the built expression
  (QUERY-SPEC.md §5); `Filter.IncludeClosed` is the explicit override.
  If `Criteria.Build` fails (the `*ValidationError` cases above — unknown `Status`
  / `Type`, or a negative priority bound), that error is returned and no scan runs.
  There is no second entry point with its own options type: one that restates
  `Filter`'s fields silently ignores a field left out of it.
- **`Ready`** / **`Blocked`** / **`Labels`** are always hot-only. They are O(open)
  and never read `closed/`.
- **`Ready`** / **`Blocked`** additionally exclude `TypeDoc`: a document is not
  work (TASK-STORAGE-SPEC §9). The bare `ready` / `blocked` query predicates apply
  the same exclusion, so the two surfaces cannot disagree.
- **`Detail`** resolves `ParentRef`, `BlockedByRefs`, `RelatedRefs`, computes `Blocks` and
  `Children` by scanning, loads `Comments` from the sidecar, and resolves an
  overflowed body (reporting its origin in `BodyExternal`).
- **`Comments`** / **`Detail.Comments`** return the **resolved effective log**: each
  `replaces`-chain collapsed to its newest document, tombstoned comments omitted
  (storage spec §4.4). The on-disk stream keeps full history; the API returns the
  current view.

### Write (validated, under the lock)

```go
func (s *Store) Create(in CreateInput) (*MutationResult, error)
func (s *Store) CreateBatch(entries []BatchEntry) ([]*MutationResult, error) // a set with local refs, all or nothing
func (s *Store) Import(in ImportInput) (*MutationResult, error)   // direct write of a complete end-state
func (s *Store) Update(id string, in UpdateInput) (*MutationResult, error)
func (s *Store) Close(id, reason string) (*MutationResult, error)   // idempotent; moves to closed/
func (s *Store) Reopen(id string) (*MutationResult, error)          // moves back to active
func (s *Store) AddComment(id string, by Actor, body string) (*Comment, error)         // returns the new comment (with its id)
func (s *Store) EditComment(id, commentID string, by Actor, body string) (*Comment, error) // appends a revision; returns the new effective comment
func (s *Store) DeleteComment(id, commentID string, by Actor) error                    // appends a tombstone
func (s *Store) AddDep(dependent, blocker string) error    // idempotent; rejects self/cycle
func (s *Store) RemoveDep(dependent, blocker string) error
func (s *Store) AddRelated(a, b string) error              // idempotent; rejects self/dangling (no cycle check)
func (s *Store) RemoveRelated(a, b string) error           // severs both sides
```

- Every write allocates/validates, then performs an atomic file write while holding
  the project lock. Configured lifecycle hooks ([HOOK-SPEC.md](HOOK-SPEC.md)) run on the
  transition: pre-hooks gate the write under the lock
  ([decision 0009](../decisions/0009-pre-hooks-run-inside-the-store-write-lock.md)), post-hooks
  notify after it. A
  pre-hook denial returns `*HookDeniedError` (§6) and writes nothing.
- **All five writes (`Create`/`Update`/`Close`/`Reopen`/`Import`) return a `*MutationResult`**,
  and `CreateBatch` one per entry —
  the resulting `Issue` plus the advisory hook output (HOOK-SPEC §6.2): `Hints`, aggregated
  from every pre- and post-hook that allowed, and `Warnings`, the post-hook failures (which
  never fail the write). Both are nil when no hooks ran or none had anything to say. A no-op
  mutation (nothing changes on disk) returns the unchanged issue with no hints/warnings
  and fires no hooks (HOOK-SPEC §2.1).

  ```go
  type MutationResult struct {
      Issue    *Issue
      Hints    []string
      Warnings []string
  }
  ```
- **`Create`** allocates a fresh collision-resistant ID (random base36 token; see
  TASK-STORAGE-SPEC §3), applies defaults (`TypeTask`, `PriorityDefault`,
  `StatusOpen`), de-duplicates labels/edges, and validates. A non-empty
  `CreateInput.ID` is honoured verbatim instead (import/migration) when it is
  well-formed, carries the store prefix, and is not already in use.
- **`CreateBatch`** creates a set of issues that reference each other, **all or
  nothing**. Each entry is a `CreateInput` plus an optional `Ref`, a name local to
  the set that is never stored:

  ```go
  type BatchEntry struct {
      Ref string
      CreateInput
  }
  ```

  `Parent`, `BlockedBy` and `Related` of an entry accept the `Ref` of another entry
  or the ID of an existing issue; a value that is no `Ref` of the set is treated as
  an ID. Entries may reference each other in any order. A `Ref` must be unique in
  the set and must not carry the store prefix, so it can never equal an issue ID.
  A `Ref` and an edge are compared trimmed, as an edge is stored.

  Under **one** lock the engine allocates every ID, validates every entry against
  the store *as it will be once the whole set exists* — so a forward reference
  resolves — and runs every entry's `pre-create` hooks, all before the first write
  (HOOK-SPEC §4). A `blocked_by` cycle and a parent cycle through several entries are
  refused as on any write, and so is an entry `related` to itself. A validation
  message names an entry by its `Ref`, not by the ID allocated to it: the caller
  wrote the `Ref`, and the ID names an issue that was never written. The first refusal
  aborts the set: nothing is written and the error is a `*BatchEntryError` (§6) for
  that one entry, with its `Ref` trimmed. The checks run in phases, each over the whole
  set — edge names, then IDs, then refs, then field constraints, then references and
  cycles, then hooks — so the entry it names is the first in phase order, not always the
  first in entry order. The edge-name phase refuses an edge that is neither a `Ref` of
  the set nor a valid ID, as `"<value>" is neither a ref of this set nor a valid issue
  ID`: the field check refuses the same value, but as an invalid ID only, which does not
  tell a caller who misspelt a `Ref` that no entry has that name. A `*HookDeniedError`
  inside it carries the hints of the entries that passed before it, since no result
  will. An empty set is a `*ValidationError`, and so is a set of more than **256**
  entries: the lock is held across the hooks of every entry (HOOK-SPEC §8), so the
  bound is what caps that hold. A failure no entry owns, such as a store that cannot be
  listed, is returned unwrapped. The results are in entry order; every issue of a set
  shares one `Created` instant.

  `Create` is `CreateBatch` with one entry and returns that entry's error unwrapped,
  so the two cannot diverge. `Create` has no refs and skips the edge-name phase: it
  refuses the same edge with the field check's message.

  The guarantee covers **refusal, not a crash**. Each file lands atomically (§7),
  but there is no multi-file transaction. The set is written **referenced-first** —
  an issue after every issue of the set its edges name — so whatever a cut-short set
  leaves on disk has edges that resolve: a write that fails midway removes the
  issues already written and reports any it could not remove, and a process killed
  between two writes leaves the earlier issues filed. Two entries `related` to each
  other have no such order; a kill between exactly those two writes leaves one with
  a dangling `related`. A journal that closed the gap was rejected — it would be the
  store's only recovery path, exercised almost never.
- **`Import`** is a direct write of a complete issue **end-state** from an external
  system — not a `Create`→`Update`→`Close` replay. Unlike `Create` it takes the
  final `Status` (including `closed`) and the original `Created`/`Updated`/`Closed`
  timestamps and the full comment log, validates the whole record (fields,
  references, and every comment) **before** any write, and materializes it in one
  locked operation in the correct partition (a closed issue lands directly in
  `closed/` via the same git-rename anchor as `Close`). Edge targets must already
  exist (same referential/acyclicity checks as `Create`), so an importing caller
  works in dependency order and translates foreign IDs to taskmgr IDs. It writes the
  comment sidecar with the supplied provenance and timestamps. Because validation is
  up-front, a rejected record (e.g. a control character in a comment body) leaves
  **nothing** behind. A write that fails, the comment log included, removes the files
  the import created and reports any it could not remove: the same record can be
  imported again, no post-hook runs, and a comment sidecar that was there before keeps
  its content. As for `CreateBatch`, this covers a failure, not a crash: a process
  killed before the comment log lands leaves the issue without its comments. By
  default `Import` runs with hooks **omitted**
  ([decision 0010](../decisions/0010-a-gate-has-no-bypass.md)) — bulk loading should
  not fire a gate per issue; set `ImportInput.RunHooks` to gate/notify each imported
  transition like an ordinary write.
- **`Update`** applies the partial field changes and routes lifecycle transitions
  through the same path the CLI uses: setting `Status` to `closed` routes through the
  close flow (stamps the close time, moves the file to `closed/`); setting a
  non-closed `Status` on a closed issue reopens it (moves the file back, clears the
  close fields) and the issue ends in **the requested status** — `in_progress` stays
  `in_progress`, not forced to `open` — then the remaining field edits apply. A plain
  field edit with no status change on a closed issue returns `ErrImmutable` (and
  re-setting `Status: closed` on a closed issue is a status no-op, so any accompanying
  field edit still returns `ErrImmutable`). Callers drive a status change entirely
  through `Update`'s `Status` field — they never dispatch `Close` / `Reopen`
  themselves for it.
- **`AddComment`** appends a new comment and returns it, including its freshly
  allocated random `ID` (the handle a caller needs for a later edit/delete);
  **`EditComment`** appends a revision with `Replaces` set and returns the new
  effective comment; **`DeleteComment`** appends a tombstone (`Replaces` set,
  `Deleted: true`, empty body). All three sanitize the body and run under the store
  lock; none rewrites the task file (the sidecar is append-only, storage §4.4).
  Each takes the `Actor` making **that** write, so a revision or a tombstone records
  who wrote it rather than who wrote the comment it supersedes (storage §4.4 rule 8).
- **`Close`** sets the closed timestamp/reason and relocates the file to `closed/`;
  **`Reopen`** moves it back to the hot set, clears the close fields, and sets
  `StatusOpen` (the pre-close status is not persisted). On an already-closed issue
  `Close` is a no-op, returning the existing issue and `nil` without writing to
  `closed/`. `Reopen` always lands on
  `open`; to reopen directly into another active status use `Update` with that
  `Status`. On an already-active issue `Reopen` is a no-op, returning it unchanged.
  `Reopen` refuses to make live a `blocked_by` cycle that runs through the closed issue
  and another one (storage §9): a `*ValidationError` on `blocked_by` that names the
  cycle. It accepts every other stored fault, such as a dangling reference, a parent
  cycle or a self-edge, which `Update` with a non-closed `Status` refuses: a closed
  issue takes no edit, so only a reopen lets a caller repair it. To find the cycle,
  `Reopen` reads the open issues that the issue's blockers lead to, and fails when it
  cannot read one of them.
- **`AddRelated` / `RemoveRelated`** manage the non-blocking `related` link, the
  peer to `AddDep`/`RemoveDep` for `blocked_by`. The relationship is **symmetric**:
  `AddRelated(a, b)` stores the edge on `a` (idempotent; rejects a self-link and a
  dangling ref; **no** cycle check, since related is non-blocking) and the inverse
  is derived on read — `Detail.RelatedRefs` is the deduped union of forward and
  inverse edges, so the link shows from both issues. `RemoveRelated(a, b)` severs
  the edge from **both** stored sides; `a` must be writable (`ErrImmutable` if
  closed), and the inverse side is best-effort (skipped if `b` is closed/absent).
- **The four edge methods share one no-op contract.** Adding an edge that is
  already present, and removing one that is not, both succeed and **write
  nothing**: no file is rewritten, `updated` is not bumped, and no log record is
  emitted. Only a call that actually changes the stored list writes.

### Watch (change notification)

```go
func (s *Store) Watch(ctx context.Context) (<-chan struct{}, error)
```

For a long-running consumer that shows the store and must read it again when it
changes. Call `Watch` before the first read: a change between a read and a later
`Watch` call gives no signal. Each call starts its own watch, so several calls on
one handle are permitted and each channel gets every signal.

- **A value means "read again".** It says the store changed since the last
  receive, and carries nothing else: no issue ID, no kind of change. A consumer
  that shows a list reads the list again in any case, and a payload would make the
  file layout part of this contract.
- **Every writer is reported.** A write through this handle, through another
  handle or another process, an edit by hand and a version-control checkout all
  signal. The watch covers the store directory, `closed/`, `comments/` and
  `content/` (TASK-STORAGE-SPEC §2), and so the configuration file too. It does
  not cover the per-user home, and it does not cover the hook packages a store
  holds under `packages/`: a change there gives no signal.
- **Signals are merged.** `Watch` collects changes for 100 ms after the first one
  and then signals once, because one write touches up to three files and a signal
  for each would make the consumer read during the write. The 100 ms count from
  the first change and do not start again with each later one, so a continuous
  series of writes cannot hold the signal back. A write that takes longer than
  100 ms gives a second signal when it ends. The channel holds one signal: a
  signal that is not received yet absorbs the next, so a slow consumer does not
  fall behind.
- **A signal can be redundant.** It reports that files changed, not that any
  query now answers differently. A consumer must tolerate a read that returns
  what it already has.
- **A write that changes nothing gives no signal**, although it takes the lock:
  the lock file is not reported.
- **The channel closes** when `ctx` is done, when the store directory is
  removed or renamed, or when the operating system refuses a later sub-watch
  (below). The close carries no cause: a consumer calls `Watch` again, and that
  call returns the error when the cause still holds. The same handle is valid for
  it once the directory exists again at the same path. A consumer follows a moved
  store by resolving it again and calling `Watch` on the new handle. A rename of a directory above the store —
  the project directory of a local `.tasks/` — is not reported: the channel stays
  open and a read through the handle returns `ErrStoreMoved` (§6), so a consumer
  treats that error as the end of the watch.
- **`Watch` returns an error** when the store directory is gone (`ErrStoreMoved`,
  §6), and when the operating system refuses the watch, for
  example when the per-user limit of watches is reached. When it refuses the
  watch on `closed/`, `comments/` or `content/` after the start, because that
  directory appeared later, the channel closes.
- **The cost depends on the operating system.** Linux and Windows use one watch
  for each of the four directories. macOS and the BSDs use one open file
  descriptor for each file in them, so the cost grows with the store, `closed/`
  included, and `Watch` returns an error at the descriptor limit of the process.

`Watch` relies on the operating system's file notifications. Where a filesystem
delivers none (some network mounts), the channel stays silent and no error
shows it, so a consumer that must not miss a change keeps a slow periodic read
beside the watch.

A hook is not a substitute. Post-hooks (HOOK-SPEC §2) fire for transitions
alone — a comment fires none, and neither does an edit by hand — and each store
would have to install the hook package.

---

## 5. Serialization

```go
func Marshal(iss *Issue) ([]byte, error)   // Issue → on-disk file bytes
func Unmarshal(data []byte) (*Issue, error) // file bytes → Issue
```

Exposed for tools that need to read or render a single file without a `Store`.
Output conforms to the storage spec (frontmatter + verbatim markdown body).

`Marshal` always writes the `Description` it is given, inline, and never errors on
size. Splitting a large body across the `.md` and the content sidecar is the
**store's** job (TASK-STORAGE-SPEC §4.6), not the
serializer's — which keeps this function pure and preserves the round-trip
property that anything `Unmarshal` accepts, `Marshal` re-emits. The consequence
is that a caller who marshals an issue and writes the bytes into the hot
directory themselves can produce an oversized file; going through `Store` is what
maintains the invariant.

### The config types and their YAML library

`Config`, `GlobalConfig` and `PackageRef` carry their own YAML methods, written
against `go.yaml.in/yaml/v3`:

```go
func (c *Config) UnmarshalYAML(node *yaml.Node) error
func (g *GlobalConfig) UnmarshalYAML(node *yaml.Node) error
func (r *PackageRef) UnmarshalYAML(node *yaml.Node) error
func (r PackageRef) MarshalYAML() (any, error)

func (c Config) UseError() error       // why Use cannot be edited, or nil
func (g GlobalConfig) UseError() error
```

They model the `use:` list by hand, so a hand-edited config file never fails the
decode: a `use:` that is not a list, a repeated `use:` key, and the withdrawn `hooks:`
key are recorded as defects of the file. With one of the first two, `Use` is empty,
`UseError()` on the config returns the reason, and `UpdateConfig` and
`UpdateGlobalConfig` refuse a write that carries entries. An entry that is not a
mapping, or a bare `-`, is carried as a malformed entry, reported at the write and written back exactly as it was
read. The two directions differ under any other YAML library, `gopkg.in/yaml.v3`
included:

- **Decode.** The `UnmarshalYAML` methods take a `go.yaml.in/yaml/v3` node, so
  another library does not call them, and records no defect. Its decode fails on
  a `use:` that is not a list and on an entry that is not a mapping; it drops a
  bare `-` without an error, so the next write deletes it from the file; and it
  ignores a `hooks:` key.
- **Encode.** `PackageRef.MarshalYAML` names no library type, so `gopkg.in/yaml.v3`
  and `gopkg.in/yaml.v2` call it. For a malformed entry it returns a
  `go.yaml.in/yaml/v3` node, which those libraries write field by field in place
  of the entry.

Read and write a store's `config.yaml` and the per-user
`<taskmgr home>/config.yaml` through `Store`, `LoadGlobalConfig`,
`UpdateGlobalConfig` and `SaveGlobalConfig`, or decode them with
`go.yaml.in/yaml/v3`.

---

## 6. Errors & validation

Sentinel errors, testable with `errors.Is`:

```go
var (
    ErrNotFound           // no issue has the ID in either partition
    ErrAlreadyExists      // an explicit CreateInput.ID / ImportInput.ID is already taken
    ErrNoStore            // no store found (no local .tasks and no registry match)
    ErrStoreExists        // a store already exists at the create/move target
    ErrImmutable          // attempted in-place write to a closed issue (closed/ partition)
    ErrStoreNotRegistered // a store name has no registry entry (CONFIG-SPEC §4)
    ErrInvalidStoreName   // InitCentral, MoveToCentral, RenameCentral: a name outside the store-name grammar (CONFIG-SPEC §3)
    ErrInvalidLink        // ParseLink: not a link this version reads (CLI-SPEC "Links")
    ErrPackageMissing     // a use: entry resolves to a directory that is not there
    ErrPackageAmbiguous   // a name: entry that two installed repositories provide
    ErrNotPublishing      // stores/ has no .git, or no remote origin: run sync init
    ErrPublishBranch      // stores/ is detached, or on a branch other than machine/<machine-id>
    ErrMachineIDClash     // a failed push to a branch with a commit this work tree never made
    ErrGitMissing         // the process seam cannot find git on PATH
    ErrPublishBusy        // another publish or init holds the publish lock
    ErrStoreBusy          // a write of a store opened WithLockTimeout timed out on the write lock
    ErrStoreMoved         // the store directory is gone from the path the Store was opened at
)
```

`ErrStoreBusy` is returned by every write (§4), and by `UpdateConfig` and `SetConfig`
(§1), of a store opened `WithLockTimeout` when another writer held the write lock for
the whole timeout. The write wrote nothing and ran no hook, so the caller can try it
again. The message names the store directory and the timeout.

`ErrStoreMoved` is returned by every read and write (§4), and by `UpdateConfig`,
`SetConfig`, `Packages`, `HookChain` and `GuideTopics` (§1), when the store directory is
no longer at the path the `Store` was opened at: it was moved, renamed or deleted. The
caller resolves the store again.

- It replaces the error the missing files would give, so an issue of a store that is gone
  is never `ErrNotFound`. A read of several files checks the directory when it ends, so a
  store that is moved during the read gives this error and not a short answer.
- An input refused before the disk is touched keeps its own error, for example a malformed
  filter expression or an empty `CreateBatch` set. A value outside the ID grammar is the
  exception: it names no issue, and in a store that is gone it gives `ErrStoreMoved` too.
- A write that did not get the lock wrote nothing and ran no hook (TASK-STORAGE-SPEC §4.5).
  When the directory goes while the write holds the lock, which a move by `taskmgr` never
  does, pre-hooks may have run and a part of the write may be in the directory that moved:
  the caller reads the store at its new place before it repeats the write.
- A pre-hook denial keeps its `HookDeniedError`, and `CreateBatch` returns
  `ErrStoreMoved` without a `BatchEntryError`: no entry is at fault.
- The check is for a directory at the path, not for the same one: a store that is back at
  its path is readable through the same handle, and a different store put there is not
  detected. Comparing the identity was rejected, because it ends a handle whose directory
  was deleted and restored in place. Only a write compares it, across its own wait for the
  lock (TASK-STORAGE-SPEC §4.5).
- `InspectPackage` returns no error, so in a store that is gone it reports a package
  inside the store as missing.

The five publishing sentinels are returned by `InitPublish` and `Publish` (§8). Each is
wrapped in a message that names the directory and the command that fixes it, except `ErrPublishBusy`, which names the running publish's
process ID and start time instead.

`ErrNotFound` is returned by every method that takes the ID of the issue to act on —
`Get`, `Detail`, `Details`, `Comments`, `Update`, `Close`, `Reopen`, the three comment
mutations, and the first argument of `AddDep`, `RemoveDep`, `AddRelated` and
`RemoveRelated` — when no issue has that ID in either partition. A value outside the ID
grammar (storage spec §3) is not found without a lookup. The second argument of
`RemoveDep` and `RemoveRelated` is exempt: it is matched against the stored list, so it
removes a stored value that is not an ID. `RemoveRelated` then looks it up only to cut the
inverse side, which it skips when no issue has that ID.

A corrupt `config.yaml` or `mapping.yaml`, or a registry with a duplicate canonical
`path`, is reported as a (non-sentinel) configuration error (CONFIG-SPEC §2–§3).

`ErrAlreadyExists` is returned by `Create`, `CreateBatch` and `Import` when the caller
supplies an explicit `ID` the store already holds, and by `CreateBatch` when two entries
of one set supply the same `ID`; allocated IDs retry against the existing set and cannot
hit it.

`CreateBatch` wraps the error of the entry at fault, whatever its kind, so the caller
learns which entry to repair:

```go
type BatchEntryError struct {
    Index int    // zero-based position of the entry in the set
    Ref   string // the entry's Ref, empty when it has none
    Err   error  // what a single Create of that entry returns, except the edge-name refusal (§4, CreateBatch)
}
func (e *BatchEntryError) Error() string // "entry 3 (ref \"schema\"): …"
func (e *BatchEntryError) Unwrap() error
```

`ErrPackageMissing` distinguishes a `use:` entry whose directory is not there
from one that is there and unusable — "install this" rather than "repair this". It is
what sets `PackageInfo.Status` to `PackageMissing`, and it wraps the error every
mutation fails with while the entry stands (HOOK-SPEC §3.4).

`ErrPackageAmbiguous` reports a `name:` entry that more than one installed repository
provides. Effective ids are `pkg:<package>:<hook>`, so two directories under one name mint
the same ids and a denial could not say which package refused — the name is refused
instead of resolved by an ordering rule (HOOK-SPEC §3.5).

`ErrImmutable` is returned by `Update` (ordinary field edits), `AddDep`,
`RemoveDep`, `AddRelated`, and `RemoveRelated` when the target issue lives in
`closed/` (closed issues are immutable
in place — see storage spec §5). `Close` and `Reopen` do not return it: each is a no-op on
an issue already in its target state ([§4](#write-validated-under-the-lock)). Use `Reopen`
to restore mutability; `AddComment` / `EditComment` / `DeleteComment` are still allowed on closed issues (sidecar append is the one
exception — see storage spec §5).

Validation failures return a typed error carrying the offending field:

```go
type ValidationError struct { Field, Message string }
func (e *ValidationError) Error() string
```

The store rejects (before any byte is written) every invariant listed in the
storage spec: empty title, unknown enum, priority out of range, self/duplicate/
dangling references, dependency cycles, and field-constraint violations.

**A write checks what it introduces, not what it finds** (TASK-STORAGE-SPEC §10). A
violation already on disk — a hand edit, a restore, a build with looser rules — does not
refuse a write that leaves that field alone, so `Close`, `Reopen` and the four edge
mutations still work on an issue the engine would not have written. A write that touches
the offending field is refused as usual; a write that only removes entries from `Labels`,
`BlockedBy` or `Related` does not touch that list in this sense, so `RemoveDep`,
`RemoveRelated` and `UpdateInput.RemoveLabels` work on a list that is over its bound or
holds a duplicate or a non-ID value. Without the rule, an invalid field that no input
struct exposes would freeze its issue: it could never be closed or re-linked.

The rule covers dangling references and cycles too, except that a reopen counts as the
write that introduces a cycle ([§4](#write-validated-under-the-lock)). An `Update` that leaves `Parent`
alone passes on a stored parent cycle or a dangling parent, and an `Update` that sets
`Parent` to another value or to `""` repairs it. `RemoveDep` and `RemoveRelated` repair
a stored `blocked_by` or `related` edge the same way; `AddDep` and `AddRelated` are
refused until they have. A refusal for a fault the list already stores — a value that
names no issue, a duplicate, a self-edge, a dependency cycle — says that the fault is
stored and names the command that removes it (`taskmgr dep rm` or `taskmgr rel rm`): the
caller did not pass the value at fault. A fault the add itself introduces keeps its bare
message. CLI-SPEC `dep add` lists the messages.

A malformed filter expression (`List` / `ListPage`) returns a typed parse error
locating the failure; it is not a validation error and never reaches disk:

```go
type ParseError struct { Pos int; Message string } // Pos = byte offset in the expression
func (e *ParseError) Error() string
```

The grammar it enforces is defined in [QUERY-SPEC.md](QUERY-SPEC.md) §1.

A **pre-hook denial** returns a typed error naming the gate that refused — the event, hook
id, issue, exit code, and reason, plus any hints gathered from hooks that allowed before it
([HOOK-SPEC.md](HOOK-SPEC.md) §6.2). It fails the mutation with nothing written:

```go
type HookDeniedError struct {
    Event   string   // the gated event, e.g. "pre-close"
    Hook    string   // the denying hook's id
    IssueID string   // the issue the transition targeted
    Exit    int      // the hook's exit code (-1 when it never exited: spawn error/timeout)
    Reason  string   // the denial reason
    Hints   []string // hints from hooks that allowed before the denial
}
func (e *HookDeniedError) Error() string
```

---

## 7. Concurrency & durability contract

- **Writes serialize, reads are lock-free** and dedup across partitions, as
  TASK-STORAGE-SPEC §7 states. A read takes a fresh snapshot per call and returns an
  `*Issue` the caller may mutate without affecting disk.
- **Bounded wait.** A write waits for both locks — the in-process mutex and the
  store's `flock` — without a limit, unless the store was opened `WithLockTimeout(d)`.
  Then a goroutine waits for both, in the same order and the same queue as an
  unbounded writer, and the write returns `ErrStoreBusy` (§6)
  when `d` runs out first. The goroutine goes on waiting, because a `flock` wait cannot
  be cancelled, and releases both locks as soon as it holds them; until then it keeps
  one goroutine and up to two open files. Polling with a non-blocking `flock` was rejected:
  each try reopens `.lock`, and a writer that blocks takes every hand-off before the
  next try, so the poller loses to it. A holder is another write, its pre-hooks
  (HOOK-SPEC §8), or a publish staging the central stores (§8).
- **Atomic writes.** Each file write is temp-file + `fsync` + `rename`, so a reader
  never observes a torn file — except the append-only comment sidecar (§4), which is
  grown with `O_APPEND` + `fsync` rather than rewritten.

---

## 8. Publishing the central stores

`InitPublish` and `Publish` publish this machine's central stores to a git remote, as a
read-only mirror for every other reader. What is published is `<central_root>/stores/` and
nothing else: a project-local `.tasks/` already travels with its repository, and the
registry and the per-user config are machine-local by construction (CONFIG-SPEC §2, §3).

- **The work tree is `<central_root>/stores/` itself**, so a commit is a snapshot of the
  stores exactly as the engine left them. History is kept: every publish that finds a
  change is one ordinary commit.
- **One branch per machine:** `machine/<machine-id>`. The ID is the per-user
  `machine_id`, else one derived from the hostname, read through the environment seam
  (CONFIG-SPEC §2). A `machine_id` outside the grammar is a `*ValidationError` on
  `machine_id`. A hostname that derives no valid ID, or that cannot be read, is an error
  telling the user to set one; the second carries the read's own error.
- **One writer per branch.** Only the machine with that ID pushes it, so every push is a
  fast-forward. A publish never merges, rebases, fetches or force-pushes. Why the design
  stops at a mirror is
  [decision 0003](../decisions/0003-sync-publishes-a-read-only-mirror-that-one-machine-pushes.md).

A git the process seam cannot find on `PATH` is `ErrGitMissing`. A git that cannot be
started for another reason — a work tree it cannot enter, a platform with no process
runner — is reported as `could not run git: <cause>`, because telling the user to install
a git that is installed sends them the wrong way. git's own stderr is carried into any
other failure. Where git's exit status is read as an answer, only exit `1` means
"absent" — no such key, not a symbolic ref, no such ref, staged differences, not an
ancestor; any other status is a failure.

**`InitPublish(remote)`:**

1. Read the machine ID. An invalid one is returned before anything is created.
2. Resolve `remote` (§1 above) and create `<central_root>/stores/` when it is missing.
3. When it holds no `.git`, or one that `git rev-parse --git-dir` refuses, run
   `git init`. Over a damaged repository, such as an interrupted `git init` leaves, it
   adds what is missing and overwrites nothing. A repository that git still refuses after
   it, such as one with an empty `HEAD` file, is an error that names the `.git`. Then, when `HEAD` is unborn — no commit yet —
   point it at `refs/heads/machine/<machine-id>` (`git symbolic-ref`, not
   `--initial-branch`, which needs git 2.28), whatever branch it names. An unborn `HEAD`
   has no commit to lose, so this also repairs an init that stopped after `git init` and
   left `HEAD` on git's default branch: running init again moves it. A `HEAD` with a
   commit must be that branch, as for `Publish`.
4. Add `origin` with the URL. An `origin` that already has it is left alone; one with
   another URL is refused, naming both, and is **not** overwritten — changing where a
   machine publishes is the user's call. The message names `git remote remove origin`
   followed by `init` again, not `git remote set-url`: removing the remote also removes its
   remote-tracking ref, which `Publish` reads as what was last published (step 4 below),
   so the next publish pushes the whole branch to the new remote. Two URLs that differ
   only in their credentials (a rotated token) name one remote. The message cannot show
   either credential, so it says that they differ and names
   `git remote set-url origin <url>`, which keeps that ref.
5. Write the exclude file (below).
6. Record the remote, without its user and password, and the branch in the publish
   state file (CONFIG-SPEC §3). The last sync recorded there is kept only for the same
   remote and branch in a repository this init did not create: a sync of another remote,
   another machine ID or a deleted repository says nothing about this one. A file that
   is not a record is replaced, because the init is the repair; a file that cannot be
   read refuses the init, so a passing read error erases nothing. A record that would
   not change is not written.

Running it again with the same remote changes nothing.

**`Publish()`:**

1. **Preconditions.** `<central_root>/stores/` must hold a `.git` with a remote `origin`;
   otherwise the error is `ErrNotPublishing` and names `taskmgr sync init --remote <url>`,
   and without a `.git` no git runs at all. `git symbolic-ref --quiet HEAD` must print the
   full ref `refs/heads/machine/<machine-id>` — not `--short`, which prints
   `heads/machine/<id>` when a tag of that name exists. Otherwise the error is
   `ErrPublishBranch`, and its message depends on where `HEAD` is:
   - detached: check out `machine/<machine-id>`;
   - on another machine's branch, `machine/<other>`: `machine_id` changed since the init.
     The message names both branches and the `git branch -m` that moves the work tree to
     the new ID;
   - on any other branch, such as `main`: `stores/` was under git before the init, or an
     init stopped after `git init`. The message names the branch, says that a publish
     runs only from `machine/<machine-id>`, and names the fix for the state: run init
     again when `HEAD` is unborn (step 3 above), `git checkout machine/<machine-id>` when
     that branch exists, and `git branch -m machine/<machine-id>` when it does not.
2. **Exclude file.** Written when it differs (below).
3. **Stage under the locks, then commit.** `git add --all`, under the locks (below), which
   are released when it ends. When `git diff --cached --quiet` finds nothing staged, no
   commit is made. Otherwise one commit with the message `taskmgr sync: <machine-id>`,
   with `--no-verify`. Between the add and the commit, an entry that the index holds as a
   gitlink or a symbolic link fails the publish. git records a directory with a `.git` of
   its own, and a commit in it, as the first and a linked file or directory as the second,
   with exit `0`, and neither holds the files. A symbolic link inside
   `<store>/packages/` is allowed: a package may link its own scripts. A store whose own
   `.git` has no commit makes the add fail. Each message names the path and the fix.
4. **Push.** `git push --no-verify origin
   refs/heads/machine/<machine-id>:refs/heads/machine/<machine-id>` — the full ref on both
   sides, because a tag named `machine/<machine-id>` makes the short name ambiguous and git
   then refuses the push. It runs only when `HEAD` differs
   from `refs/remotes/origin/machine/<machine-id>`, the ref the last successful push
   left — or there is no such ref yet. The branch has one writer, so that ref records what
   the remote held after the last push, and a publish with nothing new reaches no
   network. The cost is accepted: a remote branch deleted or a remote recreated since that
   push is not seen, and is published again at the next change. Checking the remote on
   every run (`git ls-remote`) was rejected because it would make every no-op publish a
   network call.
5. **Record.** Replace the publish state file (CONFIG-SPEC §3) with origin's URL, the
   branch, the time the run ended and `HEAD`, still under the publish lock. A run with
   nothing new records too: it is a successful sync, and its only write. A failed run
   records nothing, so the file keeps the last success. A failed write of the file fails
   nothing, because the publish has already done its job: it is logged as
   `publish_record_error` at warn, and the status shows the
   run before until the next run records.

**`PublishStatus()`** reads the sync state without running a sync. It runs no git, so a
front end can call it as often as it redraws.

- **Machine ID.** It reads the per-user config for the machine ID, so an invalid one is
  refused as in the two other calls.
- **`Remote`, `LastSync`, `Commit`** come from the publish state file. A missing file
  is the zero value of each, with no error; a damaged one is an error naming the file.
  `LastSync` and `Commit` are shown only when the record is of this machine's branch,
  so a `machine_id` changed since the last sync shows no sync. `Remote` is origin's
  URL, not its push URL, where the two differ.
- **`SetUp`** is a `.git` in `stores/` and a recorded remote. An init that stopped
  before its remote, or a `stores/` under git before any init, makes every publish
  fail and is not set up. A machine set up before the record existed shows
  `SetUp == false` until its next successful publish records.
- **`Running`, `RunningPID`, `RunningSince`** come from `.publish.lock` (below). Empty
  content means no publish runs, and no lock is tried. Content is tried with the lock,
  without waiting, because a holder killed before it emptied the file leaves content
  under a free lock:
  - A lock the try takes is free, so its content is stale. The status empties it before
    the release, the one write a status makes.
  - A lock the try finds held is read again. Empty content then means no publish runs,
    because another status held the lock to empty a dead holder's content.
  - While a try holds the lock, a publish or init that starts is refused with
    `ErrPublishBusy`, and that refusal can name the dead holder. Emptying the content
    makes this happen at most once per killed holder, not once per status call, so the
    cost is accepted.
  - Two short windows remain, so a front end reads the result as a hint, not a promise:
    a holder that has taken the lock but not yet written its content shows as not
    running, and a status that read stale content can show it as running while another
    status empties it.

The record is a file of its own, not git history. A run with nothing new makes no commit,
so the time of the last commit cannot tell a store with no changes from a sync that
stopped running. Reading the remote from git (`git config --get`) was rejected so that a
status starts no process.

**`CheckPublish()`** tells a front end, between its own commands, whether to start a
publish and whether to warn that the mirror is stale. It runs no git and starts nothing:
the caller starts the publish, so a front end that must not wait for one runs it as a
process of its own
([decision 0013](../decisions/0013-a-command-starts-a-background-sync-when-one-is-due.md)).
Of the options it reads only `WithClock`.

- **Before `sync init`** — no `.git` in `stores/`, or no remote recorded — it returns the
  zero `PublishCheck` and writes nothing. So does a config with both `sync_interval` and
  `sync_warn_after` at `0`, a home that cannot be located, and a per-user config that
  cannot be read: as on any read (CONFIG-SPEC §1), where sync is not set up nothing here
  may fail, and where it is, every write and `Publish` report the config. A `central_root`
  whose stores are where versions up to v0.18 put them (CONFIG-SPEC §2) is an error only
  when sync is set up there. The durations
  are parsed only once sync is set up.
- **`LastSync`** is the publish state file's, on the terms of `PublishStatus`.
- **`Stale`** is `sync_warn_after` above zero and either no `LastSync`, one more than
  `sync_warn_after` before now, or one after now.
- **A time after now** — a `LastSync` or an attempt recorded before the clock was set
  back — counts as long ago, for `Start` as for `Stale`. Waiting for the clock to pass it
  would pause the schedule, and hide the warning, for as long as the clock was wrong.
- **`Start`** is a publish that is due: `sync_interval` above zero, and at least
  `sync_interval` since the later of `LastSync` and the attempt `.publish.attempt` records
  (CONFIG-SPEC §3). A due check tries the lock on that file without waiting, reads it
  again under the lock, and, when the publish is still due, writes the time and returns
  `Start == true`. A lock it does not get is `Start == false` and no error: another caller
  is claiming the same attempt. So of callers that check at once, one starts the publish;
  and a publish that keeps failing records no `LastSync`, so the attempt alone holds the
  next one back by one interval.
- **Cost.** A check with nothing due reads `config.yaml`, `.publish.state` and
  `.publish.attempt`, stats `stores/.git`, and reads the hostname when no `machine_id` is set. It takes no
  lock.
- **Errors.** A damaged state file, an invalid machine ID or an invalid duration is an
  error, as in `PublishStatus`. Damaged content in `.publish.attempt` is no attempt. A
  claim that fails — the lock or the write of `.publish.attempt` — returns the error with
  `Stale` and `LastSync` filled in, so a caller still warns.

**What the locks cover, and why the commit and the push are outside them.** The
`git add --all` of step 3 runs under the central-root lock (CONFIG-SPEC §3), then the
write lock of every store the registry holds, in store-name order, and all of them are
released when it ends. The central lock comes first, the order every registry operation
takes the two in, and the registry is read under it, so no store is created, moved in or
renamed between that read and the add. The index the add writes is therefore a settled
state: no write is half done in it, no issue sits in both partitions or in neither, and no
comment sidecar is caught mid-append. `git diff --cached` and `git commit` read that index,
never the work tree, so they run with every lock released: a writer that runs meanwhile
changes the work tree, not the commit, and the next publish takes its change. The hold is
one local git command. The push, the one network call, holds none of these locks either,
because a lock held across it would stall every writer for as long as the remote takes.
Reads never wait, as for any write (§7). Two cases are not covered:

- a registered store whose directory is gone has nothing to lock and is skipped;
- a directory under `stores/` that the registry does not hold is not locked, and is
  published as it is found. Every engine write to one — a store being created or moved
  in — happens under the central-root lock, so only a hand edit is published mid-write;
  the staging directory of a move is excluded (below).

**A busy store makes the publish back off, holding nothing.** Each of these locks is tried
without waiting. When one is held — a write in progress, a pre-hook running under it — the
publish releases every lock it took, waits a short interval holding none, and tries the
whole set again, until it holds them all at once. It never waits for one lock while it
holds another. Waiting for a busy store while holding the central lock and the stores
before it would stall every registry change and every writer of those stores for as long
as the busy one is held, which a pre-hook can make as long as its `hook_timeout`
([HOOK-SPEC](HOOK-SPEC.md) §7). The cost is that a store written to without pause can
delay a publish; a writer never waits for a publish longer than its `git add`.

The back-off is bounded, like the push: when the locks are still not all held after
2 minutes of trying, the call fails, holding none of them and having staged nothing, with
`gave up after waiting 2m0s for the write lock of store "<name>", which another writer
holds; run 'taskmgr sync' again`, or `gave up after waiting 2m0s for the central-root
lock, which a registry change holds; run 'taskmgr sync' again`. A publish runs
unattended, so a store a hung writer holds must end the run, not keep it retrying under
the publish lock; the next publish tries again.

**One publish at a time, and a second one fails fast.** Both calls run whole, push
included, under a third lock, `<central_root>/.publish.lock`, which no writer takes. Two
publishes on one machine — a timer and a manual run — would otherwise push the same
branch at once, and the remote refuses one of the two ref updates. The lock is tried
without waiting: while one call holds it, another returns `ErrPublishBusy` at once, and
runs no git. Waiting was rejected: a timer firing behind a hung run would stack one
blocked process per tick, and the next tick publishes anyway.

A refused call names the holder from the lock file's content (CONFIG-SPEC §3):
`another taskmgr sync is running (pid 4711, since 2026-11-13T14:02:00Z)`, or without the
parenthesis when the content names no holder: the holder has not written it yet, a write
was cut short, or the file cannot be read.

A pre-hook that runs a publish keeps it backing off: its own mutation holds a store lock
the publish needs, so the publish retries until `hook_timeout` kills the hook or the
back-off gives up after 2 minutes, whichever comes first. The publish holds no store or
central lock meanwhile, so every other writer goes on.

**The exclude file.** Both calls write `<central_root>/stores/.git/info/exclude` with
one pattern per file the engine creates and removes on its own, because a snapshot of one
is a state no reader can use. Each pattern is built from the name the engine itself uses,
so renaming one in the engine cannot leave the mirror publishing it under the new name:

| Pattern | The engine's file |
|---|---|
| `/*/.lock` | each store's advisory write lock (TASK-STORAGE-SPEC §4.5) |
| `.tmp-*` | the temp file of an atomic write, before its rename |
| `/*/content/.*.incoming` | new body bytes staged before they replace a content sidecar (TASK-STORAGE-SPEC §4.6) |
| `/.incoming-*/` | a store assembled by a move before it is published (CONFIG-SPEC §5) |

The file is the repository's own and is never committed, so a commit cannot edit a pattern
away and a reader of the mirror never sees it; an edit made to it by hand is lost at the
next publish. A file that already holds exactly these patterns is not written, so a
publish with nothing new writes nothing. A `.gitignore` in `stores/` is the user's: the
engine neither writes nor removes one. A tracked `.gitignore` written once by the init
was rejected: it went stale the moment the engine renamed a transient file.

**git runs unattended and in the stores' repository only.** Every git command both calls
run goes through the process seam (ARCHITECTURE-SPEC §5), in `<central_root>/stores/`, and:

- runs without the variables `git rev-parse --local-env-vars` lists (`GIT_DIR`,
  `GIT_WORK_TREE`, `GIT_INDEX_FILE` and the rest). A publish started from inside another
  repository's git hook inherits them, and they would point `git add` and `git commit` at
  that repository's index instead of the stores';
- runs with `GIT_DIR` set to `<central_root>/stores/.git`. git then never searches the
  parent directories for a repository. Without it, a damaged `.git` makes git use an
  enclosing repository, such as one in the home directory, and publish everything in it;
- runs without `GIT_AUTHOR_DATE` and `GIT_COMMITTER_DATE`. A publish started from a
  commit or rebase hook inherits the dates of that commit, and the snapshot would take
  them over instead of the clock's;
- takes the identity `taskmgr <machine-id@taskmgr.invalid>` through `GIT_AUTHOR_NAME`,
  `GIT_AUTHOR_EMAIL`, `GIT_COMMITTER_NAME` and `GIT_COMMITTER_EMAIL`. git ranks these
  variables above any config, so a value the user exports is replaced, not merely
  outranked by a `-c user.email`. The `.invalid` domain (RFC 2606) can never be delivered
  to;
- runs with `GIT_TERMINAL_PROMPT=0`, so a push that needs credentials git cannot find
  ends at once, with git's message, instead of waiting on a terminal nobody watches
  until the push times out. `GIT_SSH_COMMAND` and ssh's `BatchMode` are
  deliberately not set:
  either would replace the user's own ssh setup — the command, the key, the agent — that
  the remote may need;
- runs with `GIT_ATTR_NOSYSTEM=1`, so the system attributes file applies no more than the
  global one (`core.attributesFile`, below): either could name a `filter` or an `eol`;
- takes these settings with `-c`, which outrank the user's global and system config.
  The snapshot must be byte-identical to the engine's files, no program of the
  user's may run while the store locks are held, and a dead connection must end the run:

  | Setting | Without it |
  |---|---|
  | `core.hooksPath=/dev/null` | `--no-verify` skips only some hooks; a `prepare-commit-msg` or `post-commit` hook from a global `core.hooksPath` would run, and could fail, in the stores' work tree |
  | `core.excludesFile=/dev/null` | a global excludes file could silently keep store files out of the mirror |
  | `core.attributesFile=/dev/null` | a global attributes file could name a `filter` whose clean program rewrites each file as it is staged, or an `eol` that converts it. It does not reach the system attributes file, which `GIT_ATTR_NOSYSTEM=1` (above) drops |
  | `core.autocrlf=false` | a file's line endings could be converted as it is staged |
  | `core.safecrlf=false` | the add could fail on a file whose line endings a conversion would change |
  | `core.fsmonitor=false` | a configured fsmonitor program, or the built-in daemon, would start when git reads the index |
  | `commit.gpgSign=false`, `push.gpgSign=false` | signing needs a key or a prompt |
  | `advice.pushUpdateRejected=false` | git's hint on a rejected push is to pull, and a publish never pulls (the refusal names the remedy) |
  | `http.lowSpeedLimit=1000`, `http.lowSpeedTime=60` | a stalled HTTPS transfer would hold the publish lock until the push timeout (below). With them git ends a transfer that moves under 1000 bytes/s for 60 seconds, so a dead connection ends after a minute and a slow one goes on. ssh has no such setting |

  A `.gitattributes` inside `stores/` is the user's, like a `.gitignore` there, and
  applies;
- has no timeout, except the two commands that reach the remote. Every other command
  is local. A publish runs unattended, from a timer or a service, so a dead connection
  must end the run rather than hold the publish lock, and refuse every later publish,
  until someone notices:
  - **The `ls-remote` after a failed push** (below) lists refs and moves no objects, so
    it is ended after 1 minute.
  - **The push** is ended after 10 minutes by the process seam's timeout — SIGTERM to
    the git process, SIGKILL after the seam's grace (HOOK-SPEC §7) — and the call fails
    with `push timed out after 10m0s`, followed by what git wrote to stderr before then.
    The commit is kept, and the next publish pushes it (step 4 above).
  - **Why 10 minutes.** git cannot resume a push: a push cut off at the limit starts
    again from nothing. 10 minutes carries about 75 MB at 1 Mbit/s. A shorter limit was
    rejected because a slow link could then never publish a large store. A dead HTTPS
    connection ends after a minute anyway, through the low-speed abort above; an ssh
    remote relies on this limit alone.
  - **The caller's process group.** Unlike a hook with a time limit, the push stays in
    the caller's process group, so a Ctrl-C ends it together with the caller. A hook's
    own process group lets its timeout reach the hook's whole process tree. For git, the
    cost of that group is a push that outlives a Ctrl-C, runs outside the released
    publish lock with no time limit, and races the next publish on the same branch.
  - **The transport.** The timeout signals git alone, not git's transport (ssh,
    `git-remote-https`): the transport ends when git's pipe to it closes or its
    connection gives up. A new process group for the transport is rejected for the
    Ctrl-C cost above.
  - **Linux.** Every git a publish runs also gets SIGKILL from the kernel when the
    caller dies by any signal, not only the Ctrl-C its group gets — a `kill` of the
    caller alone, the OOM killer. The kernel kills git only: a child does not inherit
    the death signal, so the transport ends as above.
  - **macOS** has no such mechanism: there, a caller killed alone leaves the push
    running, with no time limit, until git gives up on the connection.

The user's own git identity is deliberately not used. A publish commit is a snapshot, not
an authored change — who made each change is already in the issue's `creator`, `agent`
and comment fields (TASK-STORAGE-SPEC §4.3, §4.4) — and a fixed identity means publishing
needs no git setup on the machine and no signing key, which is what lets it run from a
timer or a service. The e-mail names the machine, so `git log` across branches still says
where each snapshot came from.

**A publish decides on git's exit statuses and plumbing output, never on git's
messages.** A message is written for a person: git translates it, and a new git release
may reword it. So git's message is passed on to the caller, and never read.

**A push to a diverged branch is a clash, not a race.** When a push ends with an exit
status, the publish asks each URL the push went to (`git remote get-url --push --all
origin`, so every `pushurl` and `pushInsteadOf` rewrite counts) for the branch's tip with
`git ls-remote <url> refs/heads/machine/<machine-id>`; where the push URL is origin's
`url`, it passes the name `origin`, so a token in the URL stays out of the process list.
It reads only the line whose ref is exactly the branch: `ls-remote` matches the end of a
ref name. Then:

| The remote's tip | Error |
|---|---|
| this work tree does not have it (`git rev-parse --verify --quiet <tip>^{commit}` exits `1`) | `ErrMachineIDClash`: a second writer exists, another machine under this ID, or this machine set up again from scratch. The message says to pick another `machine_id` (`taskmgr config set machine_id <id> --global`), move the work tree to it with `git branch -m machine/<id>`, and publish again |
| this work tree has it off HEAD's history (`git merge-base --is-ancestor <tip> HEAD` exits `1`) | no sentinel: the branch was amended or reset here after it was published. The message names `git -C <stores> reset --soft <tip>`, which makes the branch descend from the tip again and keeps every store file, so the next publish commits the difference |
| anything else, or no answer | the failed push below |

Both messages end with git's own. A publish never forces: overwriting the branch would
delete the other writer's snapshots. A clash is found only by a publish that pushes, so
a machine with nothing new reports it at its next change. The check costs one more call
to each push URL, only after a failed push, and at most a minute each (above).

**Any other failed push is one error.** Its cause — no network, a login git cannot make
without a prompt, a remote that refuses the push — is git's to tell. The error names the
branch and every URL the push went to, so a `pushurl` or an `insteadOf` rewrite is named
as git used it. It names
`git -C <stores> push --no-verify origin refs/heads/machine/<machine-id>:refs/heads/machine/<machine-id>`
to run by hand, the publish's own push, where git can ask what a sync never lets it
ask, and ends with git's own message. A push that timed out or was killed keeps its own
error (above).

**A remote's credentials stay out of errors and logs.** A remote URL may carry them
(`https://user:token@host/…`). Every error both calls return, and every record they log,
has the user and password removed from each URL with a scheme in it, git's own stderr
included. An scp-form address (`git@host:path`) names a user and no secret, and is kept.
`PublishInfo.Remote` drops them too, so a front end can print it as it is. The remote
`origin` keeps the URL as given, which the push needs, and nothing reads the credentials
back from the returned value.

**What a run logs.** Each stage as it starts, each git command with its exit status and
duration, the wait on a busy store, and the outcome. Each record's level and fields are
in the call in `sdk/tasks/publishrun.go` that writes it; how to read them is
[MONITORING.md § Publishing](../MONITORING.md#publishing)'s.

---

## 9. Stability

The exported surface in this document is the public contract. `Store` internals are
opaque. Additive changes (new methods, new optional struct fields) are
non-breaking; signature or semantic changes are breaking and are versioned at the
module level.
