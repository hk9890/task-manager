# Where your tasks live

By default a store is central: it sits under your taskmgr home and is registered by name
for the project it tracks. It can also sit in the project itself. This page covers both
arrangements, how `taskmgr` decides which one answers, and how to move between them.

## The default: a central store

```bash
taskmgr init --store-name my-project
```

That creates the store under `~/.taskmgr/stores/my-project/` and records, in a registry,
that this project directory is tracked by it. Without `--store-name`, the name is the
project directory's name. Every command run inside the project finds the store, so any
directory in the project works.

The name is what makes this the default: an issue link names its store,
`taskmgr://my-project/issue/<id>`, so a link opens from anywhere
([Links](links.md)), and `--store-name` reaches the store from any directory.

## The alternative: a store in the project

```bash
taskmgr init --local
```

That creates `.tasks/` in the current directory, and you commit it. Every command walks
**up** from where you are standing until it finds a `.tasks/`. The tracker then branches
with the code, a pull request shows the task changes beside the diff, and a clone brings
the backlog with it. A local store has no registry name, so its issues have no links.

## How a directory picks its store

In order:

1. `--store-name <name>` — an explicit override, naming a registered central store. An
   empty value is refused, so an unset variable never picks another store. An
   issue link in an argument or flag names its store the same way, and wins over `--dir`
   and the directory you are standing in ([Links](links.md)).
2. **A local `.tasks/` found by walking up.** A local store always wins.
3. **The registry** — the entry whose project path is the closest ancestor of where you
   are standing.
4. Nothing, and the command says so.

```bash
taskmgr where          # kind (local / central / override_name / none), store path, project path
taskmgr where --json
taskmgr store list     # every registered project → store mapping, and its health
```

`where` never fails and never writes. Run it whenever you are unsure — especially before a
command that writes.

Each row of `store list` carries a health:

| | Means |
|---|---|
| `ok` | a usable store |
| `dangling` | the entry is registered, its store directory is gone — commands resolve past it |
| `broken` | the directory is there without its `config.yaml`, or could not be read — commands that resolve to it stop and say so |

A `dangling` or `broken` row is an entry to repair or delete by hand, not a store to
select. Both are what a half-finished move leaves behind.

A health is read from the store directory. If `store list` cannot read one — a
permission it was refused, say — the row is `broken` and the reason is printed under the
table (`detail` in `--json`); every other store is still listed. Fix the permission; do
not delete the entry, because the store is still there.

## Working on another project's store

`--store-name` works on every command, read and write alike, so any registered store
answers from anywhere.

```bash
taskmgr store list                        # the names to choose from
taskmgr --store-name reports ready        # read another project's work
taskmgr --store-name reports create --title "Export drops the BOM" --type bug
```

Prefer it to `-C <path>`: it takes a name, not the other project's location. This is what
lets an agent file a bug against a project it is not working in.

- **IDs belong to one store.** The prefix defaults to the project directory name, so two
  projects with the same directory name can share one. `--json` output carries the store name on every issue — keep
  the two together, and pass them together.
- **Hooks are the target project's.** A write runs the hooks configured in the store you
  named, with that project as the working directory, so a `create` can trigger checks in a
  repository you are not standing in ([Hooks](hooks.md)).

Only central stores are reachable by name. A project tracked by a local `.tasks/` is
reachable with `-C <path>`, or promote it — below.

## Moving a store

```bash
taskmgr store move --central --to my-project   # promote the local store here to central
taskmgr store move --rename  --to new-name     # rename the central store here
taskmgr store move --relink  --to my-project   # this directory is where that store's project moved to
```

`--central` deletes the local `.tasks/` with no prompt; commit the removal yourself.
Between two filesystems it copies the store first. When some old files cannot be deleted
afterwards, the move is still complete: the `store_move_leftover` log line names the
`.tasks.moved` directory that you can delete. `taskmgr store move --help` has the rest.

There is no `unlink` command. The registry is one short YAML file,
`<central_root>/mapping.yaml` (`~/.taskmgr/mapping.yaml` by default); delete an entry by
hand.

## Configuration

| What | Where |
|---|---|
| Your taskmgr home | `~/.taskmgr/`, or `$TASKMGR_HOME` if set (must be an absolute path) |
| Global config | `<home>/config.yaml` — `central_root` (a leading `~`, here and in the registry, is your home directory, not the taskmgr home), a fallback `hook_timeout`, the hook packages applied to every store on this machine, and `machine_id`, `sync_interval` and `sync_warn_after` ([Publishing your stores](publishing.md)) |
| The registry | `<central_root>/mapping.yaml` |
| Central stores | `<central_root>/stores/<name>/` |
| A store's own config | `<store>/config.yaml` — the ID prefix, `hook_timeout`, and this project's hook packages |
| Log level | `$TASKMGR_LOG` = `debug` / `info` / `warn` (default) / `error`, always to stderr |

Both config files are editable by hand and through `taskmgr config`:

```bash
taskmgr config keys                    # every settable key, and which file it belongs to
taskmgr config list                    # this store's config, with its path
taskmgr config list --global           # yours, machine-wide
taskmgr config set hook_timeout 5m
```

`--global` selects the per-user file and resolves no store, so it works from any directory.
The list of hook packages is a list rather than a value and has its own verbs,
`taskmgr package` — see [Hooks](hooks.md).

There is no home to create up front: everything has a built-in default, and the files are
written only by a command that needs to persist central state.

`$TASKMGR_DIR` is rejected; see
[Troubleshooting](troubleshooting.md#taskmgr_dir-is-set--but-is-no-longer-supported).
