# 0003: `taskmgr sync` publishes the central stores of a machine as a read-only mirror, on a git branch that only this machine pushes

A central store is a store kept under the per-user central root and found through the registry,
not inside a project
([CONFIG-SPEC §3](../specs/CONFIG-SPEC.md#3-central-root--registry--mappingyaml)).

One writer per branch makes every push a fast-forward, so nothing is merged. The cost: a mirror
cannot be edited where it is read.

Rejected: merging issues across machines, because it needs a merge rule per field and per file of
an issue, and a store on two machines no longer has one writer. Rejected: git `merge=union`,
because a field edited on both sides comes out with both values. Rejected: a server, because it
is a daemon and an account to run. Rejected: a file-sync tool such as Syncthing or Dropbox,
because every copy is writable and a concurrent change becomes a conflict copy the engine never
reads.
