# Task Storage Specification

This document specifies the **on-disk storage format**: the directory layout, the
format and schema of every file type, and the invariants every file must satisfy.

---

## 1. Principles

1. **Human-readable, diff-friendly.** Every file is UTF-8 text a person can read
   and a reviewer can diff line by line. Formats are chosen so that ordinary
   content (pasted terminal output, code fences) never degrades into escaped
   one-liners.
2. **Self-describing files.** A task file carries its own canonical ID and all of
   its outgoing relationships. Moving or copying a file never makes it ambiguous.

The engine-wide invariants this format serves — one writer, derived inverse edges,
the hot/cold partition — are [ARCHITECTURE-SPEC.md](ARCHITECTURE-SPEC.md) §7. No
database and no index file exist
([decision 0001](../decisions/0001-a-store-is-plain-text-files-with-no-database.md)).

---

## 2. Directory layout

The store is a single directory holding **exactly one project's** issues directly;
there is no enclosing workspace and no project subdirectories *within* a store. By
default it is a `.tasks/` directory committed alongside the project it tracks — the
common case, **one tracker per repository**. A store may instead live **detached**
from its project, under a per-user central root, and be located by a registry that
maps the project path to it; that arrangement (the global config, the central root,
and the resolution rule) is specified in [CONFIG-SPEC.md](CONFIG-SPEC.md). The
on-disk format below is identical either way — a central store is byte-for-byte an
ordinary store — which is what makes relocating one a plain folder move.

```
.tasks/                          # store root (one project, committed with the repo)
├── config.yaml                  # project config (carries the ID prefix)
├── .lock                        # advisory write lock (not an issue)
├── proj-3k9f2x.md               # an active task file (filename == canonical ID)
├── proj-8mq04b.md
├── comments/                    # comment sidecars for ALL issues, open or closed
│   ├── proj-3k9f2x.yml          #   (cold; never parsed by the hot scan)
│   ├── proj-8mq04b.yml
│   └── proj-w1e7hd.yml          #   a closed issue keeps its sidecar here
├── content/                     # body sidecars for issues whose body overflowed
│   └── proj-8mq04b              #   (§4.6; no extension; never read by the hot scan)
├── closed/                      # closed task files (cold, immutable)
│   └── proj-w1e7hd.md
└── packages/                    # optional: hook packages committed with the store (§4.1)
```

Rules:

- The ID prefix comes from `config.yaml`, not from the directory name (which is
  `.tasks` for a local store, or the store's subfolder name under a central root —
  see [CONFIG-SPEC.md](CONFIG-SPEC.md)).
- The **hot set** is the store's top level: the `*.md` task files of non-closed
  issues. `closed/`, `comments/` and `content/` are subdirectories and are
  excluded from the hot scan by construction (the scan ignores subdirectories).
- The hot scan reads each `*.md` **in full**, so the cost of "list the active
  work" is the total size of those files, not merely their count. §4.6 is what
  bounds it: no file in the hot directory exceeds ~64 KiB, whatever a caller
  pastes into an issue.
- A reader resolving a single issue or a reference may descend into `closed/`; the
  bulk "list active work" path never does.

---

## 3. Identifiers

- **Format:** `<prefix>-<token>`, e.g. `proj-3k9f2x`. `token` is a random base36
  string (`[0-9a-z]`), 6 characters by default. Legacy sequential IDs
  (`<prefix>-0042`, zero-padded decimal) created under the previous scheme
  remain valid and resolvable.
- **Full pattern:** `^[a-z][a-z0-9]*-[0-9a-z]+$`, max length 64.
- **Prefix:** matches `^[a-z][a-z0-9]*$`, max length 32; declared in
  `config.yaml`. Every issue ID in the store shares it. The bound keeps every
  allocated ID (`prefix` + `-` + a 6-char token) within the 64-char maximum.
- **Canonical and stable.** An ID never changes. It appears in three places that
  must agree: the filename (`proj-3k9f2x.md`), the frontmatter `id` field, and any
  references to it from other issues.
- **Checked on read, not only on write.** A file whose frontmatter `id` does not
  match the grammar is **rejected at parse time**; it is not loaded, indexed, or
  addressable. The store turns an ID directly into filesystem paths — the `.md`
  in either partition, `comments/<id>`, `content/<id>` (§4.6 rule 3) — and the
  grammar admits neither a path separator nor a dot, so a validated ID cannot
  address anything outside its store. `.tasks/` is git-tracked, which puts the
  frontmatter within reach of a hand edit or a pull request, so this is the check
  that makes the derived-path guarantee real.
- **Checked on lookup.** An ID a caller supplies to look an issue up is held to
  the same grammar before it becomes a path. A value outside it names no issue
  and is *not found*; it is never joined onto a store directory. Unchecked,
  `../<id>` reaches the hot file through `closed/`, so an open issue reads as
  closed, and `closed/<id>` reaches the closed file through the hot directory,
  so a closed issue is edited in place (§5).
- **Allocation:** a random base36 token. Existing IDs are scanned across **all
  partitions of the store** — the hot directory **and** `closed/` — and used to
  reject duplicates, regenerating on a collision. There is no counter file and no
  high-water scan
  ([decision 0005](../decisions/0005-an-issue-id-is-a-random-token-with-no-counter.md)).
  A caller may also supply an explicit ID (import/migration) provided it matches
  this grammar, carries the prefix, and is not already in use.

Hierarchy is expressed by the `parent` **field**, not by the ID. IDs are flat;
an epic is just an issue that others name as `parent`.

---

## 4. File types

Six file types exist.

### 4.1 Store root

| | |
|---|---|
| **Path** | `.tasks/` |
| **Role** | Marker directory that anchors store discovery and holds the project. |
| **Contents** | `config.yaml`, `.lock`, the active `*.md` task files, and the `comments/`, `content/` and `closed/` subdirectories. A store may also hold `packages/`, described below. |

`packages/` holds hook packages committed with the store, which a `use:` entry reaches by
path (§4.2). The engine neither creates nor reads it as store data: it is a directory the
project puts there, whose format is [HOOK-SPEC.md](HOOK-SPEC.md) §3.6, and it sits inside
`.tasks/` so that a package travels with the store — `store move --central` moves the tree
whole, executable bits included ([CONFIG-SPEC.md](CONFIG-SPEC.md) §5).

A directory the engine does not know is ignored rather than rejected, exactly as an
unknown key in `config.yaml` is: a listing reads the root's `*.md` files and nothing else.

### 4.2 Project config — `config.yaml`

| | |
|---|---|
| **Path** | `.tasks/config.yaml` |
| **Role** | Store configuration. Exactly one. |
| **Format** | A single YAML document. |

```yaml
prefix: proj

hook_timeout: 2s          # optional; max runtime for any single hook (HOOK-SPEC §3.1)
use:                      # optional; the hook packages this store takes its gates from
  - name: doc-policy      # found in a package repository under <taskmgr home>/packages/ (HOOK-SPEC §3.5)
  - path: packages/repo-policy   # relative to .tasks/
```

| Field | Type | Required | Notes |
|---|---|---|---|
| `prefix` | string | yes | `^[a-z][a-z0-9]*$`, max length 32. The ID prefix for every issue in the store. |
| `hook_timeout` | duration | no | Store-wide per-hook wall-clock limit (Go duration; unset means the per-user `hook_timeout`, else `2s`; `0` disables). See [HOOK-SPEC.md](HOOK-SPEC.md) §3.1. |
| `use` | list | no | The hook packages this store uses; entry schema in [HOOK-SPEC.md](HOOK-SPEC.md) §3.5, package format in §3.6. |

Unknown keys must be ignored by readers, never rejected. The `use` list and
`hook_timeout` are read when the store is opened for a write ([HOOK-SPEC.md](HOOK-SPEC.md) §3.4).

Hooks are never declared here. A `hooks:` key is the one unknown key that is not
ignored: it fails every mutation ([HOOK-SPEC.md](HOOK-SPEC.md) §3.4). The `use` chain is [HOOK-SPEC.md](HOOK-SPEC.md) §3.5.

`prefix` is **immutable**: it is part of every issue ID, every filename, and every
stored reference (§3), so it is fixed at `init`. `hook_timeout` and `use` are editable
(front ends: [CLI-SPEC.md](CLI-SPEC.md) §2.2–§2.3).

### 4.3 Task file — `<id>.md`

| | |
|---|---|
| **Path** | `.tasks/<id>.md` (active) or `.tasks/closed/<id>.md` (closed) |
| **Role** | The unit of storage: exactly one issue per file. |
| **Format** | A `---`-fenced YAML frontmatter block, then the markdown body. |

```markdown
---
id: proj-3k9f2x
title: Fix drill navigation
status: in_progress
type: bug
priority: 1
assignee: hans
creator: hans
agent: claude-code
session: 81735307-43f7-458b-a4c5-fe1602ffc6d6
labels: [area:details, triage:fix-as-is]
parent: proj-8mq04b
blocked_by: [proj-w1e7hd]
related: [proj-p52otu]
created: 2026-06-01T10:00:00Z
updated: 2026-06-04T09:00:00Z
---

## Description
Drilling a related issue should navigate fully, not just update the rail.
```

**Frontmatter schema** (field order is normative — writers emit in this order):

| Field | Type | Required | Emitted when |
|---|---|---|---|
| `id` | string | yes | always |
| `title` | string | yes | always |
| `status` | enum | yes | always |
| `type` | enum | yes | always |
| `priority` | int | yes | always |
| `assignee` | string | no | non-empty |
| `creator` | string | no | non-empty |
| `agent` | string | no | non-empty |
| `session` | string | no | non-empty |
| `labels` | [string] | no | non-empty |
| `parent` | string | no | non-empty |
| `blocked_by` | [string] | no | non-empty |
| `related` | [string] | no | non-empty |
| `created` | timestamp | yes | always |
| `updated` | timestamp | yes | always |
| `closed` | timestamp | no | status is `closed` |
| `close_reason` | string | no | status is `closed` and a reason was given |
| `body_external` | bool | no | the body lives in the content sidecar (§4.6) |

**Field constraints** (rejected before any byte is written):

| Field | Constraint |
|---|---|
| `id` | `^[a-z][a-z0-9]*-[0-9a-z]+$`, max 64; equals the filename stem. A file that holds another id fails every read of it, a scan included, as one that does not parse does: a write takes its path from `id`, so a change to a copied file would overwrite the original, and a scan would answer for the original from the copy. |
| `title` | 1–200 chars after trim; single line (no `LF`); no control characters. |
| `status` | exactly one of `open`, `in_progress`, `blocked`, `deferred`, `closed`. |
| `type` | exactly one of `task`, `bug`, `feature`, `epic`, `chore`, `doc`. |
| `priority` | integer `0`–`4` (0 = critical … 4 = trivial); default `2`. |
| `assignee` | 0–128 chars; single line; no control characters. |
| `creator` | 0–128 chars; single line; no control characters. Set at creation; not editable afterward. |
| `agent` | 0–128 chars; single line; no control characters. Set at creation; not editable afterward. |
| `session` | 0–128 chars; single line; no control characters. Set at creation; not editable afterward. |
| `labels` | 0–64 items; each 1–64 chars matching `^[a-z0-9][a-z0-9:._/-]*$`; unique. |
| `parent` | a valid ID (§3); must reference an existing issue; not self; no cycles. |
| `blocked_by` | 0–256 items; each a valid ID; unique; no self; no cycles. |
| `related` | 0–256 items; each a valid ID; unique; no self. |
| `created` / `updated` / `closed` | `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$` (§6). The year has four digits after the conversion to UTC; the same holds for a comment's `created`. |
| `close_reason` | 0–4096 chars; may be multi-line (block scalar). Trailing U+0085, U+2028 and U+2029 are dropped (§4.4 rule 4). |
| `body_external` | bool; omitted when false. Written by the store only (§4.6); never set by a caller. |
| body (description) | Unbounded, but **at most 65536 bytes are stored in this file** — beyond that it moves to the content sidecar (§4.6). Verbatim markdown; trimmed of leading/trailing blank lines only. |

- **Body.** Everything after the closing `---` is the issue's free-form markdown
  description, stored **verbatim**. Because it is the body and not a YAML scalar,
  it is immune to YAML escaping — code fences, tables, and trailing whitespace
  survive unchanged. A body over the inline cap is not in this file at all; see
  §4.6.
- **`type: doc`.** A document — a design page, a session note, a handover, a
  review — is an ordinary issue whose type is `doc`. It shares the ID namespace,
  the commands, and the lifecycle of every other issue. It differs in exactly one
  way: it is not work, so it never appears as ready or blocked (§9). Its
  `status`, `priority` and `assignee` are therefore carried but carry no meaning.
  Which *kind* of document it is belongs in labels (`kind:design`,
  `kind:session`, `kind:handover`, `kind:review`), not in the type enum, so a new
  kind costs no schema change.
- **Agent provenance — `agent` and `session`.** `creator` says who the issue is
  attributed to; these two say what filed it on that person's behalf. `agent` is a
  slug naming the coding agent (`claude-code`, `gemini-cli`, …) and `session` is
  that agent's own session identifier. Both are absent when a person filed the
  issue directly, and both are provenance like `creator`: written once at creation,
  never editable, so no later write can restate how the issue came to exist.

  They are separate fields rather than a decorated `creator` because `creator` is an
  **identity** that `creator == "hans"` has to keep matching. Folding an agent name
  or a session id into it would silently break every filter over the people in a
  store, which is the field's whole job.

  A `session` is an **opaque handle, local to the machine that produced it**: there
  it resolves to that agent's transcript, and elsewhere it identifies nothing. It is
  therefore never a key to anything, and a store carried between machines keeps the
  value without keeping its meaning. Values are not validated against any harness's
  format — a session id is whatever its agent publishes.

  The values are recorded, never inferred by the store. What detects a harness is
  the front end ([CLI-SPEC.md](CLI-SPEC.md) §1.1), so an SDK caller and an import
  write the provenance they were handed rather than the environment they ran in.

- **No `comments` in frontmatter.** Comments live in the sidecar (§4.4). This keeps
  task files small so the hot scan stays cheap.

### 4.4 Comment sidecar — `comments/<id>.yml`

| | |
|---|---|
| **Path** | `.tasks/comments/<id>.yml` |
| **Role** | The append-only comment log for one issue. Created lazily on first comment. |
| **Format** | A **multi-document YAML stream**: one document per comment, in chronological order, separated by `---`. |

````yaml
---
id: k7m2p9qx
author: hans
agent: claude-code
session: 81735307-43f7-458b-a4c5-fe1602ffc6d6
created: 2026-06-04T15:22:37Z
body: |
  ## Verified on live tenant
  Ran the content-only update; server preserved the name.

  ```
  $ dtctl update notebook 6a957de1 --content @body.json
  200 OK
  ```
---
id: b3n8t1wz
author: hans
created: 2026-06-05T09:00:00Z
body: short follow-up note
---
id: q5f4r0hd
author: hans
created: 2026-06-05T10:00:00Z
replaces: k7m2p9qx
body: |
  Correction: the server returned 200 but also bumped the version to 2.
---
id: w9c2k5te
author: hans
created: 2026-06-05T11:00:00Z
replaces: b3n8t1wz
deleted: true
````

**Per-comment document schema:**

| Field | Type | Required | Constraint |
|---|---|---|---|
| `id` | string | yes | A short token, `^[0-9a-z]{8}$`. On an ordinary append it is random and self-assigned **without reading the stream**: the ~36⁸ keyspace makes per-issue collisions negligible, so parallel branches never clash. The legacy-inline migration is the one exception — it derives the id from the comment and reads the stream, so a retry is idempotent (rule 7). Identifies the comment; ordering comes from position, not the id. |
| `author` | string | no | 0–128 chars; single line; no control characters. |
| `agent` | string | no | 0–128 chars; single line; no control characters. The coding agent that wrote this document, if any (§4.3). |
| `session` | string | no | 0–128 chars; single line; no control characters. That agent's session identifier. |
| `created` | timestamp | yes | `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$` (§6). |
| `replaces` | string | no | The `id` of an earlier comment (one appearing earlier in the stream) in the same issue that this document supersedes — used for both edits and deletes. |
| `deleted` | bool | no | When `true`, this document is a tombstone that retracts the comment named by `replaces`; `body` is then omitted. |
| `body` | string | cond. | Required unless `deleted: true`. 1–65536 bytes; markdown; sanitized (rule 4); rendered as a block scalar. |

**Format rules — these are load-bearing:**

1. **Append-only.** Every change — a new comment, an edit, or a delete — is a new
   document appended to the stream (`---\n` + the document). Existing documents are
   never rewritten; the sidecar is grown by append (§6). Appending does not touch
   the task file. An append starts a new line when the file does not end in one, and one
   that fails cuts the file back to the size it had.
2. **Identity & ordering.** A comment's `id` is an opaque, stable handle; it
   carries no ordering. Documents are stored in chronological **append order**, so
   position — not the id — gives sequence.
3. **Editing and deleting are append-with-`replaces`.** Comments are never changed
   in place. To revise a comment, append a new document whose `replaces` names the
   target's `id`. To delete one, append a tombstone — `replaces` the target with
   `deleted: true` and no `body`. The original always stays in the log (full history
   is preserved); a reader resolves each `replaces` chain to its newest document and
   renders that as effective — the comment's current text, or nothing if the newest
   is a tombstone — treating superseded documents as history. `replaces` chains are
   allowed (an edit of an edit, or a delete of an edit). If two documents `replaces`
   the **same** id (e.g. concurrent edits merged from two branches), the one
   appearing later in the stream wins — position gives sequence (rule 2).
4. **Body sanitization is mandatory.** Before serialization the writer must
   normalize each body: convert CRLF/CR to LF, and strip trailing whitespace from
   every line, the Unicode line breaks U+0085, U+2028 and U+2029 included: a block scalar
   that ends in one joins the next `---` to its last line. This forces YAML to emit a readable block scalar (`body: |`)
   instead of a double-quoted, `\n`-escaped one-liner. A writer **must not** emit a
   body that round-trips as a double-quoted scalar.
   - Trade-off: sanitization drops trailing whitespace, so markdown "two trailing
     spaces = hard line break" is not preserved. This is acceptable for comments.
5. **A literal `---` inside a body is safe.** Block-scalar content is indented
   under `body:`, so a `---` line in a comment is body text, never a document
   separator. The decoder splits only on `---` at column 0. It reads CRLF line endings,
   which a checkout with `core.autocrlf` writes, as LF.
6. **Sidecars survive close.** A closed issue's comment sidecar remains
   append-only — post-close verification notes are a real and supported pattern.
   Where each file lives on close is §5.

7. **Migrating inline comments is idempotent.** A pre-sidecar task file carried
   its comments inline in the frontmatter. The first write to such an issue, a comment
   write or any other, moves them: it appends each one to the sidecar, then rewrites the
   `.md` without the inline list. Those two halves are **separately durable and have
   no barrier between them** — the sidecar grows by append (rule 1) and the
   `.md` by temp-file + rename (§6) — so an interruption between them leaves the
   sidecar migrated while the `.md` still holds the inline list, and the next
   write migrates again.

   The migration must therefore be repeatable without duplicating anything:

   - The id of a migrated comment is **derived from that comment** — its author,
     timestamp, body, and its position in the inline list — so every attempt
     assigns the same id to the same comment. Position is part of the
     derivation, so two inline comments identical in every field still migrate
     to distinct ids and both survive.
   - Before appending, the migration **reads the sidecar** and skips any id it
     already holds. This is the sole read-before-append in the format.

   Deriving the id alone is not enough: a repeated append of the same id would
   resolve to one comment for a reader, but would still grow the sidecar on
   every attempt. Both halves are required.

8. **Provenance is per document, not per comment.** `author`, `agent` and
   `session` describe the document they appear on, so a revision or a tombstone
   records whoever wrote *it* — not whoever wrote the comment it replaces. A
   comment written by a person and deleted by an agent says exactly that, and the
   original keeps its own attribution in the history either way.

   A comment migrated from the inline format (rule 7) carries neither field: that
   format had nowhere to record them, and inventing a value would make the
   migration's output depend on the machine that happened to run it — which would
   also break the derived id it needs to stay idempotent.

### 4.5 Lock file — `.lock`

| | |
|---|---|
| **Path** | `.tasks/.lock` |
| **Role** | Advisory exclusive write lock for the store (§7). Every write takes its `flock`, comment appends included. Not an issue; never parsed. |
| **Format** | Empty; only its `flock` state matters. |

A writer takes a `flock` on the store directory first, then the one on `.lock`, and holds
both. In a local store `.lock` is an untracked file, so `git clean -fd` deletes it while a
writer holds it, and the next writer would lock a new file. The directory cannot be
deleted that way. After the wait the writer checks that the store's path still names the
directory it locked; when the store was moved meanwhile, the write fails with
`ErrStoreMoved` ([SDK-SPEC](SDK-SPEC.md) §6) and writes nothing. The lock on `.lock` stays,
for a version that takes only that one and for a filesystem that cannot lock a directory, such as NFS.

### 4.6 Content sidecar — `content/<id>`

| | |
|---|---|
| **Path** | `.tasks/content/<id>` (no extension) |
| **Role** | Holds an issue's body when it is too large to keep in the `.md`. Created lazily on the first write that overflows. |
| **Format** | The body verbatim, exactly as it would have appeared after the closing `---`. Not YAML, not framed, no header. |

An issue body over **65536 bytes** (`MaxInlineBody`) is written here instead of
into the task file, and the task file records `body_external: true` with an empty
body. This applies to **every issue type**, not only `doc`.

> **Why.** The hot scan reads whole files (§2). Without a ceiling, one pasted log
> or one generated HTML page makes every `list`, `ready` and `search` in the store
> pay for it forever. Overflow makes "no hot file exceeds ~64 KiB" an invariant of
> the format rather than a matter of discipline.

**Rules:**

1. **The flag is authoritative, not the file's existence.** A reader consults
   `body_external`: when false the body is the `.md`'s own, and any file at
   `content/<id>` is ignored entirely; when true the body is the sidecar's. This
   is load-bearing — see rule 4.
2. **Hysteresis.** A body splits out when it exceeds 65536 bytes, and returns
   inline only once it drops below **32768** bytes; between the two watermarks
   the current layout is kept. Without the gap, an issue hovering at the cap
   would change layout on every edit, and each change moves the whole body
   between two files — a maximal diff in both directions.
3. **The path is derived, never stored.** It is always `content/` + the issue ID,
   with no extension. The ID reaching it is checked against the grammar at parse
   and at lookup (§3), and the grammar contains no path separator. The trade-off is
   accepted: the format does not record whether the bytes are HTML, markdown or a
   log, and a reader that needs to know must be told by convention (e.g. a
   `format:html` label) or sniff.
4. **Write order is the crash contract.** A write touches two files and is *not*
   a single transaction. The `.md` is therefore written **last on a split** (after
   the sidecar) and **first on a join** (before the sidecar is removed). Either
   way a crash between the two leaves the `.md` and the body it names in
   agreement, and a sidecar nothing points at is inert garbage — never a silent
   override that resurrects an older body. Orphans are tolerated; nothing
   collects them.
   - **A body already in the sidecar is never overwritten in place.** When the
     body was *already* external the new bytes are written to a staging file and
     renamed over the sidecar only after the `.md` has landed. Overwriting first
     commits the new body even when the `.md` write fails: the caller is told the
     mutation failed — an error, and no post-hooks — while the next read already
     returns the new body under the old frontmatter. Staging keeps the previous
     body readable until the mutation is real.
   - **A failed stale-sidecar removal does not fail the write.** On a join the
     removal happens after the `.md` is committed, so the mutation has already
     landed; reporting an error there would report a committed write as failed.
     The leftover is inert by rule 1.
   - Residual, accepted: a crash between the `.md` and the rename can leave the
     new frontmatter beside the *previous* body. Nothing is lost and nothing is
     reported backwards; the alternative is a journal.
5. **Comments never overflow.** A comment body is capped at 65536 bytes and
   rejected above it (§10). One sidecar holds an issue's whole comment stream, so
   an unbounded comment would be re-parsed on every read of every comment on that
   issue, and an overflowing one would need a per-comment file whose lifetime had
   to track edits and tombstones. Content that large belongs in a `doc` issue,
   `related` to this one.

---

## 5. Lifecycle, partitions, and immutability

An issue is **active** while its file lives in the store's hot directory and
**closed** once it lives in `closed/`.

- **Every non-closed status** (`open`, `in_progress`, `blocked`, `deferred`) is
  active; its file is mutable and sits in the hot directory.
- **Closing** an issue: set `status: closed`, set the `closed` timestamp (and
  `close_reason` if given), bump `updated`, then **move** the task `.md` into
  `closed/`. Both sidecars stay where they are — the comment sidecar in
  `comments/` and the content sidecar in `content/` — because only the task file
  moves, so no sidecar path ever changes. The move is a git rename — history is
  preserved.
- **Closed files are immutable in place.** While a file resides in `closed/`, no
  in-place write to it is allowed. This covers its content sidecar as well as the
  `.md`. The exceptions are its append-only comment sidecar (§4.4 rule 6) and the
  one-time inline-comment migration (§4.4 rule 7), which rewrites the `.md` where it
  lies. Reopening is **not** an in-place edit: it moves the file out of
  `closed/` first, then edits it in the hot directory (see below).
- **Reopening** moves the file back to the hot directory, clears `closed` /
  `close_reason`, sets `status: open`, bumps `updated`, and re-enables writes.
- **`status: closed` in the hot directory** is what a hand edit leaves, or a close that
  stopped before its move. Such an issue counts as closed. Reopening it changes the file
  where it lies and removes a copy that the close left in `closed/`, and closing it moves
  it and sets a missing `closed`.

> **Why partition at all**, and why on open against closed only, is
> [decision 0004](../decisions/0004-a-store-partitions-issues-into-open-and-closed-only.md).

---

## 6. Encoding conventions

- **Charset:** UTF-8, LF line endings. A leading UTF-8 BOM is tolerated on read,
  never written.
- **Timestamps:** RFC 3339 / ISO 8601, **UTC**, truncated to whole seconds
  (`2026-06-04T09:00:00Z`). Whole seconds keep diffs minimal and values readable.
- **YAML emission:** two-space indent; fields in the schema order above; empty
  optional fields omitted (never written as `null` / `[]` / `""`). String scalars
  that span multiple lines use block scalars. One that starts with a tab carries an
  explicit indentation indicator (`|2`): the store's YAML decoder takes the tab for
  indentation without it. A reader accepts a `close_reason` or a comment `body` that lacks
  the indicator, because earlier versions wrote them so.
- **Atomic on disk:** every file write is temp-file + `fsync` + `rename` over the
  target, which keeps its permissions (a content or comment sidecar that takes text out of the
  `.md` gets those of the `.md`), followed by an `fsync` of the parent directory so the new directory
  entry (the rename, or a newly created file) is itself durable across a crash —
  a reader never observes a torn file, and a survived rename never reverts. The
  **one** exception is the comment sidecar (§4.4), which is append-only — grown
  with an `O_APPEND` + `fsync` write rather than rewritten (a newly created
  sidecar still triggers a parent-dir `fsync`). Both forms happen under the store
  lock (§7).
- **Atomic per file, not across files.** Every individual write above is atomic.
  A body overflow (§4.6) writes *two* files — the `.md` and the content sidecar —
  and that pair is deliberately not a transaction. §4.6 rule 4 fixes the order so
  that every crash point leaves a consistent, readable issue.

---

## 7. Concurrency & durability

- **Single writer.** Every write holds the store lock: an in-process mutex, then the
  `flock` on the store directory and on `.lock` (§4.5). [ARCHITECTURE-SPEC.md](ARCHITECTURE-SPEC.md) §7 states the
  invariant; [SDK-SPEC.md](SDK-SPEC.md) §7 states the bounded wait. Each file write
  follows §6.
- **Reads are lock-free.** Atomic renames (§6) make this safe. A scan of the hot
  directory and `closed/` reads two directories, so it is not one atomic snapshot.
  Readers dedup by ID and the hot entry wins, so a concurrent close or reopen never
  yields a duplicate. A transient omission, if any, clears on the next read.
- **Throughput ceiling.** The write path `fsync`s inside the lock, so write
  throughput is bounded by `fsync` latency.

---

## 8. Relationships & derived edges

Stored on the dependent issue, one direction only:

- `parent` — grouping/epic membership.
- `blocked_by` — hard dependencies that gate readiness.
- `related` — soft, non-blocking references. **Symmetric**: stored on one issue,
  but the inverse is derived on read, so the link surfaces from both.

Derived by scanning, never stored:

- **children** — issues whose `parent` is this issue.
- **blocks** — issues that list this issue in their `blocked_by`.
- **related (inverse)** — issues that list this issue in their `related`; merged
  with the forward edges into one symmetric related set.

There is no same-type constraint: any issue may parent or block any other.

---

## 9. Ready / blocked semantics

- **Ready** = `status: open` issues **of a work type** whose every `blocked_by`
  is closed. A blocker that exists in `closed/` counts as resolved; a reference
  that exists in neither the hot directory nor `closed/` is a dangling reference
  and is a validation error, not silently treated as satisfied. A `closed/` that cannot
  be read answers neither way, so the read or write fails with that error. A stored value
  that is not a valid ID (§3) is dangling too: a reader resolves it to a file no
  more than a writer does (§10). Ordering: priority (most urgent first), then
  oldest `created`, then ID.
- **Blocked** = non-closed issues **of a work type** with at least one open
  blocker.
- **Work type** = every type except `doc`. A document is not something to be
  done, so it is excluded from both sets by construction; otherwise every open
  design note would sit permanently at the head of the ready queue. The exclusion
  is a property of the engine, not of a caller's filter, so the `ready` /
  `blocked` query predicates ([QUERY-SPEC.md](QUERY-SPEC.md) §2) give the same answer as the
  corresponding read methods. Documents are excluded from these two views only —
  they remain fully visible to `list`, `search`, and every filter expression.
- **Cycles** in `blocked_by` are rejected at write time, and so is a cycle in the `parent`
  chain. Only a cycle through the issue being written counts: an issue may be blocked by
  one that lies on a stored cycle of others. Both walks cover the hot directory only: an
  edge into `closed/` ends the walk, so a cycle that runs through a closed issue is
  accepted while that issue is closed, and the reopen that would make a `blocked_by`
  cycle live is refused ([SDK-SPEC §4](SDK-SPEC.md#write-validated-under-the-lock)). A file
  edited by hand can hold a cycle too. A reader must end its walk on one.

Ready/blocked are **derived from the dependency graph, not from the `status`
field**. The `blocked` *status value* is a manual label: the engine never sets or
clears it in response to dependencies, and it is not kept in sync with the
computed `blocked` predicate above. An issue may hold `status: blocked` with no
open blocker, or be blocked (by dependency) while its status is `open` or
`in_progress`.

---

## 10. Validation

A writer rejects, before anything touches disk:

- any field violating its §4 constraint (length, pattern, enum, range);
- empty `title`; a closed issue without a `closed` timestamp;
- self-parent, self-block, duplicate IDs in `blocked_by` / `related`;
- a `parent`, `blocked_by` or `related` value that is not a valid ID (§3);
- references (`parent`, `blocked_by`, `related`) to IDs that exist in neither the
  hot directory nor `closed/`;
- dependency cycles;
- an issue ID whose prefix does not match the store's configured `prefix`;
- an allocated ID in a store whose configured `prefix` gives no valid ID (§3). Such a store
  still opens for reading. A prefix over the §4.2 length that still gives valid IDs is
  accepted here, because an early version created such stores;
- a comment body that would serialize as a double-quoted (escaped) scalar;
- a comment body over 65536 bytes — comments do not overflow (§4.6 rule 5);
- a comment with neither a `body` nor `deleted: true`;
- a comment whose `author`, `agent` or `session` breaks the §4.4 constraint — on a
  tombstone too, which carries them like any other document;
- a comment `replaces` that does not name an existing earlier comment in the same
  issue.

An issue body is **not** rejected for being large: it overflows to the content
sidecar instead (§4.6).

**A write rejects what it introduces, not what it finds.** The rules above are checked
against the issue the write proposes, and a violation that the issue **already had
on disk, unchanged by this write**, does not refuse it. So an issue whose `creator` was
hand-edited past its length limit can still be closed, reopened and re-linked, and a write
that touches the offending field is refused as usual.

A write that only removes entries from `labels`, `blocked_by` or `related` leaves that
list unchanged in this sense. Taking a value away cannot break the bound, the uniqueness
rule or the grammar of the values that stay, so the violation is still the one on disk. A
list over its bound, or one that holds a duplicate or a value that is not a valid ID, is
therefore repaired one removal at a time; a write that adds an entry to it is refused.
Refusing the removal too left such a list with no repair, and cut a `related` link on one
side only: the removal on the other side was refused for a value it did not touch.

The reference and cycle rules follow the same rule, one edge field at a time. A dangling
`parent` or a parent cycle refuses only a write that changes `parent`; a dangling blocker
or a dependency cycle only one that changes `blocked_by`; a dangling `related` only one
that changes `related`. A write that sets `parent` or adds an edge is checked on the whole
field as it will be stored. A write that only removes an edge is never refused by these
rules: it passes while another bad edge stays in the field, so each removal is a repair.

A reopen is the exception: it brings the stored edges back into the graph, so a
`blocked_by` cycle through another open issue counts as one it introduces.
[SDK-SPEC §4](SDK-SPEC.md#write-validated-under-the-lock) states what each way to reopen
an issue refuses.

Without the rule such an issue is frozen rather than repaired: the constraints cover
fields no input surface can rewrite, so the only refusal available was a permanent one.
The same principle governs a config file's package list
([HOOK-SPEC.md](HOOK-SPEC.md) §3.4). What is preserved either way is the invariant that
matters — the writer never *introduces* a violation.
