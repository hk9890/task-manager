# Configuration & Store Resolution Specification

Defines the **per-user configuration** and how a working directory is mapped to a
single store. It complements [TASK-STORAGE-SPEC.md](TASK-STORAGE-SPEC.md) (one store
in isolation) by specifying what sits *around* stores: a per-user home, an optional
central store root, and the resolution rule. Resolution is owned by the engine
(`sdk/tasks`), so every front end resolves identically (Go API:
[SDK-SPEC.md](SDK-SPEC.md) §1; CLI surface: [CLI-SPEC.md](CLI-SPEC.md) §1–§2).

Key rules:

- **One source of truth per store** — a local store is identified by its location, a
  central store by its registry entry; never both.
- **No guessing** — wherever a store is named, the caller states explicitly whether it
  is a path or a registry name.

---

## 1. The taskmgr home

Per-user state lives under the **home**: `~/.taskmgr/` by default, or `$TASKMGR_HOME`
(an absolute path) if set. It holds `config.yaml` (§2) and — when `central_root` is the
home — `mapping.yaml` and the `stores/` directory of central stores (§3).

The engine ships **built-in defaults** for everything in §2, so a missing home or
`config.yaml` is not an error — the defaults apply. The read path never writes; only a
write command creates the home or `config.yaml`. The one exception is the publish
schedule: on a machine set up with `taskmgr sync init`, `CheckPublish` writes
`.publish.attempt` (§3) after any command, a read included, and `taskmgr` then starts a
sync ([CLI-SPEC](CLI-SPEC.md) §2.5). This keeps reads side-effect-free
(ARCHITECTURE-SPEC §6, TASK-STORAGE-SPEC §7) and avoids two first-runs racing to create the home.

---

## 2. Global config — `config.yaml`

One YAML document at `<home>/config.yaml`:

```yaml
version: 1
central_root: ~/.taskmgr   # registry + central stores live here; ~ expands

hook_timeout: 2s           # fallback limit for a store that sets none
use:                       # hook packages applied to every store on this machine
  - name: doc-policy       # <home>/packages/<repo>/doc-policy
machine_id: laptop         # this machine's name to `taskmgr sync`; default: the hostname
sync_interval: 2h          # CheckPublish asks for a publish this long after the last attempt; 0: never
sync_warn_after: 24h       # CheckPublish reports stale when the last successful publish is older; 0: never
```

| Field | Required | Notes |
|---|---|---|
| `version` | no | Schema version; defaults to `1`. |
| `central_root` | no | Directory holding the registry and central stores. A leading `~` is the user's home directory, not the taskmgr home; a relative value resolves against the taskmgr home. Defaults to the taskmgr home. Versions up to v0.18 read `~` as the taskmgr home: where the registry is only at that place, every use of the central stores fails and names both directories. |
| `hook_timeout` | no | Fallback per-hook wall-clock limit for a store that sets none ([HOOK-SPEC](HOOK-SPEC.md) §3.1). A store's own value wins. |
| `use` | no | Hook packages applied to **every** store on this machine, running before the store's own. Entry schema in [HOOK-SPEC](HOOK-SPEC.md) §3.5; a `path` entry resolves against the home and stays inside it. |
| `machine_id` | no | This machine's name to `taskmgr sync`, which publishes the central stores on the branch `machine/<machine_id>` ([CLI-SPEC](CLI-SPEC.md) §2.5). Defaults to one derived from the hostname (below). |
| `sync_interval` | no | How long after the later of the last attempt and the last successful publish `CheckPublish` reports `Start` ([SDK-SPEC](SDK-SPEC.md) §8); what `taskmgr` does with it is [CLI-SPEC](CLI-SPEC.md) §2.5. A Go duration; `0` turns it off. Defaults to `2h`. |
| `sync_warn_after` | no | How old the last successful publish may get before `CheckPublish` reports `Stale` ([SDK-SPEC](SDK-SPEC.md) §8); what `taskmgr` does with it is [CLI-SPEC](CLI-SPEC.md) §2.5. A Go duration; `0` turns it off. Defaults to `24h`. |

**Machine ID.** A set `machine_id` and a derived one obey one grammar:
`^[a-z0-9][a-z0-9-]{0,62}$` — lowercase letters, digits and `-`, a leading letter or
digit, at most 63 characters. It is used unescaped as a git ref component and as the
local part of the commit e-mail, and the grammar is what makes both safe. The engine
enforces it: a write of the per-user config that introduces a value outside it is refused
with a validation error naming the key, before anything is written, and a hand-edited one
is refused where the machine ID is read — by the publish calls, before they create or run
anything ([SDK-SPEC](SDK-SPEC.md) §2, §8).

When `machine_id` is unset, the ID is derived from the hostname: lowercased, cut at the
first `.`, every character outside `[a-z0-9-]` replaced by `-`, and leading and trailing
`-` trimmed — `Hans-Laptop.local` becomes `hans-laptop`. A result that is empty or still
fails the grammar is an error telling the user to set `machine_id`. The default is a
convenience, not an identity: two machines with one hostname derive one ID, and the
first sync after the second is set up reports the clash (CLI-SPEC §2.5).

`<home>/packages` holds the installed **package repositories**, one directory each, and a
repository's own top-level directories are the packages it provides. A `name` entry in
either config file resolves to `<home>/packages/<repo>/<name>` for whichever repository
provides that name ([HOOK-SPEC](HOOK-SPEC.md) §3.5). `taskmgr package repo add` clones a
repository into place and `package repo rm` deletes one; taskmgr writes nothing else there
([CLI-SPEC](CLI-SPEC.md) §2.4).

`config.yaml` always lives in the home, even when `central_root` points elsewhere.
Unknown keys are ignored; a corrupt (unparseable) file is a hard error. The withdrawn
`hooks:` key is the exception among unknown keys: it fails every mutation on the machine
until the block is removed, rather than being ignored, because ignoring it runs every
store with the gates it declares silently absent ([HOOK-SPEC](HOOK-SPEC.md) §3.4).

`hook_timeout` and `use` are read on the first write, never on a read; a defect here
fails mutations in every store on the machine ([HOOK-SPEC](HOOK-SPEC.md) §3.4).

**Config lock.** Writes to this file are serialized by an advisory `flock` on
`<home>/.config.lock`, and the read that a change is computed from happens inside
it. It is a separate file from the registry's `<central_root>/.lock` (§3): the two
guard different documents, and the home and the central root are the same directory
only by default.

This file is machine-local; which `use:` list a package belongs in is
[HOOK-SPEC](HOOK-SPEC.md) §3.5.

---

## 3. Central root & registry — `mapping.yaml`

The **central root** (default = the home) is a plain directory — **not a store**. It
holds the registry, its advisory locks (below), and a `stores/` directory with one
subfolder per central store; each subfolder is a complete, ordinary store per
TASK-STORAGE-SPEC (own `config.yaml`, prefix, hot files, `comments/`, `closed/`). The
dedicated `stores/` directory keeps store names in their own namespace, so a store can
never collide with the central root's own files (`config.yaml`, `mapping.yaml`,
`.publish.state`, `.publish.attempt`, and the three lock files). Because a central store is an ordinary
store, relocating one is a plain folder move plus a registry edit (§5).

```
~/.taskmgr/
├── config.yaml          # §2
├── .config.lock         # config.yaml write lock (§2)
├── mapping.yaml         # the registry (below)
├── .lock                # registry write lock (below)
├── .publish.lock        # advisory flock that runs one publish at a time (SDK-SPEC §8); holds its holder while held (below)
├── .publish.state       # what the last init or successful publish recorded (below)
├── .publish.attempt     # when CheckPublish last asked for a publish; its lock lets one caller of a burst ask (below)
└── stores/              # all central stores live here
    └── my-project/      # a central store — a complete, ordinary store
        ├── config.yaml
        ├── myp-3k9f2x.md
        ├── comments/
        └── closed/
```

`.publish.lock` is the one lock file with content. A publish that takes the lock writes,
in place, its process ID and the time it took the lock, in UTC, RFC 3339:

```
pid: 4711
since: 2026-11-13T14:02:00Z
```

A publish refused because the lock is held names them. The holder empties the file before
it releases the lock. The content is informative only: the lock, not the content, says
whether a publish runs, so stale content under a free lock — a holder killed before it
emptied the file — never refuses a publish on its own, and is overwritten by the next
holder. `PublishStatus` is the one other taker of the lock: over stale content it holds
the lock for one try and empties the content. A publish that starts during that try is
refused, and the refusal names the killed holder (SDK-SPEC §8).

`.publish.state` is YAML that `InitPublish` and every successful `Publish` write (behind
`taskmgr sync init` and `taskmgr sync`), under `.publish.lock`, and `PublishStatus`
reads (SDK-SPEC §8). Each key is left out while it has no value:

```
remote: https://github.com/me/tasks-mirror.git   # origin's URL, without its user and password
branch: machine/laptop                           # the branch the record is of
last_sync: 2026-11-13T14:02:07Z                  # UTC, whole seconds, when the last successful publish ended
commit: 4f0c3b9e8d…                              # HEAD after it
```

It sits outside `stores/`, so it is never published, and it is machine-local like the
registry. Deleting it loses only the status until the next sync.

`.publish.attempt` holds one line, the time `CheckPublish` last asked for a background
sync, in UTC, RFC 3339 (`2026-12-08T11:02:50Z`). `CheckPublish` writes it in place
while it holds a non-blocking `flock` on the same file, and reads it without the lock
when no sync is due (SDK-SPEC §8). Content that is not a time counts as no attempt.
It is machine-local and never published; deleting it costs one early background sync.

`stores/` may also be a git work tree: `taskmgr sync init` puts a `.git/` directory in it
(CLI-SPEC §2.5). It is not mistaken for a store, and no store can take its name.
Nothing lists `stores/`: every path into it is `stores/<store>` for a name the registry
holds, and the store-name grammar below admits no leading `.`. The same rule keeps the
`.incoming-<name>` staging directory of a move (§5) out of the namespace.

The registry is one YAML document at `<central_root>/mapping.yaml`:

```yaml
version: 1
stores:
  - path: ~/dev/my-project   # project this store tracks (friendly form allowed)
    store: my-project        # the store's subfolder name under stores/
```

- Every entry **maps to a path**; `path` and `store` are both required (there is no
  project-less entry). The store lives at `<central_root>/stores/<store>`.
- **`store` name grammar.** A single path segment matching `^[A-Za-z0-9][A-Za-z0-9._-]*$`,
  1–64 characters. The leading-alphanumeric rule excludes path separators, `.`, `..`,
  and hidden names; the length cap keeps it a sane directory name on every filesystem.
- `path` may use `~`, the user's home directory, or a relative form; it is canonicalized
  only at compare time (§4).
- Both keys are **unique** across entries: a duplicate canonical `path` is an error (a
  path can map to only one store), and a duplicate `store` name is an error (so
  `--store-name` selects exactly one entry).
- Creating, promoting or renaming a store **refuses a name that differs from a
  registered one only in case**. A launcher may lower-case a link's store name, and a
  link opens the exact name first (§4 step 1), so `Proj` beside `proj` would let a link
  to one open the other. A registry that already holds such a pair still loads: the rule
  guards new names, and renaming one of the pair clears it.
- A **missing** `mapping.yaml` means "no central stores" (not an error); a **corrupt**
  one is a hard error.

**Dangling vs. broken entries.**

- **Dangling** — the `store` subfolder does not exist at all. **Ignored** by resolution
  (§4) rather than failing the command, so an entry whose store is gone does not block the
  other stores. The one exception is an entry that a killed promote between two
  filesystems left, with the store set aside in the project (§5): resolution fails and
  names it.
- **Broken** — the subfolder exists but holds no `config.yaml`, so it is not a finished
  store. Resolution **reports** it, naming the folder and what is missing. Skipping it
  would treat a store whose config went missing as if the project had no store at all,
  while every issue file is still sitting there: the command fails with "no store", and
  the advice that comes with that — run `taskmgr init` — leads to `taskmgr init --local`,
  which creates a second, empty store
  beside the real one and splits the project's issues across the two.

A missing project `path` is neither: an entry whose project directory was deleted or
moved still matches and opens its central store. A subfolder with no registry entry is
simply unreachable until an entry is added (§5).

`--store-name` reports both faults, since the caller named something that does exist
in the registry — a broken store as above, and a dangling one as a directory that is
gone. The two messages stay distinct because the repairs are: restoring a folder, or
dropping the entry.

**A `stat` that fails is never dangling.** Only "no such file or directory" makes an
entry dangling. A permission error or an I/O failure says nothing about whether the
store is there, so it is reported as itself: enumeration labels the entry `broken` with
the failure as its detail, and resolution fails with it where the entry is the one named
by `--store-name` or the one that wins the match of §4 step 3. An entry that cannot be
read and does not own the working directory has no effect on resolution: failing there
would refuse every directory that has no local store for one store that tracks none of
them, and stop a front end that resolves at start-up before it reaches the listing that
names the fault. Reading a failed `stat` as "gone" labels intact stores `dangling` and
sends the reader to the one repair that deletes their registry entry.

**Enumeration** classifies without opening: `Stores` labels every entry `ok`,
`dangling` or `broken` from a `stat` (SDK-SPEC §1, surfaced by `store list`,
CLI-SPEC §2.1). The vocabulary is the one above, so a listing and a resolution never
disagree about an entry — a caller building a store switcher sees the entries that
will not open before it offers them.

Enumeration fails only when the registry cannot be loaded: the home does not resolve
(§1), or the global config (§2) or `mapping.yaml` is unreadable or corrupt. A store
directory it cannot read costs that one entry its `ok`, not the caller the whole list:
the other stores are intact and still open by name, and a listing that returned nothing
would hide exactly the names needed to reach them.

A *published* half-built store is not a state the tooling produces: a promote publishes
a whole store with one atomic rename (§5), so a broken folder means external interference or a store edited by hand.

**Registry lock.** Writes to `mapping.yaml` are serialized by an advisory `flock` on
`<central_root>/.lock` — an empty file whose only role is its lock state, mirroring a
store's `.tasks/.lock` (TASK-STORAGE-SPEC §4.5). The central root is not itself a store,
so it carries this separate lock for registry mutations. A publish holds it too while it
commits, so no store is created, moved in or renamed mid-commit (SDK-SPEC §8).

---

## 4. Store resolution

Map a working directory `W` (plus optional override) to one store, in order. `W` is the
caller-provided resolution origin — for the CLI, `--dir`/`-C` if given, else the cwd
(SDK: `ResolveOptions.WorkDir`) — and the **same** `W` drives every step below:

0. **Withdrawn overrides** — `TASKMGR_DIR` is **rejected**: if it is set to anything
   non-empty, resolution fails naming it. The withdrawn `--store-path` flag fails as an
   unknown flag. The variable is rejected, not ignored, because
   an exported variable has no unknown-flag error: a job that exports it would keep
   exiting 0 while writes land in whatever store walk-up finds.
1. **Explicit override** — `--store-name` opens `<central_root>/stores/<name>` via the
   registry (error if it has no entry). There is no path-based override: every store is
   reached through walk-up or the registry, so the project a store tracks is always
   known. A link names its store the same way (SDK: `ResolveLink`), with one difference:
   a name that matches no entry exactly takes the one entry whose name differs from it
   only in case, because a launcher may lower-case the part of a link after `://`
   (CLI-SPEC "Links"). It is an error when two entries do.
2. **Local walk-up** — from `W` upward, the first `.tasks/` found wins and
   resolution stops. This is why a local store always beats a central one.
3. **Central fallback** — no local store: canonicalize `W` and pick the registry entry
   whose canonical `path` is the **longest** ancestor-of-or-equal-to `W`; open its
   store. Dangling entries (§3) are skipped before the match; an entry whose folder
   cannot be read is not. The winning entry is then required to be a finished store: a
   broken or unreadable one is reported, not skipped past to a shorter ancestor — the
   entry that owns the directory is the one that answers for it.

   A store that another process is moving (§5) has no folder for a moment and looks
   dangling. So when a skipped entry has a longer matching `path` than the winner, or
   nothing else matches, resolution tries the registry lock (§3), which a move holds, and
   resolves again until the store is there or the lock is free. It does the same when the
   store it chose, `--store-name` included, is missing, unfinished or gone at the moment it
   is opened. After 500 ms it fails and says that the central stores are being changed: the
   holder may wait for a store whose pre-hook runs this very command, and an answer from a
   registry in motion could name the wrong store. Without the wait
   a command that runs during a rename would write to an ancestor's store. Where the lock
   cannot be taken, such as on a read-only central root, the first result stands. No other
   read takes a lock.
4. **None** → `ErrNoStore`.

**Canonicalization** (step 3): expand a leading `~`, make absolute (registry paths
against `central_root`, `W` against the working directory), resolve symlinks where the
path exists, then clean. Matching is ancestor/longest-prefix on **segment** boundaries
(so `/a/projectX` is not a child of `/a/project`), mirroring local walk-up.

---

## 5. Creation & relocation

- **Create central** — create `<central_root>/stores/<store>` as an ordinary store
  **and** add its registry entry in one step (the `init` command, CLI-SPEC §2). This is
  the default: only a registered store has a name, and a link names its store by it.
  The project directory must exist, as for a re-link: a typo would leave an entry that
  points at nothing and holds the name.
- **Create local** — a `.tasks/` store in the project tree; no registry
  (`init --local`).
- **Promote local → central** — move an existing `<project>/.tasks` to
  `<central_root>/stores/<store>` and register it (`store move --central`, CLI-SPEC §2.1).
  The store moves whole, `config.yaml` included, so its prefix and `use:` list survive
  and existing IDs stay valid. A package held by path under `.tasks/packages/` moves with
  the tree and keeps working: its hooks' relative `argv[0]` resolves against the package's
  new location (HOOK-SPEC §3.6). The working directory is still the project root, which
  the promote does not change, so a path a hook builds at run time is the one thing to
  check by hand.
  The **registry entry is written before the files move**, so a promote that dies in
  between leaves a dangling entry plus the local store, which still exists and still wins
  step 2 — the project keeps working. Between two filesystems there is one moment where
  that does not hold ("A killed promote" below). The reverse
  order would leave a store nothing points at. If the move *returns an error* the entry
  is rolled back, so the command can simply be run again; only a hard kill leaves the
  entry behind.
  The **files are published by one atomic rename**: of `.tasks` itself on one filesystem,
  of a finished copy between two (below). The entry is already live, so a store that
  appeared a piece at a time would be resolved, and written to, half-copied.
  A `.tasks` that is a symbolic link is refused: a rename moves the link and leaves the
  store where it is. A store that does not open is refused too, before anything is written.
  So is a project below another local store: that store would win resolution (§4) once
  `.tasks` is gone, and the promoted one would not answer in its own project.
- **Rename a central store** — rename the subfolder under `stores/` and update the
  entry's `store` field (`store move --rename`). Always within one filesystem, so the
  folder move is a plain rename. The folder moves first; if the registry write fails
  the folder is moved back, leaving the untouched entry still pointing at it. A folder
  that cannot be moved back keeps the new name, and the entry follows it.
- **Re-link a moved project** — update an entry's `path` to the project's new location
  (`store move --relink`). A pure registry edit, held to the same checks as the writers
  that create entries. It refuses when the store subfolder is not a **finished** store —
  the same test resolution applies (§3), not merely "is a directory", or relink would
  report success on an entry the very next command skips — when the new project path
  does not exist (canonicalization (§4) falls back to the lexical form for a path that
  is not there, so an unchecked typo would point a live entry at nothing), and when
  another entry already claims the project. That last check matches on **both** the raw
  and the symlink-resolved path, exactly as entry creation does: entries are only ever
  compared lexically, so matching the resolved form alone would let a project registered
  before its path became a symlink be claimed a second time, and the duplicate would be
  invisible to the registry's own lexical dedup.
- **Unlink** — dropping an entry has no dedicated verb; the registry is one short YAML
  file the user can hand-edit.

**Cross-filesystem moves.** No rename crosses filesystems, so a promote then runs these
steps, holding the store's write lock and the registry lock:

1. Copy the store to `.incoming-<name>` beside the destination, a name the store-name
   grammar (§3) rejects. The copy is strict: an entry that is neither a directory nor a
   regular file aborts it.
2. Rename `.tasks` to `.tasks.moved`. From here no writer finds the old store.
3. Rename the copy to its final name.
4. Delete `.tasks.moved`.

A failure in steps 1 to 3 removes the copy, puts `.tasks` back and rolls the entry back, so
the command can be run again. Where `.tasks` cannot be put back, the entry and both copies
stay, and the project is in the state of a promote killed between steps 2 and 3 (below), or
after step 3 when the copy already has its final name. The move is complete after step 3. When step 4 cannot delete
every old file, the promote succeeds and logs `store_move_leftover` at warn with the path.
Deleting the source in place was rejected: a deletion that stops half-way leaves no whole
store in the project, and it unlinks the lock file while a writer can still arrive.

Step 2 needs a directory that can be renamed in place. An overlay filesystem refuses that
for a `.tasks` that comes from a lower layer, such as a container image; the promote then
fails and leaves the store as it was.

**A killed promote.** The entry is written first, so it stays behind. The next promote of
the same project to the same name replaces an entry that has no folder.

- Killed in step 1, the local store is still in use. The next promote refuses an
  `.incoming-<name>` that is already there, and names it. It never deletes it: a version
  that deleted the source first can have left it as the only complete copy of a store.
- Killed between steps 2 and 3, the project has two whole copies and no store under a name
  that resolution reads. Where that entry decides (§4) and both copies are there,
  resolution fails with an error that names them and the way back, not with `ErrNoStore`, whose advice, `taskmgr init`,
  would hide them.

**Prefix.** A store's ID prefix is `--prefix` if given, else derived from the project
directory name (lowercased, non-alphanumerics stripped, leading digits removed,
truncated to 8 characters), else `task`. Prefixes are **per project** — there is
deliberately no global default prefix, so two projects never share a prefix by accident.

Every registry write is atomic (TASK-STORAGE-SPEC §7) and runs under the registry lock
(§3).
