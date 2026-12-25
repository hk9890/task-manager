# Monitoring & Logging

How to read a captured `taskmgr` run. Structured logs on stderr are the only monitoring
mechanism. Each record is written in one of four files, and the call that writes it
names its level and fields: `sdk/tasks/log.go` (`hook`, `write`, `io_error`),
`sdk/tasks/store.go` (`store_busy`), `sdk/tasks/registry.go` (`store_move_leftover`) and
`sdk/tasks/publishrun.go` (the `publish*` records).

## What `write` covers

`write` logs a lifecycle transition only. A comment, dependency or related-link edit logs
no `write`, so **`write` is not an audit of what changed on disk**: use the git history
of `.tasks/` for that.

## Hook timing

**Only pre-hooks hold the store write lock.** Filter on `event=pre-` for any query about
lock cost — a ranking over all `duration_ms` values mixes in hooks that hold nothing.

A `hook` value is the effective id `pkg:<package>:<hook>`
([HOOK-SPEC](specs/HOOK-SPEC.md) §3.2). Two packages may each declare a hook called
`doc-needs-path` — group on the whole value, never on the last segment.
`taskmgr hook list` maps a package back to the config file that named it.

The ceiling of a hook's run is
[HOOK-SPEC §3.1](specs/HOOK-SPEC.md#31-hook_timeout-top-level); what to do with a slow
pre-hook is [HOOK-SPEC §8](specs/HOOK-SPEC.md#8-concurrency-and-the-lock).

## Publishing

`taskmgr sync` and `sync init` log through the same logger. A background sync
([CLI-SPEC §2.5](specs/CLI-SPEC.md#25-publishing-the-central-stores)) discards its output,
so diagnose a failing one by running `taskmgr sync` by hand, captured as below.

Count real failures with `level=ERROR`, never with `msg=publish_error` alone: a publish
refused because another one runs is `publish_error` at info.

**Reading a hung or failed sync.** Capture it at debug, as below. Then:

- **Killed:** a run that ended has a last record of `publish`, `publish_init` or
  `publish_error`. A log with none of them is a process that was killed, by a Ctrl-C or
  a signal, at its last `publish_stage`. Whether the git it ran died with it depends on
  the platform and the signal
  ([SDK-SPEC § Publishing the central stores](specs/SDK-SPEC.md#8-publishing-the-central-stores)).
- **Hung:** the last `publish_stage` is where it is. A push killed at its time limit logs
  `publish_git cmd=push exit=-1` with `error`. An HTTPS push that git aborts itself for
  low speed logs git's exit status and its `stderr`. The limits are SDK-SPEC's
  ([§ Publishing the central stores](specs/SDK-SPEC.md#8-publishing-the-central-stores)).
  A hang in `commit` with `publish_lock_wait` names the store a long write or a slow
  pre-hook holds ([Hook timing](#hook-timing)); it ends in `publish_error` at the wait
  limit.
- **Failed:** the `publish_error` record names the stage; the last `publish_git` warn of
  the failed command carries git's `stderr`. After a failed push, read the one with
  `cmd=push` first: the `ls-remote` that asks the remote for its tip comes after it and
  can fail too, with the same cause. A failure after the commit, or in the push, keeps
  the commit local: `head` names the commit that is not on the remote yet, and
  `committed` says whether this run made it. The next sync tries the push again, and
  succeeds once what the error names is fixed.

```bash
TASKMGR_LOG=debug taskmgr sync 2> sync.log
grep 'msg=publish_stage' sync.log | tail -1            # where it is, or where it stopped
grep -E 'msg=publish_(git|error)' sync.log | grep -v 'level=DEBUG'  # what failed, with git's stderr
grep 'msg=publish ' sync.log                           # the summary of a run that succeeded
```

## Format & configuration

For the CLI:

- **Level.** Set it with `TASKMGR_LOG`
  ([CLI-SPEC § Environment variables](specs/CLI-SPEC.md#environment-variables)); capture
  at `debug`.
- **Format.** Always `slog`'s text handler — human-readable key/value. The CLI has no
  JSON log mode.
- **Destination.** Always stderr, never mixed into `--json` on stdout. It is the
  invocation's stderr writer: the process's for a real run and the caller's buffer under
  `cmd.Run`, so an in-process test can assert on a record. There is no destination
  setting; redirect at the shell.

This is environment-controlled and needs no entry in the store's `config.yaml`.

An SDK embedder picks its own format and sink with `tasks.WithLogger`
([SDK-SPEC § 1](specs/SDK-SPEC.md#1-opening-a-store), the `Option` bullet).

## Capturing and aggregating

Measuring means capturing stderr and aggregating the record fields:

```bash
TASKMGR_LOG=debug taskmgr close <id> --reason done 2> run.log

# Which pre-hooks hold the write lock longest?
grep 'msg=hook' run.log | grep 'event=pre-' |
  sed -n 's/.*hook=\([^ ]*\).*duration_ms=\([0-9]*\).*/\2 \1/p' |
  sort -rn | head

# How many writes were blocked, how many hooks broke, how many post-hooks failed?
grep -c 'decision=deny'  run.log
grep -c 'decision=error' run.log
grep -c 'decision=warn'  run.log
```
