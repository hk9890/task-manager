# Troubleshooting

Every error goes to stderr prefixed `taskmgr: `, leaves stdout empty, and exits `1` —
except a hook denial under `--json`, which prints a `hook_denied` object on stdout. This
page covers the errors that need more than their message.

## `no .tasks directory found — run 'taskmgr init' to create one`

Nothing resolved for this directory: no `.tasks/` at or above it, and no registry entry
covering it.

```bash
taskmgr where     # which store resolves here; exits 0 when none does
```

If you expected a central store, run `taskmgr store list` and read two columns:

- **PROJECT** — you are probably standing outside the path that is mapped, or the project
  has moved (`taskmgr store move --relink --to <name>` re-points it).
- **HEALTH** — a `dangling` row is an entry whose store directory is gone. Resolution
  skips it, which is why you get this message and not a more specific one
  ([Where your tasks live](stores.md#how-a-directory-picks-its-store) has the health
  values).

**When the row says `dangling`, do not create a new store.** The entry still claims this
project, so `taskmgr init` refuses. `taskmgr init --local` would succeed, and its new
`.tasks/` would sit in front of the entry: `taskmgr where` reports `local`, and if the
store directory ever comes back its issues stay invisible behind the empty one you just
made. Repair the entry instead
([below](#central-store-name-is-registered-but-its-directory-is-gone)).

## `central store "<name>" is registered but its directory is gone`

You selected it with `--store-name`, and the registry entry is there but the directory it
points at is not — the `dangling` row from `store list`, named explicitly instead of
walked past.

```bash
taskmgr store list                  # the STORE PATH column says where it should be
```

Put the directory back at that path if you have it — a backup, another machine, a
misfired `mv`. If the store is really gone, drop its entry from
`<central_root>/mapping.yaml` (default `~/.taskmgr/mapping.yaml`) by hand; leaving it
there keeps the entry claiming its project.

## `central_root "~/…" is …, which holds no stores`

Your `central_root` starts with `~`. Versions up to v0.18 read that as `~/.taskmgr`, so your
stores are below it. Run the `config set` the message prints to keep them there, or move
`mapping.yaml` and `stores/` to the new place it names. Do not run `taskmgr init`: it would start an empty store.

## `the move of this project's store to central store "<name>" was interrupted`

`taskmgr store move --central` was killed while it moved the store to another filesystem.
Nothing is lost: the message names two whole copies. Rename `.tasks.moved` back to `.tasks`,
delete the `.incoming-<name>` directory the message names, and run the move again.

## `central store "<name>" is not a finished store … (no config.yaml)`

The store directory is there but its `config.yaml` is not, so it is not something
`taskmgr` will open — `store list` marks the row `broken`. Your issues are untouched: they
are the `.md` files sitting in that directory.

This is what a half-finished `store move` leaves behind, or a hand edit. Restore the file
with the ID prefix your issues already carry — the part before the dash — and the store
resolves again. Take `<store path>` from the STORE PATH column of `taskmgr store list`:

```bash
ls <store path>/                              # proj-3k9f2x.md, proj-8mq04b.md, …
printf 'prefix: proj\n' > <store path>/config.yaml
taskmgr store list                            # the row reads ok again
```

Any hook packages the store used are gone with the old file; name them again with
`taskmgr package add` ([Hooks](hooks.md)).

## `issue not found: proj-xxxxxx`

The ID does not exist in this store. Three usual causes:

- **It was invented.** IDs are random, never sequential; find one with `list` or `search`.
- **It belongs to another store.** Run `taskmgr config get prefix`: a prefix different
  from the ID's proves another store. The same prefix does not prove this store, because
  two stores can share one — check `taskmgr where` against the store name the ID came
  with ([Working on another project's store](stores.md#working-on-another-projects-store)).
- **You are looking at closed work.** `show` finds closed issues fine, but `list` and
  `search` exclude them unless you pass `--all`.

## `parse error at byte 7: unexpected character '='`

A filter expression is malformed. The byte offset points at the token that broke it. The
three common ones:

- `=` instead of `==`.
- An unquoted multi-word value: write `text ~ "drill nav"`, not `text ~ drill nav`.
- An operator the field does not take — `text` only accepts `~`, and `status` only `==`
  and `!=`. [Filtering and search](queries.md) has the table.

An expression that parses but matches nothing is not an error; it prints an empty list.

## `TASKMGR_DIR is set … but is no longer supported`

Unset it. Run from inside the project, or register the store centrally and select it with
`--store-name`.

## A command is refused by a hook

```
taskmgr: pre-close denied for proj-3k9f2x by hook "pkg:repo-policy:tests-before-close": 3 unit tests failing
```

There is a gate ([Hooks](hooks.md)). The message after the colon is the hook's own reason —
fix that, then retry. There is no bypass flag by design.

**Read the hook's id to find the package.** The id is `pkg:<package>:<hook>`, so the
middle part names the package that supplied the gate. `taskmgr hook list` prints every
hook that gates this store in the order it runs, with the file that named its package.

If **every** write is failing with a configuration error instead, one of the packages
will not load — it is not installed, holds no `taskmgr-package.yaml`, or an entry in it
is malformed. `taskmgr package list` names it and says which. Reads keep working, so you
can still `list` and `show` while you fix it. If the failure follows you into *other*
projects too, the entry is in your own `~/.taskmgr/config.yaml`, not the project's.

A git merge can leave a config file with two `use:` keys, which also stops every write.
`package rm` cannot edit such a file: open it and put all entries under one `use:` key.

If a write simply hangs, a pre-hook is running and holding the store lock. It is bounded by
`hook_timeout` ([Hooks](hooks.md#rules-worth-knowing-before-you-write-one)).

## `taskmgr ready` is empty but I have open issues

`ready` is derived from the dependency graph, not from the status field. An issue is
missing from it if:

- it has an open blocker — `taskmgr blocked` shows what is holding each one;
- its status is not `open` (`in_progress`, `deferred` and `blocked` are all excluded);
- it is a `doc`, which is never work.

`taskmgr list -q 'ready'` is the same set; `taskmgr list` shows everything active.

## An issue vanished from `list`

Closing moves the file into the store's `closed/` directory, and `list` and `search` read only active work
by default. Add `--all`, or ask for it: `taskmgr list -q 'status == "closed"'`.
`taskmgr show <id>` finds it either way, and `taskmgr reopen <id>` brings it back.

A reopen that fails with `dependency cycle: a -> b -> a` would leave both issues blocked
for good. The first step belongs to the closed issue, which you cannot edit: remove a later
one with `taskmgr dep rm b a`, then reopen.

## Two commands at once

Writes serialize on a lock over the whole store, so a second writer waits rather than
corrupting anything. Reads never take the lock. If a command seems stuck, look for a hook
(above) or another `taskmgr` process holding it.

## Getting more detail

```bash
TASKMGR_LOG=debug taskmgr close <id> --reason done 2> run.log
```

`debug` records every committed write and every hook invocation with its decision and
duration, on stderr. `--json` output on stdout stays clean, so you can capture both
separately.
