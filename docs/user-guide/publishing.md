# Publishing your stores

This page covers publishing this machine's central stores to a private GitHub repository.

Only central stores are published — the ones under `<central_root>/stores/`, by default
`~/.taskmgr/stores/` ([Where your tasks live](stores.md)). A project's own `.tasks/` already travels with that
project's repository.

## What you get, and what you do not

- **A mirror, not a shared tracker.** The repository is a copy to read. Change a ticket on
  the machine that owns its store; the next `taskmgr sync` publishes the change.
- **One branch per machine:** `machine/<machine-id>`. Two machines never write to one
  branch, so a sync never merges and never needs your attention.
- **Full history.** Every sync that finds a change is one commit, so the branch log is the
  history of your stores.

## Set it up once per machine

You need `git` installed. The steps below use the GitHub CLI, `gh`; any git remote you can
push to works the same way.

1. **Name the machine.** The default is the hostname, lowercased and cut at the first
   dot: `Hans-Laptop.local` becomes `hans-laptop`. Set a name to be sure two machines
   never share one:

   ```bash
   taskmgr config set machine_id laptop --global
   ```

   A name is lowercase letters, digits and `-`, starting with a letter or digit, at most
   63 characters.

2. **Create a private repository**, once, from any machine:

   ```bash
   gh repo create taskmgr-stores --private
   ```

3. **Point the stores at it:**

   ```bash
   taskmgr sync init --remote git@github.com:<you>/taskmgr-stores.git
   ```

   This makes `<central_root>/stores/` a git repository on the branch `machine/laptop`.
   Running it again with the same URL changes nothing.

4. **Publish:**

   ```bash
   taskmgr sync
   ```

Repeat steps 1, 3 and 4 on every other machine, with its own name and the same URL.
`taskmgr sync init --help` and `taskmgr sync --help` list the switches.

To look at what a machine published, browse its `machine/<machine-id>` branch on GitHub,
or clone it: `git clone --branch machine/laptop <url>`.

## Everyday use

Once `sync init` has run, you do not need to remember to sync. After any `taskmgr`
command, when 2 hours have passed since the last sync or attempt, `taskmgr` starts
`taskmgr sync` in the background and returns at once. Its output is discarded. A sync
that keeps failing is tried again once every 2 hours, not on every command.

When the last successful sync is more than 24 hours old, every command prints one
warning line on stderr, after its own output, or before the help when the command was
misused:

```
taskmgr: warning: the last sync of the central stores was 3 days ago, more than sync_warn_after 24h; run 'taskmgr sync' to see why
```

Run `taskmgr sync` to see the reason, then fix it with [When sync refuses](#when-sync-refuses).
When the line ends `a sync has started in the background` instead, that command has just
started one: wait for it, as a `taskmgr sync` run meanwhile is refused.

A background sync never opens a passphrase dialog. A push that needs one fails, and the
warning appears; run `taskmgr sync` at a terminal to see what it needs.
stdout and the exit code are unchanged, so a script that reads `--json` is not affected.

Change the two limits, or turn either off with `0`, in the per-user config:

```bash
taskmgr config set sync_interval 30m --global     # start a background sync more often
taskmgr config set sync_warn_after 0 --global     # no warning
```

To stop background syncs on this machine, set `sync_interval` to `0`.

You can still run `taskmgr sync` whenever you want the mirror up to date. It commits what changed and
pushes it. With nothing new it prints `Nothing to publish: no change since the last sync`, commits
and pushes nothing, and makes no network call; it only records when it ran. `--json` reports
what it did, for a script that runs it.

Only one sync runs at a time; a second one fails at once and names the one running. A
push that is stopped for taking too long keeps its commit, and the next sync pushes it. Sync only reads
your tickets; it never changes them. `taskmgr sync --help` and
[When sync refuses](#when-sync-refuses) give the limits.

To see what a sync is doing, or where a slow one is stuck, run it with
`TASKMGR_LOG=debug taskmgr sync`: each step and each git command it runs are printed on
stderr, the last one naming where it is. `--json` output on stdout is not affected. A
token in your remote URL is never printed — not in these lines, not in an error, and not
in what `sync init` prints.

A sync that fails, or one held up by a busy store, can print log lines on stderr before
its `taskmgr:` message, even without `TASKMGR_LOG`. A script reads the exit code, and the
`--json` output on stdout, not the first line of stderr.

Every sync commit is made as `taskmgr`, with the e-mail `<machine-id>@taskmgr.invalid`,
whatever git identity your machine has. Your own name and e-mail never reach the
repository.

## When sync refuses

| Message says | What happened | What to do |
|---|---|---|
| not set up for sync | `sync init` has not run on this machine, or was interrupted | run `taskmgr sync init --remote <url>` |
| has no remote "origin" | the remote was removed after `sync init` | run `taskmgr sync init --remote <url>` |
| no machine ID can be derived from the hostname | this machine's hostname gives no usable name | set one with `taskmgr config set machine_id <id> --global` |
| is not on a branch | the stores' git work tree was checked out on a single commit by hand | check out `machine/<machine-id>` again with the `git checkout` the message prints |
| another machine publishes under this machine ID | two machines use one name, or this machine was set up again from scratch | pick a new name with `taskmgr config set machine_id <id> --global`, run the `git branch -m` the message prints, then `taskmgr sync`. git's own message follows, naming what the remote refused |
| was rewritten in ... after it was published | the stores' branch was amended or reset by hand after a sync, so the remote holds a commit the branch no longer has | run the `git reset --soft` the message prints, which keeps every store file, then `taskmgr sync` |
| machine_id changed since 'taskmgr sync init' | you renamed the machine after setting it up | set the old name back, or run the `git branch -m` the message prints |
| sync publishes only from machine/... | the stores were already a git repository on another branch, such as `main`, or a `sync init` stopped part-way | run what the message prints: `sync init` again, or a `git checkout` or `git branch -m` |
| is a git repository of its own | a store, or a directory in one, has its own `.git`, so git cannot publish its files | move that `.git` out of the stores directory, run the `git rm --cached -f` if the message prints one, then `taskmgr sync` |
| is a symbolic link | a file or directory in the stores is a link, and git would publish the link and not what it points to | put what it points to in place of the link, or move the link out of the stores directory, then run `taskmgr sync` |
| is damaged and 'git init' does not repair it | a file in the stores' `.git` is damaged | move the `.git` the message names away and run `taskmgr sync init --remote <url>` again. The history starts again, so use an empty remote or a new `machine_id` |
| git is not on PATH | git is not installed, or not on this shell's `PATH` | install git |
| could not run git | git is installed but could not start, for the reason the message gives | fix that reason, such as the permissions of the stores directory |
| already publishes to | `sync init` was given a different URL from the first time | to publish to the new URL, run the `git remote remove origin` the message prints, then the same `sync init` again |
| already publishes to ... with other credentials | `sync init` was given the same URL with a new user or token in it | run the `git remote set-url origin` the message prints, with the new URL |
| is not a valid machine ID | the name breaks the rule in step 1 | set a valid name |
| another taskmgr sync is running | a sync or `sync init` is running on this machine, with the process ID and start time the message gives | wait for it and run `taskmgr sync` again; a process that is no longer there holds nothing, so the next sync runs |
| push of machine/... failed | the push did not reach the remote, or could not log in, or the remote refused it; git's own message at the end says which. A sync never lets git ask for a password | run the `git push` the message prints, to see what git asks. For a login: for GitHub over HTTPS, run `gh auth setup-git`; for a token in the URL, set a new one with `git remote set-url origin`; for ssh, give this user a key ssh can use with no passphrase prompt. Then run `taskmgr sync` again; the commit was kept |
| push timed out after 10m0s | the remote did not finish receiving the push in 10 minutes: no network, a remote that does not answer, or a push too large for the connection | check the connection and run `taskmgr sync` again; the commit was kept |
| gave up after waiting 2m0s for the write lock of store | another `taskmgr` on this machine kept writing to that store, or a hook of its kept running, for 2 minutes | let it finish and run `taskmgr sync` again |

`sync` never overwrites what is on the remote. When it refuses, the remote still holds
everything it held before.
