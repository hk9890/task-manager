# 0003: `taskmgr sync` publishes the central stores of a machine as a read-only mirror, on a git branch that only this machine pushes

One writer per branch makes every push a fast-forward, so nothing is merged. The cost: a mirror
cannot be edited where it is read.

Rejected: merging tickets across machines, because it needs a merge rule per field and per file of
an issue, and a store on two machines no longer has one writer. Rejected: git `merge=union`,
because a field edited on both sides comes out with both values. Rejected: a server, because it
is a daemon and an account to run. Rejected: a file-sync tool such as Syncthing or Dropbox,
because every copy is writable and a concurrent change becomes a conflict copy the engine never
reads.
