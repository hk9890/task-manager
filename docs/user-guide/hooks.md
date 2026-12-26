# Hooks

A hook is a script `taskmgr` runs when an issue changes state. A **pre-hook** can refuse
the change — "no closing a feature until the tests pass". A **post-hook** reacts after it
has already happened — send a notification. Either can hand back a short note for whoever
made the change.

## Hooks live in packages

Put a hook in a **package**: a directory that holds a manifest and the scripts its hooks
run. A configuration then lists the packages it uses.

Make the directory inside the store directory (`.tasks/` for a local store; `taskmgr where`
prints the path) and write the manifest:

```
<store>/packages/doc-policy/
├── taskmgr-package.yaml
└── hooks/doc-path.sh
```

```yaml
# taskmgr-package.yaml
version: 1
hooks:
  - id: doc-needs-path
    event: pre-create
    when: 'type == "doc" && !(label ~ "path:")'
    run: ["./hooks/doc-path.sh"]
```

Then tell a store to use it:

```bash
taskmgr package add --path packages/doc-policy
taskmgr package list                            # every package that gates this store, and whether it loads
taskmgr hook list                               # every hook that gates this store, in the order it runs
taskmgr package rm --path packages/doc-policy   # the directory itself is left alone
```

## Getting packages onto your machine

Packages are distributed in a **package repository**: a git repository whose top-level
directories are packages. Cloning it is installing it.

```bash
taskmgr package repo add git@github.com:you/task-manager-packages.git
taskmgr package repo list        # what is installed, and what each one provides
taskmgr package add doc-policy
```

Installing and using are separate on purpose: a repository can provide ten packages while
you gate your stores with two.

Keep them current with one command — every installed repository, or one by name:

```bash
taskmgr package repo update
taskmgr package repo rm task-manager-packages   # delete the clone
```

git does not ask for a user name or a password during the clone and the update. For a
private repository, set up a git credential helper first, such as `gh auth setup-git`, or
use ssh with a key that needs no prompt.

A clone or an update that takes more than 10 minutes stops with `timed out after 10m0s`.
Check the connection to the remote, then run the command again. A clone that timed out
leaves nothing to clean up.

- A repository's name comes from the URL's last part, minus `.git`. Use `--as <name>`
  when two repositories would land on the same one.
- If two installed repositories provide a package with the same name, `package add <name>`
  refuses it and tells you which two. Remove one of them, or keep the copy you want inside
  the store directory and name it by path (below).

## A package can teach as well as refuse

A gate teaches by refusing. The agent files, is denied, reads the reason and retries —
which works, and costs a round trip for every rule it has not met yet.

Give the package prose and it states the rule up front. There are two places to put it,
and the difference is when the reader gets it:

```
doc-policy/
├── taskmgr-package.yaml
├── guide/paths.md      ← arrives with `taskmgr guide filing`
└── hooks/doc-path.sh
```

```yaml
version: 1
guide:
  - id: paths
    into: filing
    file: ./guide/paths.md
  - id: reviewing
    file: ./guide/reviewing.md
    summary: turn a review's findings into issues, one per defect
hooks:
  - id: doc-needs-path
    event: pre-create
    when: 'type == "doc" && !(label ~ "path:")'
    run: ["./hooks/doc-path.sh"]
```

```bash
taskmgr guide                       # the job list — `filing` is marked as having your rules
taskmgr guide filing                # the job, with your section printed inside it
taskmgr guide pkg:doc-policy:paths  # your section on its own
taskmgr guide packages              # every package's text, and nothing built in
```

**`into:` is the one to reach for.** `taskmgr guide` prints a list of jobs, and a caller
about to file an issue runs `taskmgr guide filing`. A fragment placed into that job arrives
with it, under a heading naming your package, so the reader gets your rule at the moment it
is about to break it — and a caller doing something else pays nothing for it. Your job's
line in the list says the store adds rules, so nobody has to guess that it does.

Name the job you are adding to. If it does not exist in the version someone is running,
your fragment is still reachable by its own id, the guide says so, and **your hooks keep
running**. A documentation mismatch never becomes a refused write.

**A topic your package owns takes a `summary:`.** With no `into:`, the fragment is a
job of its own, and `taskmgr guide` lists it beside the built-in jobs. The one-line
`summary:` is that line — it is what a caller reads to decide whether to open the
topic, so say what the job is. Without one the line only names your package. It is
capped at 96 bytes and must be one line; the rest goes in the fragment.

**`overview:` is for a rule with no job to hang it on**, one that governs every command in
the store. `taskmgr guide` with no argument prints it to every caller, so it is capped at
1 KiB, and a package that puts its only rule there is charging every caller for something
most of them cannot use.

Either way, a `guide:` fragment is capped at 8 KiB.

The prose and the gate ship in one directory at one version, so they cannot drift apart.
Write the fragment as instructions to whoever files the issue, and say what the gate will
refuse — a reader who knows the rule does not have to discover it by being denied.

A fragment is a Markdown file **inside** the package, and an absolute path is refused — a
package has to survive being copied to another machine. Nothing about a guide can fail a
command: a fragment whose file is missing is reported in the output, and `taskmgr guide`
still exits `0`.

A package may carry prose with no `hooks:` at all — that is the ordinary shape for a
convention worth stating but not mechanically checkable.

### Relative run paths

A hook runs with the project root as its working directory, and that root differs on every
machine. So:

- A relative first element of `run` that contains a `/` resolves inside the package,
  wherever the package was put.
- Every other element of `run` passes through unchanged.
- A first element with no `/` is a `PATH` lookup, so `["sh", "-c", "…"]` finds your shell.

### Writing the entries

`run` is a list, one argv element per item, because a hook is executed **directly — there
is no shell**, so there is no quoting rule to guess at. For a pipeline or a `&&`, ask for
a shell: `run: ["sh", "-c", "make lint && make test"]`.

`when` takes the same filter expressions as `taskmgr list -q`
([Filtering and search](queries.md)), evaluated against the issue *as it would be after
the change*. It scopes a hook; it does not decide which event fires.

`id` is required, and must not contain `:`. Everywhere a hook is named — a refusal,
`taskmgr hook list`, the logs — it appears as `pkg:<package>:<id>`, so the name always
says which package to open.

### Naming a package that lives in the project

A package can live inside the store, where it travels with the repository:

```bash
taskmgr package add --path packages/repo-policy
```

The path is relative to the store directory, and has to stay inside it — an absolute path is
refused, because it names a place only your machine has and would resolve to nothing in
every clone. A package that comes from a package repository is named with
`taskmgr package add <name>` instead.

## Which file names the package: the project's, or yours

Two files carry a `use:` list, and `taskmgr package` picks between them the same way —
`--global` selects the second:

| File | Applies to | Travels |
|---|---|---|
| the store's `config.yaml` | that project | committed with the repository, so it binds everyone and every agent working in it |
| your `~/.taskmgr/config.yaml` | **every** store on this machine | nowhere — it is yours alone |

Put a rule the data's integrity depends on in the store's file. Keep the per-user file for
personal ergonomics — a reminder, a notification, a local lint — because a colleague and CI
will never see it.

- **Your machine's packages run first**, then the project's. First deny still wins, so a
  machine-wide gate is the one that surfaces when both would refuse.
- **Naming the same package in both files runs it once**, from your file. `taskmgr package
  list` marks the project's entry `shadowed` so the duplicate is visible rather than
  puzzling. Two *different* directories under one package name shadow the same way: a hook
  is named `pkg:<package>:<id>`, so one name is one package.
- **`taskmgr hook list` is the answer to "what gates this store"**, because neither file
  can tell you on its own — the hooks are in the packages the two files name.

A store cannot switch inherited packages off. The escape hatch is editing your own file.
For `hook_timeout` the store's value wins, then yours, then the 2s default. A package
cannot set it: the limit is how long everyone else waits for the lock, so it stays yours.

## The eight events

Each change fires one pre-event before the write and one post-event after it:

| The change | Pre-event | Post-event |
|---|---|---|
| a new issue | `pre-create` | `post-create` |
| an edit that does not open or close it | `pre-update` | `post-update` |
| it becomes closed | `pre-close` | `post-close` |
| it stops being closed | `pre-reopen` | `post-reopen` |

**Events are keyed on what happened, not on which command you typed.** `taskmgr close` and
`taskmgr update --status closed` both fire `pre-close`, so a gate cannot be sidestepped by
picking a different verb. An edit that also closes the issue is a close, and the hook sees
the complete proposed issue including the other changes.

A change that would alter nothing writes nothing and fires nothing.

## What a hook receives, and what it says back

**In:** one JSON object on standard input, then the stream closes.

```json
{
  "schema": 1,
  "event": "pre-close",
  "issue_id": "proj-3k9f2x",
  "old": { "…the issue before…" },
  "new": { "…the issue as it would be written…" }
}
```

`old` is `null` for a create. Both carry the issue's fields and its `description`, and
**an empty field is left out** rather than sent empty — `description` included, so a
validator that reads the body has to treat "absent" as "no body" instead of expecting an
empty string.

Five environment variables also arrive: `TASKMGR_HOOK_EVENT`, `TASKMGR_HOOK_ID`,
`TASKMGR_ISSUE_ID`, `TASKMGR_STORE` (the absolute path to the store) and
`TASKMGR_PAYLOAD_SCHEMA`. The working directory is the project root. If that
directory has been deleted — which a store kept outside the project outlives — the hook
runs in the store directory instead, so your tasks stay writable. A hook that needs one
of the two whatever happens should read `TASKMGR_STORE`.

**Out:** the exit code is the decision, and the message is stdout, or stderr if stdout is
empty.

| Exit | A pre-hook | A post-hook |
|---|---|---|
| `0` | allow — any message is a **hint**, passed along as advice | ok, same |
| `1`–`125` | **deny** — the message is the reason shown to the caller | a warning; the change already happened |
| anything else | the hook itself broke (missing, killed, timed out) — treated as a deny | a warning |

A hook that starts a background process redirects its output, as in
`warm-cache >/dev/null 2>&1 &`. Otherwise the command waits up to two seconds for it, and with `hook_timeout: 0` until it
ends.

A hook never edits the issue. It decides, or it reports. If a gate wants a label added, it
denies and says so, and the caller adds it and retries — which is exactly the loop an agent
can follow on its own.

## A worked example

Refuse to close an epic that still has open children:

```sh
#!/bin/sh
# epic-policy/hooks/epic-children.sh — pre-close
children=$(taskmgr list --json \
  -q "parent == \"$TASKMGR_ISSUE_ID\" && status != \"closed\"") ||
  { echo "cannot list the epic's children" >&2; exit 1; }
open=$(printf '%s' "$children" | jq length)
[ "$open" -eq 0 ] || { echo "epic still has $open open children" >&2; exit 1; }
```

The hook finds the store from its working directory. If the project directory is gone,
`taskmgr list` does not find this store. When it fails, the hook denies with a message
that says so.

```yaml
# epic-policy/taskmgr-package.yaml
version: 1
hooks:
  - id: epic-children
    event: pre-close
    when: 'type == "epic"'
    run: ["./hooks/epic-children.sh"]
```

A denial reaches the caller as a message and exit code `1`, and as a structured error under
`--json`:

```json
{ "error": "hook_denied", "event": "pre-close", "hook": "pkg:epic-policy:epic-children",
  "issue_id": "proj-3k9f2x", "exit": 1, "reason": "epic still has 2 open children" }
```

A set refused by `taskmgr create --from` never had an issue, so its error carries
`entry` (the position in the file, from 1) and `ref` (when the entry has one) in place
of `issue_id`.

Hooks run in the order they are listed. The first pre-hook to deny stops the chain and
nothing is written; hints from the ones that already ran are still passed along.

## Rules worth knowing before you write one

- **A pre-hook holds the store's write lock while it runs.** Every other `taskmgr` command
  that writes to this store waits. `hook_timeout` (default `2s`) bounds that wait — plus a
  fixed 2-second grace for a hook that ignores the first signal, so the real ceiling is
  ~4s at the default. Raising it to run a test suite on close serializes all writes for
  that long; a slow check is usually better as a post-hook, or left to CI. A set filed
  with `taskmgr create --from` holds the lock for the `pre-create` hooks of all its
  issues in one stretch, so its ceiling is that figure times the number of issues.
- **Start with the cheap hooks**: fast structural checks — a required section, a label's
  shape — and post-hook notifications. A test suite on close earns its lock time only by
  its feedback: the agent that closes the issue learns in the same call that the work is
  not green, with a reason to act on, not later at commit or push.
- **In a set, a `pre-create` hook sees issues that do not exist yet.** `create --from`
  runs every gate before it writes anything, so the `parent` or `blocked_by` of the
  issue in the payload can name another issue of the same set. `taskmgr show` on that
  ID answers *not found*. A gate that looks a referenced issue up must allow when it is
  not there, or it denies every set.
- **Pre-hooks fail closed.** A missing script, a bad command, a timeout — all deny. This is
  the point: a gate you can skip is not a gate, and **there is no bypass flag**. To relax
  one, edit the package, or `taskmgr package rm` it.
- **A package that will not load blocks every write** until you fix it, with a clear
  configuration error naming it. That includes a package you have not installed: a
  `use:` entry says the project depends on it, so `taskmgr` stops rather than running
  with the gate quietly absent. Reads are never affected, so you can still `list`,
  `show` and `taskmgr package list` your way out, and `taskmgr package rm <name>` takes
  the entry back out without needing the package to load. A bad entry in your own file
  blocks writes in *every* project on the machine.
- **Never run a `taskmgr` mutation from a hook.** A pre-hook would deadlock against the
  lock it is already holding, and a post-hook would trigger further hooks. Read-only
  commands are fine — the example above is one.
- **Post-hooks cannot undo anything.** The write has already committed; a failure is
  reported as a warning and nothing rolls back.
- Bulk `taskmgr import` skips hooks by default, so loading a hundred issues does not fire a
  hundred gates. Pass `--run-hooks` when you want them.

To see where the time goes, capture a debug log
([Troubleshooting](troubleshooting.md#getting-more-detail)).
