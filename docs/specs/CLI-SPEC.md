# CLI Specification — `taskmgr`

`taskmgr` is the agent-facing front end to a `.tasks` store;
[TASK-STORAGE-SPEC.md](TASK-STORAGE-SPEC.md) owns the on-disk format.

---

## 1. Invocation & global conventions

```
taskmgr <command> [subcommand] [args] [flags]
```

### Persistent flags (valid on every command)

| Flag | Default | Meaning |
|---|---|---|
| `--json` | off | Emit machine-readable JSON instead of the human table/detail view. |
| `-C, --dir <path>` | cwd | Start directory for locating the store; `.tasks` is found by walking up. |
| `--store-name <name>` | — | Override resolution: operate on the central store with this registry name. An empty value exits `1`: it is a variable that was not set, and read as no flag it would run the command on the store of the directory. |

A flag that takes a list — `--label`, `--blocked-by`, `--related`, `--add-label`,
`--remove-label`, `--set-labels`, `--fields`, and `--status` and `--type` of a query — may
be repeated, and one value may hold several items, separated by commas or line breaks. So the output of a command with one id
per line is a valid value.

### Environment variables

| Variable | Meaning |
|---|---|
| `TASKMGR_HOME` | The taskmgr home holding the global config and (by default) the central store root. Default `~/.taskmgr`. See [CONFIG-SPEC.md](CONFIG-SPEC.md) §1. |
| `TASKMGR_LOG` | Log level for observability output: `debug`, `info`, `warn`, `error` (default `warn`; an unknown value falls back to `warn`). Records always go to stderr as text. See [MONITORING.md](../MONITORING.md). |
| `TASKMGR_NO_AGENT` | Turns coding-agent detection off for one run (§1.1). Any value other than empty, `0` or `false` counts as set. |
| `TASKMGR_NO_LINKS` | Turns terminal hyperlinks off ("Terminal links" below). Set as `TASKMGR_NO_AGENT` is. |
| `NO_COLOR` | Any non-empty value turns terminal hyperlinks off, as [no-color.org](https://no-color.org) asks of styled output. |
| `TASKMGR_DIR` | **Rejected.** Any non-empty value fails the command with an error naming it ([CONFIG-SPEC.md](CONFIG-SPEC.md) §4). |

### 1.1 Coding-agent detection

Every write that records who made it also records **what** made it: the coding agent
running `taskmgr`, and that agent's session. The values land in the issue's `agent`
and `session` fields, or the comment document's (TASK-STORAGE-SPEC §4.3, §4.4), and
are what `agent ==` and `session ==` filter on (QUERY-SPEC §2).

A harness exports a marker variable into the processes it launches. The CLI reads the
table below, **first match winning**, and takes the session id from the second column
when that harness publishes one:

| Marker | `agent` | Session id from |
|---|---|---|
| `CLAUDECODE` | `claude-code` | `CLAUDE_CODE_SESSION_ID` |
| `GEMINI_CLI` | `gemini-cli` | — |
| `COPILOT_CLI` | `copilot-cli` | — |
| `CURSOR_AGENT` | `cursor` | — |
| `OPENCODE` | `opencode` | — |
| `PI_CODING_AGENT` | `pi` | — |
| `AGENT_CONTEXT_OUT` | `kiro` | — |

Most harnesses publish no session id, so most rows record the agent alone rather than
inventing one. A marker set to empty, `0` or `false` reads as unset: a harness saying
that is saying the opposite of what its presence would otherwise mean.

`--agent` and `--session` override detection wherever a command has them, and an
explicit `--agent` clears any detected session with it — a session id belongs to the
harness that published it, so carrying it over to another agent's name would attribute
the write to a session that never made it. `TASKMGR_NO_AGENT` suppresses detection
only; an explicit `--agent` still records what it names. Both values are trimmed,
and a `--session` that ends up with no agent beside it is **refused**: the two are
one fact, and half of it is a value no reader can act on — the human view names a
session only under its agent, and `agent == ""` would call the issue hand-filed
while `session == …` still matched it.

**Detection is inherited.** A marker reaches every descendant process, so a script an
agent launched is recorded as that agent too. That is the intended reading — the write
was still made on the agent's behalf — and it is why detection lives in the CLI and
not in the engine: a long-running service linking the SDK would otherwise stamp its
own start-up environment onto writes it makes months later
([SDK-SPEC.md](SDK-SPEC.md) §2).

### Output modes

- **Human (default):** compact, aligned tables for lists; a labelled block for a
  single issue. At a terminal an issue id is a hyperlink ("Terminal links" below).
- **JSON (`--json`):** stable, `snake_case` shapes (§6). Pretty-printed, HTML
  escaping disabled.

### Links

A taskmgr link names a store, a kind and what the kind points at:
`taskmgr://<store>/<kind>/<rest>`. There are two kinds:

- `issue`, the official link form of an issue id:
  `taskmgr://task-manager/issue/taskmana-4x2kd4`.
- `query`, a list query as a link: `taskmgr://task-manager/query?q=ready&sort=id`. Its
  grammar is "Query links" below.

A terminal, a desktop launcher or another tool that opens taskmgr links registers the
`taskmgr` scheme and reads the link with the SDK's `ParseLink`
([SDK-SPEC §1](SDK-SPEC.md#1-opening-a-store)), so every reader parses one grammar.

- `<store>` is the registry name of a central store
  ([CONFIG-SPEC §3](CONFIG-SPEC.md#3-central-root--registry--mappingyaml)). The link names
  it because a handler started by a click has no project directory to resolve from, and an
  id prefix names no store: prefixes are per store and nothing keeps them apart across
  stores. A local store has no registry name, so its issues have no link.
- A link opens its store by name, not by directory: the exact name, else the one
  registered name that differs from it only in case, because a launcher may lower-case the
  part after `://` as it would a URL host. Two names that both differ only in case are
  refused.
- `<kind>` is matched exactly, and a kind the reader does not know is refused rather than
  read as an issue: an older reader rejects a link of a later kind instead of misreading
  it. Only a kind that takes parameters takes a `?` query; the `issue` kind takes none.
- The link form is for text a person reads and clicks: an agent's reply to its user, and
  the target of a hyperlink at a terminal. Commits, branches, PR bodies, issue text, files
  and command arguments carry the bare id.
- Every issue-id argument (`show`, `update`, `close`, `reopen`, `dep`, `rel`, `comment`,
  `tree`) and the `--parent`, `--blocked-by` and `--related` flags also accept an issue
  link, because a person pastes it from a reply. **The link chooses the store** the command
  runs against, whatever `--dir` and the working directory resolve. All the links of one
  command must name one store, and a `--store-name` that names another store is refused.
  The CLI passes the bare id to the SDK, so the output and the store carry the bare id. A
  comment id, an input file (`create --from`, `import`) and a `-q` expression take the
  bare id only: the link form never reaches the SDK or the store.
- The scheme matches in any case, and one trailing `/` of the path is dropped, because a
  launcher may hand a click handler the link in either shape. A value that starts with
  `taskmgr://` and is no valid link — no store, no id, an unknown kind — is refused as an
  invalid link before any store is opened, and so is a query link where an issue is
  expected: read as the empty id, `update --parent` would clear the parent.
- `taskmgr://` was chosen over `taskmgr:` because terminals detect a link by its `://`
  (kitty's `url_prefixes` does), and because `taskmgr: ` already opens every error line.

#### Query links

A query link carries what `list` selects and how it orders it
([decision 0015](../decisions/0015-a-query-link-selects-only-through-its-expression.md)):
`taskmgr://<store>/query[?<parameters>]`. Each parameter is optional, and a missing one
has the default of the `list` flag of the same meaning:

| Parameter | Value | `list` flag |
|---|---|---|
| `q` | a filter expression (§3.1), percent-encoded | `-q` |
| `all` | `true` | `--all` |
| `sort` | `work` \| `id` \| `priority` \| `created` \| `updated` \| `closed` | `--sort` |
| `reverse` | `true` | `--reverse` |
| `limit` | a count; `0` is no limit | `--limit` |

- **Only `q` selects issues.** Every other parameter, and any one added later, changes
  the order or the size of the result. A parameter the reader does not know is therefore
  ignored: an older reader shows the same issues, perhaps in another order, and never
  more.
- **Strict otherwise.** A parameter with no name or no `=`, a known parameter given twice,
  a value outside the table, a control character other than a tab or a line break,
  invalid UTF-8, `;`, a bad `%` escape or a `#` is refused as an invalid link, and so is
  a `q` that does not parse. A viewer prints `q` back, so a control character could drive
  its terminal. An unescaped `&&` in a hand-written `q` leaves a parameter with no name,
  so it fails instead of cutting the expression short. `+` and `%20` both read as a
  space.
- **One written form.** The SDK writes the parameters in key order, leaves out each one
  at its default, and keeps `q` as given: `taskmgr list -q ready --sort id --link` prints
  `taskmgr://task-manager/query?q=ready&sort=id`.
- A link has no offset: it names a result, not a page of it. A search is a query link
  whose `q` is the search expression (`taskmgr search` below), not a kind of its own.
- `list --link` and `search --link` print the link of their query instead of running it;
  `list <query link>` runs the query a link carries, on the store it names. Both are in
  `taskmgr list` below.

### Terminal links

At a terminal, the human output writes each issue id of a central store as an OSC 8
hyperlink, `ESC ]8;; <link> ESC \ <id> ESC ]8;; ESC \`, whose target is the issue's link and
whose text is the bare id
([decision 0014](../decisions/0014-an-issue-id-is-a-terminal-hyperlink-only-at-a-terminal.md)).
A terminal without OSC 8 support shows the bare id; a copied id is the bare id.

- Stdout takes hyperlinks when it is a terminal (a character device) and none of these
  holds: `NO_COLOR` is non-empty, `TASKMGR_NO_LINKS` is set, `TERM` is `dumb`, a
  coding-agent marker of §1.1 is set, or the platform is Windows.
- A coding agent may run its commands in a pseudo-terminal and would read the escape
  bytes, so a marker turns hyperlinks off whatever `TASKMGR_NO_AGENT` says. Windows gets
  none because the Go runtime leaves the console's escape processing off, and a console
  with it off prints the sequence as text.
- Every issue id of the human output is a hyperlink: the list, ready and search table,
  `show`, `blocked`, the text `tree`, and the lines of `create`, `import`, `update`,
  `close`, `reopen`, `dep`, `rel` and `comment`. A comment id is no issue and stays plain.
- The table aligns its columns on the bare ids: the escape bytes take no column width.
- `--json`, `tree --format mermaid`, `import --batch`, stderr, a pipe and a file carry no
  escape bytes, and neither do the ids of a local store, which has no link.

### Exit codes

| Code | Meaning |
|---|---|
| `0` | Success. |
| `1` | Any error (not found, validation failure, no store, I/O). |

### Errors & help on misuse

Without `--json`, a `warning: ` or `next: ` line of a command that succeeded goes to
stderr, so stdout holds only the result.

All errors go to stderr prefixed `taskmgr: ` and leave stdout empty (exit `1`). Three
cases print to stdout on error:

- A pre-hook denial under `--json` prints the `hook_denied` object on stdout
  (§6) and no `taskmgr: ` line.
- `import --batch` prints its result array on stdout even when a record failed, then
  the `taskmgr: ` failure count on stderr (§4).
- `package repo update` without `--json` prints one line per repository on stdout
  (`Updated <name>`, or `<name>: <error>`), then the first failure on stderr (§2.4).

Two classes of error are presented differently:

- **Runtime errors** (not found, validation failure, dependency cycle, no store, …)
  print the message alone — terse and self-explanatory. So do some refused flag values
  and combinations, such as `--sort bogus` or `--description` with `--description-file`:
  the message names the fix, and the block would add nothing to it. Others are misuse,
  such as an unknown `--fields` name or two modes of `store move`.
- **Misuse** — wrong positional args, a missing required flag, or an unknown/bad
  flag — prints a compact **help block**: the error, the command's one-line purpose,
  its usage line and a synthesised example, its own flags (or, for a command group,
  its subcommands), and a last line that repeats the error with a
  `Run 'taskmgr <command> --help'` pointer, so a caller that kept only the tail of the
  output still reads what failed.

Mistyped commands are corrected, not dead-ended: an unknown top-level command or an
unknown subcommand exits `1` with a `Did you mean this?` suggestion (a bare command
group with no subcommand prints its help and exits `0`).

### Store resolution

The store a command operates on is resolved by the engine (the same logic every
front end uses), in this order — full algorithm in [CONFIG-SPEC.md](CONFIG-SPEC.md)
§4:

1. an explicit **override** — `--store-name`, or the store an issue link in an argument
   or edge flag names ([Links](#links));
2. otherwise **local walk-up** from `--dir` (or cwd) for a `.tasks` directory (a
   local store always wins);
3. otherwise the **central registry** — if a central store is mapped to the current
   project path, use it.

The **resolution origin** is `--dir`/`-C` if given, else the cwd. It feeds *every*
step alike: the local walk-up start, the path matched against the registry, and the
project path recorded by `init` (CONFIG-SPEC §4, `W`).

Most commands fail with a "no store" error if none of these resolves; `init` and
`where` are the exceptions. The error is actionable rather than a dead end — `taskmgr:
no .tasks directory found — run 'taskmgr init' to create one`.

---

## 2. Setup commands

### `taskmgr init`

Create a new store for the current project — centrally by default, or locally with
`--local`.

| Option | Default | Meaning |
|---|---|---|
| `--prefix <p>` | derived from directory name | ID prefix for the store (`^[a-z][a-z0-9]*$`). |
| `--local` | off | Create a local `.tasks/` in the project instead of a central store. See [CONFIG-SPEC.md](CONFIG-SPEC.md) §5. |
| `--store-name <n>` | project basename | The central store's registry name and its subfolder name under the central root. Refused with `--local`. |

- **Central (default):** creates `<central_root>/stores/<name>/` as an ordinary
  store and adds a registry entry mapping the current project path to it. `--store-name`
  must match the store-name grammar (CONFIG-SPEC §3). Fails if that subfolder or a
  registry entry for this path already exists, and if the project directory does not. Central is the default because only a
  registered store has a name, and only a named store has [links](#links).
  It is refused where a local store resolves from the project: that store wins
  resolution, so the central one would never answer, and the error names
  `store move --central` instead. A local store that does not open refuses it too, with
  the reason, because it still wins resolution. Where the name was derived from the
  directory and is invalid or taken by another project, the error names `--store-name`,
  `--local` and, for a project that moved, `store move --relink`. A project that already
  has an entry gets an error that says so, without that advice.
- **Local (`--local`):** creates the `.tasks/` store directory and its `config.yaml`
  in the current project. Fails if a local store already exists. A local store has no
  registry name, so `--store-name` is refused rather than dropped.
- If `--prefix` is omitted it is derived from the project directory name, for local and
  central stores alike (CONFIG-SPEC §5).
- `--dir`/`-C` is made absolute against the working directory **before** the prefix and
  the store name are derived from its last element. `-C .` would otherwise derive from
  `"."` and take the `task` fallback — into a prefix that is then immutable — and `-C ..`
  a name the store-name grammar rejects.
- **Output:** the store path and chosen prefix (`{"store_path","prefix"}` in JSON; for a
  central store, also `store`, the registry name).

### 2.1 Store inspection and relocation

Two read-only commands surface the central setup, and one editing verb moves a
store between locations.

#### `taskmgr where`

Show which store the current working directory resolves to and **why** — the diagnostic
for the resolution rule above. Never errors on no-store; exits `0` with `kind: none`.
**Output (JSON):** `whereDTO` (§6).

#### `taskmgr store list`

Enumerate the registry entries — each entry's `project_path`, `store` name, the store
directory, and its `health`: `ok`, `dangling` (no subfolder) or `broken` (a subfolder
without `config.yaml`, or one that could not be read), the same three cases resolution
acts on.

Every entry is listed and the command exits `0`; only a registry that cannot be loaded
exits `1`. The classification, and why a listing reports a bad entry rather than fails,
are [CONFIG-SPEC §3](CONFIG-SPEC.md#3-central-root--registry--mappingyaml)'s.

- **Output (human):** the table, then one `<store>: <detail>` line per entry that
  carries a detail.
- **Output (JSON):** array of `storeEntryDTO` (§6).

#### `taskmgr store move`

Move a store between locations, in one of three modes. Exactly one mode flag is
required, and they are mutually exclusive.

| Option | Default | Meaning |
|---|---|---|
| `--central` | off | Promote the local store resolving here into the central root and register it. |
| `--rename` | off | Rename the central store resolving here (folder and registry entry). |
| `--relink` | off | Re-point the registry entry named by `--to` at this directory. |
| `--to <name>` | project basename (with `--central`) | The registry name: the new name for `--central`/`--rename`, the existing entry for `--relink`. Required for `--rename` and `--relink`. |

- **`--central`** requires a store that resolves as `local`; a store that is already
  central is an error. The store moves to `<central_root>/stores/<to>` and an entry is
  added for the project path. Fails if that subfolder or an entry for this path already
  exists, and below another local store (CONFIG-SPEC §5). **The local `.tasks` directory is gone afterwards** — there is no confirmation
  prompt (the CLI is agent-facing and never prompts) and no git interaction, so
  committing the removal is the user's to do.
- **`--rename`** requires a store that resolves as `central` or `override_name`; use
  `--store-name` to rename a store you are not standing in. Fails if `--to` is already
  taken.
- **`--relink`** touches no files. Fails if `--to` is not registered, if its store
  subfolder is not a finished store, if the target directory does not exist, or if
  another entry already maps this project path; the checks and their reasons are
  [CONFIG-SPEC §5](CONFIG-SPEC.md#5-creation--relocation)'s. `--dir`/`-C` is made
  absolute against the working directory before it is recorded.
- A store keeps its `config.yaml` verbatim in all three modes, so its prefix and `use:`
  list survive and existing IDs stay valid. What a promote moves with the tree, and what
  it does not, is CONFIG-SPEC §5's.
- **Output:** the store name, store path, and project path (`storeMoveDTO` in JSON, §6).

### 2.2 Configuration commands

`taskmgr config` reads and writes configuration. Two files are addressable and every
subcommand selects between them the same way:

| | Target | Needs a store |
|---|---|---|
| default | the resolved store's `config.yaml` (TASK-STORAGE-SPEC §4.2) | yes |
| `--global` | the per-user `config.yaml` (CONFIG-SPEC §2) | no |

`--global` is a persistent flag on the group, so it is accepted in both positions:
`taskmgr config --global list` and `taskmgr config list --global` are the same command.

Every write goes through the engine, which re-reads the file under its lock and applies
the change there, so two concurrent invocations editing different keys keep both edits
(CONFIG-SPEC §2, SDK-SPEC §1, §2). The engine validates before a byte lands: an unparseable
`hook_timeout` is refused at the command that wrote it, rather than at the next mutation
(HOOK-SPEC §3.4). A refused command leaves the file byte-for-byte unchanged.

`taskmgr package` (§2.3) edits the same two files under the same locks; it is a separate
group because the `use:` list is a list rather than a scalar key.

#### `taskmgr config keys`

List every supported key with its scope (`store` / `global`), whether it is writable,
and what it means. It is the static catalog, so it reads nothing and needs no store.

- **Output (JSON):** array of `configKeyDTO` (§6).

**The keys:**

| Key | Scope | Writable | Meaning |
|---|---|---|---|
| `prefix` | store | no | The store's ID prefix. Read-only: it is part of every issue ID and of every stored reference, so changing it would orphan the store. |
| `hook_timeout` | store | yes | Per-hook wall-clock limit (`2s`, `5m`; `0` disables). Unset means the global `hook_timeout`, else the 2s default. |
| `version` | global | no | Schema version of the per-user config. |
| `central_root` | global | yes | Directory holding the registry and central stores. Unset means the taskmgr home. Setting it does **not** move existing stores. |
| `hook_timeout` | global | yes | Fallback limit for a store that sets none (HOOK-SPEC §3.5). |
| `machine_id` | global | yes | This machine's name to `sync` (§2.5). Unset means one derived from the hostname. A value outside the grammar of CONFIG-SPEC §2 exits `1` and is not written. |
| `sync_interval` | global | yes | After `sync init`, how long after the last sync attempt a command starts `sync` in the background (§2.5). A duration; `0` disables it. Unset means `2h`. A value that is not a duration of zero or more exits `1` and is not written. |
| `sync_warn_after` | global | yes | After `sync init`, how old the last successful sync may get before each command warns on stderr (§2.5). A duration; `0` disables it. Unset means `24h`. Refused as `sync_interval` is. |

A package cannot set `hook_timeout`; the limit bounds how long the store lock is held, so
it is the machine owner's to set (HOOK-SPEC §3.1).

#### `taskmgr config list [--global]`

Show the current value of every key of one file, with the scope and the file's path.

- **Output (JSON):** `configListDTO` (§6). In human output an empty value renders
  `(unset)`.

#### `taskmgr config get <key> [--global]`

Print one key's value and nothing else, so a script can consume it without parsing. An
unset key prints an empty line and exits `0`. An unknown key exits `1` and names the keys
that would have worked.

- **Output (JSON):** `configValueDTO` (§6).

#### `taskmgr config set <key> <value> [--global]`

Set one key. A read-only key exits `1`, and so does an **empty** `<value>`: clearing a key
is `unset`'s job, and a wrapper passing an unset shell variable would otherwise delete the
key and exit `0`.

#### `taskmgr config unset <key> [--global]`

Clear one key, restoring its documented default. A read-only key exits `1`.

### 2.3 Hook packages

A hook package is a directory holding a manifest and the scripts its hooks run
(HOOK-SPEC §3.6). taskmgr never authors one and never extracts one: a package has a single
owner, so writing it is making a directory and writing a YAML file, with nothing for
taskmgr to mediate. What these commands manage is the shared, lock-protected `use:` list,
the merged chain that no single file shows, and the **package repositories** a machine
installs packages from (§2.4).

Only two kinds of command reach a network, and both do it by running git: installing or
updating a package repository (§2.4), and `taskmgr sync` (§2.5). Installing runs
`git clone`. That is a deliberate exception to "taskmgr never downloads a package", taken because distribution was otherwise a README convention that no `--help`
could teach — and it is scoped so the invariant that matters survives: the network is
reached at install time and never on the hook path, so resolving a `use:` entry during a
`create` or a `close` still reads nothing but local directories (HOOK-SPEC §3.5).

`taskmgr package` takes the same `--global` selector as `taskmgr config`, in either
position, with the same two targets.

#### `taskmgr package add <name> [--path] [--global]`

Append one entry to the target file's `use:` list.

| Option | Default | Meaning |
|---|---|---|
| `--path` | off | Treat the argument as a directory rather than a package name. The path resolves against the directory holding the config file — `.tasks/` for a store, the taskmgr home for `--global` — and must stay inside it; an absolute path exits `1` (HOOK-SPEC §3.5). |
| `--global` | off | Act on the per-user config instead of the store's. |

Without `--path` the argument is a package name, resolved against the installed package
repositories: `<taskmgr home>/packages/<repo>/<name>`, for whichever repository provides
that name (HOOK-SPEC §3.5). The two forms are separate because a reference states which it
is rather than leaving a loader to guess.

A name **two** installed repositories provide exits `1`, naming both (HOOK-SPEC §3.5).

The package is **loaded and checked before the entry is written**, so one that could
never run is refused here rather than at the next unrelated mutation. The check resolves
the candidate against the entries that already apply, so a package name or a directory
one of them has already claimed is reported here — as the `shadowed` warning below — and
not left to surface at the next mutation. A package that is merely **not installed yet**
is written and reported as a warning: a store's config travels in git, so it legitimately
names a package the machine writing it does not have. An entry that duplicates one
already in the file exits `1`. So does a file whose `use:` is not one list (HOOK-SPEC
§3.4), for `rm` too: neither can edit it, and the error names the repair.

- **Output:** the entry and what it resolves to (`packageDTO` in JSON, §6). A package
  that is not installed, or whose name an earlier entry already provides, adds a warning
  line to the human output.

#### `taskmgr package rm <name> [--path] [--global]`

Remove one entry from the target file's `use:` list. `--path` and `--global` select the
entry and the file exactly as they do for `add`, and an entry is matched by what it
resolves to rather than by its spelling, so `packages/p` and `./packages/p` name the same
one. A name that is not in the file exits `1` and lists what the file does use.

The package is **not** loaded. `add` checks a package because it is about to make the
configuration depend on it; `rm` is the way back out of exactly the state where that check
would fail — an entry that will not load stops every mutation in the store, and from a
store config in every colleague's clone too — so requiring it to load here would leave a
hand edit of a lock-protected file as the only repair.

The package directory itself is untouched: taskmgr never writes a package and never
deletes one (HOOK-SPEC §3.6).

- **Output:** the entry that was removed (`packageRemovedDTO` in JSON, §6).

#### `taskmgr package list [--global]`

List the `use:` entries that apply, each with the directory it resolves to on this
machine and its status:

| Status | Means |
|---|---|
| `ok` | The directory is there and holds a manifest that loads. |
| `missing` | Nothing at the resolved path. |
| `broken` | A directory that is not a finished package: no manifest, or one that does not load. |

The vocabulary is `store list`'s (§2.1), so a listing and a mutation never disagree about
an entry. An entry whose package name or directory an earlier one already claimed is
reported `shadowed` (HOOK-SPEC §3.5 rule 3) rather than omitted.

A defect in a file's package *keys* rather than in one entry — a `use:` value that is not
a list, a `use:` key that is there more than once, or the withdrawn `hooks:` block — is listed here too, `broken`, named for the key
and pathed at the file (HOOK-SPEC §3.4). Those defects stop every mutation, so this
listing is where the reader finds out why.

Without `--global` the listing covers **both** files in the order their hooks run, because
that is what gates the store; with `--global` it covers the per-user file alone and needs
no store.

- **Output (JSON):** array of `packageDTO` (§6).

#### `taskmgr hook list`

List every hook that gates the resolved store, in the order it runs: the per-user
config's packages first, then the store's, each package's hooks in manifest order
(HOOK-SPEC §3.5).

This is the authoritative answer to what gates a store. Neither config file can give it
alone — the hooks live in the packages the two files name — so ordering is settled by
reading this rather than by tracing two files by hand.

Each row carries the **effective id**, `pkg:<package>:<hook>`: the id a denial reason
reports and the logs record. The scope column names the file whose `use:` list brought
the package in, and therefore the file to edit.

A package that will not load does not fail this command: the hooks that did load are
listed, and `package list` reports what is wrong. Failing instead would empty the
listing in the state it exists to explain, and hide every gate still in force behind one
broken entry.

- **Output (JSON):** array of `hookDTO` (§6).

### 2.4 Package repositories

A **package repository** is a git repository whose top-level directories are hook
packages. Cloning it into `<taskmgr home>/packages/<repo>` *is* installing it: there is no
copy step and no archive, so the only thing taskmgr adds over `git clone` is knowing where
the clone belongs and what it provides.

Installing is separate from using. `package repo add` puts packages on the machine;
`package add` (§2.3) is the separate decision to gate a store with one of them. The two
are different states, and keeping them apart is what lets `package rm` disable a package
whose gate is blocking every write without deleting the files.

These commands take **no `--global`**. A repository is installed for the machine by
construction, so the selector that chooses between a store and the per-user config has no
meaning here; passing it exits `1` rather than being ignored.

`git` must be on `PATH`. Its absence is reported as such, and git's own stderr is carried
into any failure — an unreachable host, a missing key and a diverged branch are all its
message to give.

The git these commands run works on the package repository only, also when a git hook
starts the command: it runs without the variables git gives a hook to name the hook's
repository, and it does not search the directories above a clone for one. git does not ask
for a login at the terminal or in a dialog: it runs with `GIT_TERMINAL_PROMPT=0`, without
`SSH_ASKPASS`, and with `SSH_ASKPASS_REQUIRE` and `GCM_INTERACTIVE` at `never`, so a
repository that needs one fails at once with git's message. Two prompts remain. A program
in `GIT_ASKPASS` or `core.askPass` runs, because it can answer without a person. ssh can
ask at a terminal for a passphrase or a new host key: to stop that, taskmgr would have to
replace the user's ssh command.

A `git clone`, `git fetch` or `git merge` that has not finished after 10 minutes is
ended, so a remote that does not answer cannot hold an agent without end. The limit is
not configurable. The error is `git clone timed out after 10m0s`, with the git command
that ran, then what git printed, and the command exits `1`. A clone that ran out of time
leaves no directory. Only git itself is ended: git stays in the process group of taskmgr
so that ssh can ask at a terminal, and a transport it started, such as ssh, can run on
until its connection ends.

#### `taskmgr package repo add <url> [--as <name>]`

Clone `url` into `<taskmgr home>/packages/<name>`.

| Option | Default | Meaning |
|---|---|---|
| `--as` | derived | Install under this name instead of the one derived from the URL. |

The derived name is the URL's last `/`- or `:`-separated segment with any `.git` suffix
removed, so `git@github.com:you/task-manager-packages.git` installs as
`task-manager-packages`. A name that is not a legal package name (CONFIG-SPEC §3 grammar)
exits `1` and names `--as`.

A directory already at that path exits `1` rather than being overwritten: it is either
this repository, which `repo update` refreshes, or another one that took the derived name,
and clobbering either deletes packages some config still names.

- **Output:** the repository and the packages it provides (`repoAddedDTO` in JSON, §6). A
  repository whose top-level directories hold no manifest is installed and reported with a
  warning — it is a clone that succeeded, and what is wrong with it is the reader's to fix
  upstream.

#### `taskmgr package repo list`

List the installed repositories, sorted by name, each with the packages it provides, which
of those the per-user config uses, and its `origin` URL. A package is used when a `use:`
entry of that config resolves into the repository's directory for it, by `name:` or by a
`path:` that leads there. A `path:` entry of the same name that resolves elsewhere does
not count. Neither does an entry that does not resolve: a name two repositories provide
resolves into neither (HOOK-SPEC §3.5), and a refused `path:` resolves nowhere, even where
its text spells that directory.

Only a directory holding `taskmgr-package.yaml` counts as a package, so a repository's
README, licence and `.git` directory are not listed as broken ones.

This is what is available to `package add <name>`, and therefore where a name two
repositories provide is visible before it is refused.

- **Output (JSON):** array of `repoDTO` (§6).

#### `taskmgr package repo update [name]`

Fast-forward one installed repository to the branch it follows, as `git pull --ff-only`
does, or every one of them when no name is given.

Every repository is attempted before the first failure is reported: a machine with five
repositories and one unreachable remote still gets the other four updated, which is what
the caller asked for. A name that is not installed exits `1`.

Nothing about the `use:` lists changes. A store that uses one of the updated packages is
gated by the new version at its next write.

- **Output (JSON):** array of `repoAddedDTO` (§6), one per repository pulled, without
  `packages`. Printed only when every pull succeeded.

#### `taskmgr package repo rm <name>`

Delete one installed repository from `<taskmgr home>/packages`.

The `use:` entries naming its packages are left alone — `package rm` is the verb for those
— and each one that stops resolving is named in the output. Until such an entry is
removed it reports `missing` and fails every mutation in the store that names it, which is
the state this warning exists to make visible rather than silent.

The warning names the `package rm` form that removes the entry: `package rm <name> --global`
for a `name:` entry, `package rm --path <path> --global` for a `path:` one, because the
name form refuses a `path:` entry. Two entries that resolve to one package give two
warnings and one name in `still_used`.

- **Output:** the repository that was removed, and the packages a config still uses
  (`repoRemovedDTO` in JSON, §6).

### 2.5 Publishing the central stores

`taskmgr sync` publishes this machine's central stores to a git remote, as a read-only
mirror on the branch `machine/<machine-id>` that only this machine pushes. The operation
is the SDK's — `InitPublish` and `Publish` — and every step, the locks it takes, the files
it keeps out, its timeouts and signal handling, and the git settings it runs under are
stated in
[SDK-SPEC §8](SDK-SPEC.md#8-publishing-the-central-stores).

Both commands resolve no store, so `--dir` and `--store-name` have no effect on them.
`git` must be on `PATH`. Every refusal of the operation — an invalid machine ID, no
`sync init` yet, another remote, a branch other than `machine/<machine-id>`, a push to a
branch another machine wrote, a push of a branch rewritten here after it was published,
any other failed push, a push that timed out, a store still busy after 2 minutes, another
`sync` or `sync init` running — exits `1` with its message on stderr and prints nothing
on stdout. A failed push prints git's own message after the explanation.

- **One at a time.** A `sync` or `sync init` while another runs on the machine does not
  wait: it exits `1` with `another taskmgr sync is running (pid <pid>, since <time>)`,
  the time in UTC, RFC 3339, or without the parenthesis when the running one has not
  recorded itself yet. A background sync (below) that starts during a manual one therefore
  exits at once instead of queueing behind it. A front end reading the sync status holds the same lock
  for a moment when a killed sync left its process ID behind. A sync that starts in that
  moment exits `1` the same way and names the killed one, once (SDK-SPEC §8).
- **A push that times out** exits `1` with `push timed out after 10m0s`; the commit is
  kept and the next `sync` pushes it.
- **A push without usable credentials** exits `1` with
  `push of machine/<machine-id> to <push URLs> failed`, the push to run by hand to see
  what git needs, and git's message.
- **A busy store has 2 minutes.** `sync` waits for a store another `taskmgr` writes to,
  holding no store lock, and exits `1` with `gave up after waiting 2m0s for the write lock of
  store "<name>"…` when it is still busy then; the next `sync` tries again.
- **Logging.** Both commands pass the CLI logger (`TASKMGR_LOG`, §1) to the SDK; the
  calls in `sdk/tasks/publishrun.go` set each record's level and fields;
  [MONITORING.md § Publishing](../MONITORING.md#publishing) says how to read them.

#### `taskmgr sync init --remote <url>`

Make `<central_root>/stores/` a git repository on the branch `machine/<machine-id>` that
publishes to `url`.

| Option | Default | Meaning |
|---|---|---|
| `--remote` | — (required) | The git URL to publish to, as the remote `origin`. A relative local path is relative to the working directory the command runs in. A URL with a scheme or in scp form (`host:path`) is kept as typed. |

Running `init` again with the same remote changes nothing and exits `0`. Another remote
exits `1`, and the message names `git remote remove origin` to run before `init` again.
A URL that differs only in its credentials exits `1` and names
`git remote set-url origin <url>` instead.
An `init` that stopped after creating the repository is repaired by running it again: a
branch with no commit yet is moved to `machine/<machine-id>`.

- **Output:** the stores directory, the remote and the branch (`syncInitDTO` in JSON, §6). The remote is printed without the user and password a
  URL with a scheme carries (`https://user:token@host/…` prints as `https://host/…`), as
  the SDK returns it; an scp-form address (`git@host:path`) prints as typed. The remote
  `origin` keeps the URL as given.

#### `taskmgr sync`

Commit what changed under `<central_root>/stores/` and push it to `machine/<machine-id>`.

- **Output (human):** one line — the commit and the push, the push alone, or
  `Nothing to publish: no change since the last sync`. The `Nothing to publish` line says
  nothing about the remote, which a sync with nothing new does not reach, and stays true
  when nothing was ever pushed. A push names the remote by the name the SDK returns
  (`PublishResult.RemoteName`), not one the CLI keeps.
- **Output (JSON):** `syncDTO` (§6).

#### Background sync

After `sync init`, every command checks, once it has run, whether a sync is due, and starts
one without waiting for it
([decision 0013](../decisions/0013-a-command-starts-a-background-sync-when-one-is-due.md)).
What is due, and which of several commands at once starts it, is the SDK's
`CheckPublish` ([SDK-SPEC §8](SDK-SPEC.md#8-publishing-the-central-stores)); the
per-user keys `sync_interval` and `sync_warn_after` (§2.2) set its two limits.

- **Which commands check:** all but `sync` and `sync init`, which publish or set up, and
  `help`, `--help`, a command group or the bare `taskmgr` run without a subcommand,
  `completion`, the shell-completion requests and `version`, which touch no data.
  `comment <id>` reads an issue, so it checks. A command that fails checks too.
- **Inside a hook nothing checks.** A command run with `TASKMGR_HOOK_EVENT` set (HOOK-SPEC
  §5.1) neither warns nor starts: the hook's stderr is its message (HOOK-SPEC §6.1), and a
  pre-hook runs under the store lock.
- **The start.** A due check starts the running `taskmgr` binary as `taskmgr sync`, in a
  session of its own, with no terminal and its output discarded, and the command exits
  without waiting for it. The child runs without `SSH_ASKPASS`, and with
  `SSH_ASKPASS_REQUIRE=never` and `GCM_INTERACTIVE=never` added to the environment, so git,
  ssh and the Git Credential Manager open no dialog nobody asked for: a push that needs a passphrase fails, and `taskmgr
  sync` at a terminal shows what it needs. A failed sync is seen only through the warning below;
  `taskmgr sync` by hand shows its reason.
- **The warning.** While the mirror is stale, each checking command prints one line on
  stderr, after its own output and error. Misuse is the exception: every line of this check
  comes before the help block, so that the last line of the output is the error.

  ```
  taskmgr: warning: the last sync of the central stores was 3 days ago, more than sync_warn_after 24h; run 'taskmgr sync' to see why
  taskmgr: warning: no successful sync of the central stores is recorded for this machine ID; run 'taskmgr sync' to see why
  taskmgr: warning: the last sync of the central stores is recorded after the current time; run 'taskmgr sync' to see why
  ```

  When the same check started a sync, the line ends `; a sync has started in the
  background` instead, since a `taskmgr sync` by hand would be refused while it runs. The
  age is whole days from two days on, hours and minutes from a minute on, else seconds.
- **Nothing here fails the command.** A check that fails — a damaged state file, an
  invalid `machine_id` or duration, an attempt file it cannot lock or write — prints
  `taskmgr: warning: background sync: <error>`, after the stale warning when the check got
  that far; a start that fails prints `taskmgr: warning: background sync did not start:
  <error>`. The exit code and stdout are the command's own.

---

## 3. Read commands

### `taskmgr show <id> [more ids...]`

Show full detail for each named issue, in argument order: all fields, resolved
relationships (parent, blocked-by, related, plus derived **blocks** and
**children**), the description body, and comments (the **resolved** log — edits
applied, deleted comments removed; TASK-STORAGE-SPEC §4.4). Human output separates
two issues with a blank line.

Every ID resolves before anything prints: one that does not exist fails the whole
command with `issue not found: <id>` and an empty stdout, so a caller never parses
a partial result.

| Flag | Meaning |
|---|---|
| `--fields <name,...>` | Print only the named fields. A name is a top-level key of `detailDTO` (§6); an unknown one is misuse, and the message lists the valid names. |
| `--comments` | Short for `--fields comments`. Beside `--fields` it adds the comments to the named fields. |

A name selects a **line of the human block**, and with it every key that line is
rendered from: `type` and `priority`, `agent` and `session`, `closed` and
`close_reason`, and an edge with its `_refs` twin (`parent`, `blocked_by`, `related`).
Human output prints the header line (ID and title) and the selected lines. JSON
carries `id` and the selected keys, in `detailDTO` order; a key that is empty stays
omitted, as in the full object. Selecting by line is what makes one name mean the
same in both modes: `related` is stored on one side of a link only, so the bare key
is absent on the other side while the line — and `related_refs` — shows the link.

`store`, `creator` and `body_external` have no human line. Each selects only itself,
and naming one without `--json` is misuse — a header with nothing under it would read
as "this issue has none". Names are trimmed and empty ones dropped (`status, created`
works); a `--fields` value that names nothing is misuse and never falls back to the
full output.

**At a terminal**, a body larger than 4096 bytes is **truncated**, followed by a
notice giving its full size and, when the body lives in the content sidecar
(TASK-STORAGE-SPEC §4.6), its path. Bodies are unbounded, so a doc holding a generated
page would otherwise flood the terminal on every `show`. Every other output carries the
complete body: a pipe or a file, `--json`, `--fields` with `description`, and a run by a
coding agent (§1.1), also in a pseudo-terminal: an agent that reads an excerpt works from half an issue.

- **Output (JSON):** an array of `detailDTO` (§6), one element per ID in argument
  order — an array of one for a single ID. Never truncated. A shape that followed the
  argument count was rejected, because a caller passing a list of variable length would
  get an object the day the list had one element. Read a single issue as `.[0]`.

### `taskmgr list [<query link> | -q <expr>] [options]`

List issues selected by a **filter expression** (§3.1), given with `-q`, with the field
flags, or with both. Closed issues are excluded
unless the expression selects them or `--all` is given. Default order: priority
(most urgent first), then oldest.

A query link argument ("Query links" in §1) gives the query in place of the flags, and
chooses the store as an issue link does: `-q`, the field flags, `--all`, `--sort`,
`--reverse` and `--limit` beside it are refused, so no query has two sources. A link of another kind is
refused.

| Flag | Meaning |
|---|---|
| `-q, --query <expr>` | Filter expression (§3.1). Omitted → all active issues. |
| `--status <s>` | Field flag (§3.1). Repeatable or comma-separated: any of them. |
| `--type <t>` | Field flag (§3.1). Repeatable or comma-separated: any of them. |
| `--label <l>` | Field flag (§3.1). Repeatable or comma-separated: all of them. |
| `--parent <id>` | Field flag (§3.1). One issue ID or issue link; a comma or a second `--parent` is refused. |
| `--all` | Include closed issues (reads the cold partition). |
| `--sort <field>` | `work` \| `id` \| `priority` \| `created` \| `updated` \| `closed`. Default `work` = priority, then oldest `created`; `priority` is the same order. Every sort breaks ties on `id` (deterministic order). |
| `--reverse` | Reverse the sort order. |
| `--limit <n>` | Cap the number of results (`0` = all). |
| `--link` | Print the query's link in its one written form, one line, and run no query. Refused with `--json`, and on a local store, which has no registry name. |

- **Output (JSON):** array of `issueDTO`.
- The CLI does not page: `--limit` is a simple cap and there is no `--offset`.
  Windowed paging with a total match count is an SDK concern (`ListPage`,
  SDK-SPEC.md §4).

### 3.1 Filter expressions

`-q` takes a **filter expression** — `<field> <op> <value>` predicates combined with
`&&`, `||`, `!`, and parentheses (e.g. `status == "open" && priority <= 1`). The
grammar, the full field/operator table, value syntax, and error semantics are
defined once, at the engine layer, in **[QUERY-SPEC.md](QUERY-SPEC.md)**; the CLI
passes the string to the SDK unchanged, except that it joins the field flags below to it. The `-q` flag help carries inline examples,
and `taskmgr guide` (§5) restates the grammar in brief, so an agent in a terminal —
without QUERY-SPEC.md in context — can still discover and use it. Examples:
QUERY-SPEC §6.

**Field flags.** `--status`, `--type`, `--label` and `--parent` are shorthand for an
equality on that field, because coding agents write them without reading the help. The
CLI compiles them into the one expression the engine
gets: `list --status open --type bug` is `list -q 'status == "open" && type == "bug"'`, and
`--link` prints the same `q`. Different flags, and a `-q` beside them, are joined with `&&`,
the `-q` in parentheses. An unknown status or type is refused with the legal values, and
an empty value is refused as misuse, because `--label "$UNSET"` would otherwise list every
issue. They express no `!=`, `~`, `<` or `||` between fields, and no other field has one:
that is what `-q` is for. An error hint that named the `-q` form was rejected in favour of
the flags, because agents still guess these four fields with the hint in place, and a
caller that hides stderr reads the error as an empty list.

Scope: closed issues are excluded unless `--all` is passed or the expression
satisfies the cold-scope predicate (a `status == "closed"` atom or a `closed`
comparison; `status != "closed"` does not). See QUERY-SPEC.md §5.

### `taskmgr search <text> [more words...] [options]`

Matches `<text>` against the ID, title, or description. Multiple words use
**AND-of-words** (order-independent): every word must appear, e.g. `search drill nav`
is equivalent to `list -q 'text ~ "drill" && text ~ "nav"'` and matches regardless of
order or adjacency. Matching is per-word substring, so `search cat` also matches
"category". A single word is equivalent to `list -q 'text ~ "<word>"'`. The shared
semantic is `tasks.SearchExpr` (SDK-SPEC §3), so the CLI and any UI search
identically. A `-q` expression and the field flags, if given, are AND-ed with the text
match. Accepts `--all`, `--sort`, `--reverse`, `--limit` and `--link`; the link's `q` is the combined
expression, so `list <link>` runs the same search.

The description is matched wherever it is stored: an issue whose body overflowed
to the content sidecar is searched on its full content (QUERY-SPEC §2). Documents
(`type: doc`) are searched like any other issue — they are excluded from `ready`
and `blocked`, nothing else.

For an exact **contiguous phrase** instead of AND-of-words, use the query form
directly: `list -q 'text ~ "drill nav"'` (matches only where the words are adjacent
and in order). This is the documented phrase escape hatch — `search` itself stays
AND-of-words with no phrase flag.

### `taskmgr ready [--limit <n>]`

List issues ready to work: status `open` with no open blockers, ordered by
priority then age. `--limit` caps results.

### `taskmgr blocked`

List non-closed issues that have at least one open blocker. Human output prints
each blocked issue as a standard list row, then its blockers indented one per line
as `↳ <id>  <status>  <title>`:

```
proj-3k9f2x  in_progress  P1  Fix drill navigation
  ↳ proj-7m2q8d  open  Land the rail refactor
proj-b4n1wz  open         P2  Wire up export
  ↳ proj-q8c5ty  open  Define export schema
```

- **Output (JSON):** array of `blockedDTO` (§6) — `issueDTO` plus `blocked_by_refs`
  (`refDTO[]`).

### `taskmgr tree [id] [--format text|mermaid]`

Print the open issues nested under their parents. With `<id>`, print that issue and
the open issues below it; the root may be closed, since a closed issue can still hold
open children. Below the root only open issues are followed, because the cold
partition is not read: an open issue under a closed child is not printed, and the
bare tree lists it as a root. Without `<id>`, every open issue whose parent is not
open is a root. Siblings are in work order (priority, then age). A parent cycle has no
root, so one issue on it heads the cycle and everything below it, after the other
roots.

Each issue carries one derived mark, read from the same views as `ready` and
`blocked`: `[ready]`, `[blocked by <id>, …]` naming its open blockers, or none.
`[blocked]` alone marks an issue whose only open blocker is a dangling ID. Human
output is one line per issue, indented two spaces per level:

```
proj-x2h6pa  open  P1  epic  Export  [ready]
  proj-q8c5ty  open  P1  task  Define export schema  [ready]
  proj-b4n1wz  open  P2  task  Wire up export  [blocked by proj-q8c5ty]
```

`--format mermaid` prints the same tree as a Mermaid flowchart: a solid edge from a
parent to each child, a dotted `blocks` edge from an open blocker to the issue it
holds. A blocker outside the printed tree is declared as a node with its own mark, so
every edge has two labelled ends.

```
graph TD
  proj_x2h6pa["proj-x2h6pa: Export (epic, open, ready)"]
  proj_q8c5ty["proj-q8c5ty: Define export schema (task, open, ready)"]
  proj_b4n1wz["proj-b4n1wz: Wire up export (task, open, blocked by proj-q8c5ty)"]
  proj_x2h6pa --> proj_q8c5ty
  proj_x2h6pa --> proj_b4n1wz
  proj_q8c5ty -.->|blocks| proj_b4n1wz
```

A node ID is the issue ID with its dash replaced by an underscore; the label carries
the issue ID unchanged. Mermaid reads `end-…`, `graph-…` or `class-…` as a keyword,
and a store prefix may be any of them. In a label, `"`, `<`, `>`, `#` and `&` are
written as the entity codes `#quot;`, `#lt;`, `#gt;`, `#35;` and `#amp;`, so a title
cannot end the label or be read as a tag or an entity.

The command prints text only. Drawing the graph is a viewer's job, which is why there
is no image or HTML format.

- **Output (JSON):** array of `treeDTO` (§6), roots first. `--format mermaid` with
  `--json` is an error.
- **Errors:** an unknown `--format` value; an `<id>` that does not exist, the empty
  string included.

---

## 4. Mutation commands

All mutations validate before writing and run under the project write lock.

### `taskmgr create --title <t> [options]`

Create a new issue and allocate its ID.

| Option | Default | Meaning |
|---|---|---|
| `--title <t>` | — | **Required** unless `--from` is given. Issue title. |
| `--description <md>` | empty | Description (markdown body). |
| `--description-file <path>` | — | Read the description from a file (`-` = stdin). An empty one is refused, because it is what a failed command before the pipe leaves. |
| `--type <t>` | `task` | `task` \| `bug` \| `feature` \| `epic` \| `chore` \| `doc`. `doc` carries a document rather than work: it is an ordinary issue but never appears in `ready` / `blocked` (TASK-STORAGE-SPEC §9). Use `--description-file` to load a page from disk; a large body is stored in the content sidecar automatically (TASK-STORAGE-SPEC §4.6). |
| `--priority <n>` | `2` | `0` (critical) … `4` (trivial). |
| `--assignee <a>` | empty | Assignee. |
| `--creator <a>` | `$USER` | Creator — who filed the issue; recorded once at creation. |
| `--agent <a>` | detected (§1.1) | Coding agent filing the issue; recorded once at creation. |
| `--session <s>` | detected (§1.1) | That agent's session id; recorded once at creation. |
| `--label <l>` | — | Label; repeatable. |
| `--parent <id>` | — | Parent (epic/grouping) issue ID. |
| `--blocked-by <id>` | — | Blocker issue ID; repeatable. |
| `--related <id>` | — | Related issue ID; repeatable. |
| `--from <path>` | — | Create a set of issues from a YAML file (`-` = stdin). Replaces every option above except `--creator`, `--agent` and `--session`, `--title` included; see below. |

- **Output:** the new ID (`createResultDTO` in JSON, §6).

#### `taskmgr create --from <path>`

File a set of issues that reference each other, **all or nothing** (SDK-SPEC §4,
`CreateBatch`). The file is a YAML list; each entry takes the fields of the options
above under their JSON names, plus `ref`:

```yaml
- ref: epic                 # optional; a name local to this file, never stored
  title: Sign-out ends every session
  type: epic
  description: |
    ## Context
    ...
- ref: schema
  title: Add the revocation table
  parent: epic              # a ref of this file, or the ID of an existing issue
  labels: [area:auth]
- title: Check revocation in verifyToken
  priority: 1
  parent: epic
  blocked_by: [schema]
  related: [at-0042ab]
```

- **Keys:** `ref`, `title`, `type`, `priority`, `assignee`, `labels`, `description`,
  `parent`, `blocked_by`, `related`.
- **The file is read strictly.** It holds exactly one YAML document, a list of 1 to
  256 entries, with no empty item. An unknown key, a second document after `---`, an empty list item and
  a top-level mapping are each an error. A lenient reader skips all four without a
  word, and each one is an issue or an edge the caller believes was filed.
- **Edges** name a `ref` of the file or an existing issue ID. A value that is neither
  is refused as `"<value>" is neither a ref of this set nor a valid issue ID`; a valid
  ID that names no issue as `referenced issue "<value>" does not exist`. Entries may
  appear in any order. A `ref` must be unique and must not carry the store prefix. A parent
  cycle or a `blocked_by` cycle between entries is refused, and the message names
  the cycle by `ref`.
- **An empty path** (`--from ""`, what an unset shell variable gives) is misuse. It
  never falls back to the single-issue form.
- **All or nothing.** Every entry is validated and passes its `pre-create` hooks
  before the first issue is written. A refusal exits `1`, writes nothing, and names
  the entry: `taskmgr: entry 3 (ref "schema"): …`. Without this, a set refused at its
  third `create` leaves two issues filed and the caller's shell variables empty.
- **Who files:** `--creator`, `--agent` and `--session` apply to every issue of the
  set. Any other `create` option beside `--from` is misuse.
- **Output:** one `Created <id>` line per issue in file order, with `(<ref>)` after
  the ID where the entry has one. JSON: an array of `{"ref", "id", "store", "hints",
  "warnings"}` in file order — the map from the file's names to the new IDs.
- A denied set under `--json` prints the `hook_denied` object (§6).

`import --batch` is not this: it writes verbatim end-states, skips hooks by default,
needs edges that already exist, and lands each record independently.

### `taskmgr import [--file <path>] [--batch] [--run-hooks]`

Import a complete, externally-sourced issue **verbatim** — its final status
(including `closed`), original `created`/`updated`/`closed` timestamps, labels,
edges, and full comment log — in a single validated write. Unlike `create` (which
authors a new, open issue stamped with the store clock), `import` is a direct
write of an end-state: it is the low-level primitive a migration adapter (e.g.
Jira, GitHub) drives. All source-specific mapping lives in the adapter; taskmgr only
validates the envelope against the data model and writes it.

| Option | Default | Meaning |
|---|---|---|
| `--file <path>` | `-` | Read the import envelope from a file (`-` = stdin). |
| `--batch` | off | Input is a stream of envelopes (NDJSON / concatenated JSON); each is imported independently (best-effort). |
| `--run-hooks` | off | Run lifecycle hooks for each imported issue (gated as a `pre-create`/`post-create`; [HOOK-SPEC.md](HOOK-SPEC.md) §9). Default omits hooks so bulk loading does not fire a gate per issue. |

The envelope is a JSON object (timestamps RFC3339):

```jsonc
{
  "source_id": "ext-1",           // optional; echoed in the result, not stored
  "id": "at-keepme",              // optional caller-supplied taskmgr ID (else allocated)
  "title": "…", "type": "bug", "priority": 1,
  "status": "closed",             // any valid status; default open
  "assignee": "…", "creator": "…",
  "agent": "…", "session": "…",   // optional; recorded verbatim, never detected (§1.1)
  "labels": ["ext:ext-1"],
  "parent": "<id>", "blocked_by": ["<id>"], "related": ["<id>"],
  "created": "2025-01-02T10:00:00Z",
  "updated": "2025-03-01T09:00:00Z",
  "closed": "2025-03-01T09:00:00Z", "close_reason": "fixed",
  "description": "markdown body",
  "comments": [{"author": "alice", "agent": "…", "session": "…",
                "created": "2025-02-01T12:00:00Z", "body": "…"}]
}
```

- **Edges** (`parent`/`blocked_by`/`related`) are taskmgr IDs that **must already
  exist** — `import` enforces referential integrity and acyclicity exactly like
  `create`. Import in dependency order and translate foreign IDs to taskmgr IDs in
  the adapter.
- **Timestamps** are preserved as given. An unset `updated` inherits
  `created`; an unset `created` inherits the store clock. A `closed` status
  without `closed` takes `updated`.
- **Validation is strict and atomic**: the whole envelope — fields, references,
  and every comment — is validated before anything is written, so control
  characters, bad enums, or dangling edges reject the record wholesale. So does a key
  the envelope does not have, in a comment too: dropped without a word, a misspelt edge or
  timestamp would be missing from an issue that may be immutable. The adapter is
  responsible for sanitizing source data to fit the model.
- **Output:** `{"source_id", "id", "store"}` for a single import; with `--batch`, a
  JSON array of `{"source_id", "id", "store", "error"}` (one per record, `[]` for an
  empty stream; a record that a pre-hook denied also carries its `hints`) and a
  **exit `1` if any record failed** (the others still land). A record that is JSON but
  not an envelope, such as one with a string for `priority`, fails alone. Input that is
  not JSON ends the stream, because no next record can be found after it: the array of the
  records before it still prints, and the error names the last of them. `store` is the
  registry name the records landed in, omitted for a local store (§6), so the
  source-ID → taskmgr-ID map an adapter builds says which store it maps into.

### `taskmgr update <id> [options]`

Apply a partial update.

| Option | Meaning |
|---|---|
| `--title <t>` | New title. |
| `--description <md>` | New description. |
| `--description-file <path>` | New description from a file (`-` = stdin). An empty one is refused, because it is what a failed command before the pipe leaves; `--description ''` clears the body. |
| `--status <s>` | New status (`open`/`in_progress`/`blocked`/`deferred`/`closed`). |
| `--type <t>` | New type. |
| `--priority <n>` | New priority. |
| `--assignee <a>` | New assignee. |
| `--parent <id>` | New parent (empty string clears it). |
| `--add-label <l>` | Add a label; repeatable. |
| `--remove-label <l>` | Remove a label; repeatable. |
| `--set-labels <l,…>` | Replace the entire label set. |
| `--clear-labels` | Remove all labels, before `--set-labels`, `--add-label` and `--remove-label` apply. |

- Setting `--status closed` transitions the issue to closed (stamps the close time
  and moves it to the cold partition) but records **no** reason — use `close
  --reason` for that. Setting a non-closed `--status` on a closed issue reopens it
  and lands on the status you asked for (`--status in_progress` → `in_progress`, not
  `open`).
- `creator` is provenance — set once at `create` and not editable here.
- **Output:** the updated `issueDTO`.

### `taskmgr close <id> [--reason <r>]`

Close an issue: set status `closed`, stamp the close time, optionally record
`--reason`, and move the file into the cold partition. Idempotent.

### `taskmgr reopen <id>`

Move a closed issue back to the active set, clear its closed timestamp/reason, and
set its status to `open`. No-op on an already-active issue. (To reopen directly into
another status, use `update --status`.)

Refused when the issue would close a dependency cycle with open issues, with
`blocked_by: dependency cycle: <id> -> … -> <id>; this issue is closed, so remove another
step of it with 'taskmgr dep rm'`.

### `taskmgr dep add <dependent> <blocker>`

Record that `<dependent>` is blocked by `<blocker>`. Idempotent; rejects
self-dependency and any edge that would create a cycle.

Refused while `<dependent>` stores a blocker that names no issue (TASK-STORAGE-SPEC
§10). The message names that stored value and the repair: `blocked_by: stored value "<value>" is
not a valid issue ID; remove it with 'taskmgr dep rm'`, or
`… references an issue that does not exist; …` for a valid ID. The message names the
command and prints no command line: the value is stored text, not something to paste
into a shell. `rel add` does the same for a stored `related` value, naming `rel rm`.

A duplicate, a self-edge or a dependency cycle that `<dependent>` already stores refuses
the add in the same form, because the caller passed none of them:

| Stored fault | Message |
|---|---|
| Duplicate blocker | `blocked_by: stored duplicate dependency "<value>"; remove it with 'taskmgr dep rm'` |
| Self-edge, or a cycle through a stored blocker | `blocked_by: stored dependency cycle: <id> -> … -> <id>; remove it with 'taskmgr dep rm'` |
| Duplicate `related` value (`rel add`) | `related: stored duplicate reference "<value>"; remove it with 'taskmgr rel rm'` |
| `related` value that is the issue itself (`rel add`) | `related: stored value "<id>" names the issue itself; remove it with 'taskmgr rel rm'` |

A fault is stored when the list has it without `<blocker>`. One the add itself introduces
keeps its bare message: `blocked_by: issue cannot block itself`, or
`blocked_by: dependency cycle: <id> -> … -> <id>` for an edge that closes a cycle.

### `taskmgr dep rm <dependent> <blocker>`

Remove a blocking dependency. Removing one that is not present succeeds and
writes nothing — the file is not rewritten and `updated` is not bumped
(SDK-SPEC §4, the shared no-op contract of the four edge commands). A removal is never
refused for the values that stay in the list (TASK-STORAGE-SPEC §10), and `<blocker>`
may be a stored value that is not an ID.

### `taskmgr rel add <a> <b>`

Record a non-blocking **related** link between `<a>` and `<b>`. Idempotent;
rejects a self-link and a dangling reference. The relationship is **symmetric**:
the edge is stored on `<a>` and the inverse is derived on read, so the link shows
from both issues. (No cycle check — related is non-blocking.)

### `taskmgr rel rm <a> <b>`

Remove the related link between `<a>` and `<b>`. Removes the edge from **both**
sides so the link is fully severed (the primary `<a>` must be writable; the
inverse side is best-effort and skipped if `<b>` is closed). Removing a link that
is not present writes nothing, as for `dep rm`.

### `taskmgr comment add <id> [body] [options]`

Append a comment to an issue's sidecar. The body comes from the positional
argument or `--file`.

| Option | Default | Meaning |
|---|---|---|
| `--author <a>` | `$USER` | Comment author. |
| `--agent <a>` | detected (§1.1) | Coding agent writing the comment. |
| `--session <s>` | detected (§1.1) | That agent's session id. |
| `--file <path>` | — | Read the body from a file (`-` = stdin). |

- Empty bodies are rejected. Bodies are sanitized (trailing whitespace stripped,
  CRLF normalized) so they store as readable block scalars.
- **Output (JSON):** `commentDTO` for the new comment (including its `id`), so
  callers can use the id for a later `comment edit` or `comment rm`.

### `taskmgr comment list <id> [more ids...]`

Print the comments of each named issue: the same as `show <id> --comments`, in both
output modes. `comment <id>` without a subcommand does the same, and `comments` is an
alias of `comment`. `comment <id> <text>` writes nothing: it is misuse, and the message
names `comment add`. Adding the comment was rejected, because `<id>` is recognised by its
dash alone and a mistyped subcommand must never write.

- **Output (JSON):** an array of `issueCommentsDTO` (§6), one element per ID in argument
  order.

### `taskmgr comment edit <id> <comment-id> [body] [options]`

Append a revision that supersedes an earlier comment (`replaces`). The original
stays in the log; readers render the newest revision. Same body source and options
as `comment add`. The body must be non-empty — use `comment rm` to delete.

- **Output (JSON):** `commentDTO` for the new revision comment.
- A revision records **its own** provenance, not the revised comment's
  (TASK-STORAGE-SPEC §4.4 rule 8).

### `taskmgr comment rm <id> <comment-id> [options]`

Delete a comment: append a tombstone that retracts the target (`replaces` it with
no body). The original stays in the log as history; the resolved view omits it.
Idempotent. Takes the options of `comment add` except `--file`; they record who wrote
the tombstone.

---

## 5. Catalog & discovery commands

| Command | Output |
|---|---|
| `taskmgr labels` | Distinct labels in use, sorted. |
| `taskmgr statuses` | The valid status values, in display order. |
| `taskmgr types` | The valid issue types, in display order. |
| `taskmgr version` | Version, commit, build date (`{"version","commit","date"}` in JSON). `taskmgr --version` and its short form `-v` print the human line too. |
| `taskmgr commands [name...]` | Machine-readable catalog of every command: name, purpose, flags and a usage example, derived from the live command tree, and the shape of its `--json` output (§5.2). With names, only those entries (§5.2). YAML by default; `--json` for JSON. |
| `taskmgr guide [topic...]` | The how-to, one part per job (§5.1). Bare, it prints the job list, the package overview fragments and the issue link form, not the whole guide. Owned and emitted by the binary: hand-maintained prose (unlike the derived `commands`), and conformance tests keep the statuses and types it lists and the flags it names in step with the live tree. Plain text to stdout; `--json` wraps it as `{"guide": "..."}`. The root help and the `init` success output both point at it. |

### 5.1 Guide topics

The guide is in named parts, and a part is one **job** — filing an issue, finding
work, recording progress, reading output in a script — never one concept. The
reader arrives knowing what it is about to do and not which of this tool's ideas
that touches, so a roster of concepts costs it a translation step and, when it
guesses wrong, a second fetch to correct the guess.

**With no argument it prints the job list**: which job maps to which command, the
topics this store's packages own, and where the rest of the surface is. The list
itself carries no built-in section text, and the tool describes itself in one opening
line; the bare output also prints the packages' overview fragments, and the rule for
the [issue link form](#links): an issue named to the user in a reply is written
`taskmgr://<store>/issue/<id>`, with the name of the store that resolved filled in, and the
bare id everywhere else. The rule sits in the overview and in no
job because a caller names issues to its user after any job. A package topic's line
carries the `summary` its manifest declared (HOOK-SPEC.md §3.7), and names the
package when it declared none — the list is what a caller routes on, so each line
has to say what the topic is for. This is the one part every
caller receives on every run whatever it came to do, and it is spent on routing
because routing is the expensive part — the guide's own prose is a small fraction
of a caller's context beside what it spends working out which parts it needs.
The link-form rule is the one rule that teaches instead of routing. It is built in, not
a package `overview:` fragment, because the link form is the tool's own: the overview
fills in the name of the store that resolved, and states the local-store case where none
has a name, which a fragment would have to repeat and keep correct in each store
separately. Every caller pays for its few lines, also where no handler opens the link.

The job list is **generated** from the sections the binary carries and the
fragments this store's packages contribute, so a job cannot be added without being
named. It is deliberately **not** the complete roster: `packages`, and a fragment a
package placed into a job, are both reachable without being listed, because neither
is a job anyone sets out to do. `--list` is the complete roster, and the job list
names it.

**With arguments it prints exactly the topics named**, in the order they were named
— the caller composes the slice it wants rather than accepting this command's order.

A job's output is meant to be **sufficient**: a caller that names one should not
need a second. So the fragments a package placed into that job (HOOK-SPEC.md §3.7)
print with it, after the built-in text, each under a heading naming its package —
the reader has to be able to tell a convention of this store from a rule of the
tool.

| Topic | Selects |
|---|---|
| *(none)* | The job list, the packages' overview fragments, and the issue link form. |
| a job id | One built-in section, then every package fragment placed into it. |
| `pkg:<package>:<id>` | One package's fragment, its `overview` one included. |
| `packages` | Every package fragment at once, and nothing built in. |

| Option | Default | Meaning |
|---|---|---|
| `--list` | off | Print the topic roster instead of the guide: id, kind (`core`/`package`), and one line of contents. `--json` gives `guideTopicDTO[]` (§6). |

Where the rules of the store or of a package cannot be read — the store does not open, a
package is not installed or does not load — every form except `--list` ends with a section
`NOT IN THIS GUIDE` that names each one and the reason.

**This command does not fail on the state of the machine.** No store resolving, a
`use:` entry naming an uninstalled package, a fragment whose file is missing — each
is reported in the output, and the exit code stays `0`. The reader is an agent that
pastes this output into its own instructions before it acts, so a non-zero exit
denies it the whole guide in order to report one missing part. HOOK-SPEC.md §3.7
states the rule this is the command surface for: fail-closed protects a write from
running without its gate, and a guide is not a gate.

Three consequences, all normative:

- **An unknown core topic exits `1`.** No package can make one exist, so naming one
  is only ever a mistake in the caller, catchable when it is written. The error
  **suggests the job that holds what was asked for** when one is close — the names
  callers guess are this tool's own words used elsewhere, so a caller reaching for
  a command name (`ready`) or a concept the guide no longer files under (`model`)
  lands on a near miss rather than a dead end.
- **An unknown `pkg:` topic exits `0`** with a line saying it is not available here.
  Whether a package is installed is a property of the machine, so refusing would
  turn a colleague's missing install into a failed command.
- **A placement naming no job exits `0`** and is reported in the job list, with the
  fragment still reachable by its own id. A package whose prose names a job this
  binary has since renamed is a documentation mismatch, and must stay one: failing
  its manifest would stop its hooks, turning that mismatch into refused writes for
  every store using it (HOOK-SPEC.md §3.7).

### 5.2 Command output shapes

The entry of a command that prints JSON under `--json` carries `output`, the shape of
what it prints. A command that prints none has no `output` key.

| Key | Value |
|---|---|
| `type` | `object` or `array` — what the top level of the result is. |
| `items` | For an `array`, the JSON type of each element: `object` or `string`. |
| `fields` | The fields of the object, or of each element of an array of objects, in print order. Absent for an array of strings. |
| `with_flag` | Present when a flag replaces the shape: one entry per flag, carrying `flag` (the flag name, no dashes) and that shape's own `type`, `items` and `fields`. `guide --list`, `import --batch` and `create --from` are the three. A flag that only *narrows* the shape is not listed: `show --fields` prints a subset of the fields of `show`, so a field the catalog does not mark `optional` is absent there when it was not selected, and `show --comments` does the same. |

A field carries `name`, `type` (`string` \| `integer` \| `boolean` \| `array` \|
`object`), `items` for an array, `optional: true` when the field is omitted while
empty, and its own `fields` when it is an object or an array of objects — so a nested
`refDTO` or `commentDTO` is listed where it occurs. A timestamp is a `string`
(RFC 3339). An array that is not `optional` is printed as `[]` when it is empty, never
as `null`.

`recursive: true` replaces `fields` on a field whose object, or whose every element,
has the fields of the object the field itself is in. `children` of `tree` is the one:
each child is a tree node again, to any depth.

```yaml
- name: create
  output:
    type: object
    fields:
      - {name: id, type: string}
      - {name: store, type: string, optional: true}
      - {name: hints, type: array, items: string, optional: true}
      - {name: warnings, type: array, items: string, optional: true}
```

**With arguments the catalog carries only the entries named**, in catalog order under
the same top-level keys, so one command's fields cost one entry and not the whole
catalog. A name is the entry's `name`, which makes a subcommand one quoted argument:
`taskmgr commands show "comment add"`. An unknown name exits `1` as a misuse and names
the entries it is a word of or a prefix of — `add` suggests `comment add`, `dep add`
and the rest.

§6 is the home of what each field **means**; the catalog carries only names and types.
It exists because a caller in another project has the binary and not this document,
and a guessed field name fails silently: `jq` prints nothing and exits `0`.

The field list, its order and `optional` are reflected from the Go type, never
written by hand. The link from a command to that type is one table in
`cmd/commands_output.go`, so a new command that prints JSON owes a row there. A row
keys a shape by command and flag (`with_flag`); a shape that changes with anything
else — a second flag, the number of arguments — is not in the catalog until it has a
key of its own.

Not carried: the `hook_denied` error object of §6, which is printed at exit `1`, and
the `output` of `commands` itself.

---

## 6. JSON output shapes

Stable `snake_case` DTOs. Optional fields are omitted when empty. `taskmgr commands`
serves the field names and types of each command from the binary (§5.2).

**`issueDTO`** — emitted by `list`, `search`, `ready`, and nested in others:

```json
{
  "id": "proj-3k9f2x", "store": "my-project", "title": "…", "status": "open", "type": "bug",
  "priority": 1, "assignee": "hans", "creator": "hans",
  "agent": "claude-code", "session": "81735307-43f7-458b-a4c5-fe1602ffc6d6",
  "labels": ["area:x"],
  "parent": "proj-x2h6pa", "blocked_by": ["proj-7m2q8d"], "related": ["proj-9tv3ke"],
  "created": "2026-06-01T10:00:00Z", "updated": "2026-06-04T09:00:00Z",
  "closed": "2026-06-05T08:00:00Z", "close_reason": "fixed"
}
```

`store` is the registry name of the store the issue came from, **omitted for a local
store**, which has no registry entry to take a name from. It is what makes a merged
result set from several stores unambiguous; the ID does not, because a prefix is
derived from the project directory name, so two projects whose directories share a
name share a prefix (CONFIG-SPEC §5).

**`createResultDTO`** — emitted by `create`: `{id, store, hints, warnings}`. `store` is
as in `issueDTO`, for the same reason; `hints` and `warnings` are the hook output below.

**`refDTO`** — a lightweight reference (no body): `{id, title, type, status, priority}`.

**`commentDTO`** — `{id, author, agent, session, created, replaces, body}` where `id`
is the comment's random token (`^[0-9a-z]{8}$`); `author`, `agent`, `session` and
`replaces` are omitted when empty. `agent` and `session` are the coding-agent
provenance of **this document** (§1.1). The `comments` array (in `detailDTO`) is the **resolved** log: each
`replaces`-chain collapsed to its newest revision, tombstoned comments omitted.

**`issueCommentsDTO`** — `{id, comments}`, the keys of `detailDTO` that `show --comments`
prints; `comments` is omitted when empty. Emitted by `comment list` and `comment <id>`,
always as an array.

**`detailDTO`** — `issueDTO` plus: `description`, `body_external` (bool, omitted
when false), `parent_ref` (`refDTO`), `blocked_by_refs`, `related_refs`,
`blocks`, `children` (each `refDTO[]`), and `comments` (`commentDTO[]`). Emitted
by `show`, always as an array. `description` is always the complete body; `body_external` only says
it was read from the content sidecar rather than the `.md`
(TASK-STORAGE-SPEC §4.6). `issueDTO` carries no description, so list-shaped
output is unaffected by body size.

**`blockedDTO`** — `issueDTO` plus `blocked_by_refs` (`refDTO[]`, always present).
Emitted by `blocked`. The array is empty for an issue whose open blockers cannot be read.

**`treeDTO`** — `issueDTO` plus `ready` and `blocked` (both bool, always present) and
`children` (`treeDTO[]`, omitted when empty). Emitted by `tree`.

**`whereDTO`** — emitted by `where`: `{kind, store, store_path, project_path}`. `kind`
is one of `local` | `central` | `override_name`, or `none` when nothing resolves; it
mirrors the engine's `ResolveKind` (SDK-SPEC §1) verbatim, so the override distinction
is not lost. `store` is the registry name, omitted for a local store, which has none.
`store_path` is the resolved store directory, and `project_path` the project the store
tracks (the store's parent for a local store); both are omitted when `kind` is `none`:

```json
{ "kind": "central", "store": "my-project",
  "store_path": "/home/you/.taskmgr/stores/my-project",
  "project_path": "/home/you/dev/my-project" }
```

**`storeEntryDTO`** — emitted by `store list`, one per registry entry:
`{project_path, store, store_path, health, detail}` (the project path, the registry name, the
resolved store directory, `ok` | `dangling` | `broken` — §2.1 — and why the store
directory could not be read). `health` is always present; it mirrors the engine's
`StoreHealth` (SDK-SPEC §1). `detail` is omitted unless the read failed.

**`storeMoveDTO`** — emitted by `store move`, describing the store after the move:
`{store, store_path, project_path}` (the registry name, the store directory, and the
project it now tracks).

**`configKeyDTO`** — emitted by `config keys`, one per supported key:
`{key, scope, writable, description}`. `scope` is `store` | `global`. It is the static
catalog, so the same array is returned wherever the command runs.

**`configValueDTO`** — emitted by `config get`, `config set` and `config unset`:
`{key, value, writable}`. `value` is the empty string for an unset key (and after
`unset`).

**`configListDTO`** — emitted by `config list`: `{scope, path, keys}` where `keys` is a
`configValueDTO[]` and `path` is the file the values came from.

**`packageDTO`** — emitted by `package add` (the one entry) and `package list` (an
array): `{name, path, scope, status, detail, hooks, guide, shadowed}`. `name` is the
package name — the `name:` given, or the base name of `path:`; `path` is the directory it
resolves to on this machine; `scope` is `store` | `global`; `status` is `ok` | `missing`
| `broken` (§2.3). `detail` explains a status that is not `ok` and is omitted otherwise,
`hooks` and `guide` count the hooks and the guide fragments the package contributes
(HOOK-SPEC §3.7), and `shadowed` marks an entry whose name or directory an earlier one
already claimed (HOOK-SPEC §3.5). An entry that does not resolve has no directory: its
`path` is the `path:` as written, and empty where the entry has none. A row reporting a
defect of the file's package keys rather than an entry carries the key as `name` and the
config file as `path`.

**`packageRemovedDTO`** — emitted by `package rm`: `{name, path, scope, config}`. `name`
is the package name the removed entry contributed, `path` its `path:` as written and
omitted for a `name:` entry, `scope` is `store` | `global`, and `config` is the file the
entry left. It is deliberately not a `packageDTO`: `status`, `hooks` and `guide` describe
a package a configuration uses, and this one no longer does.

**`repoDTO`** — emitted by `package repo list` (an array):
`{name, path, url, packages, used, detail}`. `name` is the repository's directory name
under `<taskmgr home>/packages` and `path` that directory; `url` is the clone's `origin`
and is omitted when git cannot report one; `packages` names what it provides, sorted, and
is always present; `used` names those the per-user config uses (§2.4); `detail` explains
a repository that provides nothing (§2.4).

**`repoAddedDTO`** — emitted by `package repo add` (one object) and `update` (an array):
`{name, path, url, packages}`, with `name`, `path` and `url` as in `repoDTO`. `packages`
names what the repository provides and is omitted when empty; `update` never carries it.

**`repoRemovedDTO`** — emitted by `package repo rm`: `{name, path, still_used}`, with
`name` and `path` as in `repoDTO`. `still_used` names the packages of the removed
repository that the per-user config still uses, and is omitted when there are none. Each
one is a `use:` entry that no longer resolves (§2.4), so the key is deliberately not
`packages`: a caller reading that key as "what was removed" would take the broken
references for cleaned-up ones.

**`syncInitDTO`** — emitted by `sync init`: `{machine, branch, path, remote}`. `machine`
is the machine ID, `branch` is `machine/<machine>`, `path` is `<central_root>/stores`, and
`remote` is the URL `origin` publishes to, without its user and password (§2.5).

**`syncDTO`** — emitted by `sync`: `{machine, branch, committed, commit, pushed}`.
`committed` says whether this run made a commit, and `commit` is its full SHA, omitted
when `committed` is `false`. `pushed` says whether this run pushed; a run that made no
commit can still push one an earlier, failed push left behind.

```json
{"machine": "laptop", "branch": "machine/laptop", "committed": true,
 "commit": "3f9c2a1e4b7d8c6a5f0e1d2c3b4a59687f6e5d4c", "pushed": true}
```

**`guideTopicDTO`** — emitted by `guide --list` (an array):
`{id, kind, summary, package, scope, into, detail}`. `kind` is `core` for a section
the binary owns and `package` for one a package contributes; `package` and `scope`
name where a `package` row came from and are omitted for a `core` one; `into` is the
job the fragment prints inside and is omitted when it declared none; `detail`
explains a fragment that could not be read. The rows are in print order, so the
roster and the guide agree about sequence.

**`edgeResultDTO`** — emitted by `dep add`, `dep rm`, `rel add` and `rel rm`:
`{op, from, to}`. `op` is one of `dep_add` | `dep_remove` | `rel_add` |
`rel_remove`, and `from`/`to` name the two issues: a dependency reads from the
dependent to its blocker, a related link from the side the edge is stored on to
its peer.

**`commentDeleteDTO`** — emitted by `comment rm`: `{op, issue_id, comment_id}` with
`op` always `comment_delete`.

The `op` values of both are the engine's own log operation names (the `op`
constants in `sdk/tasks/log.go`), so one operation carries one name in the
JSON and in the records.

**`hookDTO`** — emitted by `hook list` (an array): `{id, event, when, run, package,
scope}`. `id` is the **effective** id `pkg:<package>:<hook>` (HOOK-SPEC §3.2), so it is
the value a `hook_denied` error reports and the logs record. `when` is omitted when
empty. The array is in run order.

**Hook output ([HOOK-SPEC.md](HOOK-SPEC.md) §6.2).** A mutation that runs hooks surfaces
their output alongside the normal result. On success the JSON carries optional
`"hints": [string]` (advisory notes from any hook that ran) and `"warnings": [string]`
(post-hook failures, which never fail the write). This holds for **every** mutation
that runs hooks, `import --run-hooks` included, in both its single-envelope and
`--batch` forms — `--json` is the contract for the adapter driving an import, and
a post-hook that failed on an imported issue must not leave exit 0 and a result
object with no trace of it. A pre-hook **denial** exits `1` and
prints a structured error:

```json
{ "error": "hook_denied", "event": "pre-close", "hook": "pkg:repo-policy:tests-before-close",
  "issue_id": "proj-3k9f2x", "exit": 1, "reason": "3 unit tests failing",
  "hints": ["run `make fmt` before retrying"] }
```

A set refused by `create --from` carries `"entry"` (the 1-based position in the file)
and `"ref"` (omitted when the entry has none) instead of `"issue_id"`, since the issue
never existed.
