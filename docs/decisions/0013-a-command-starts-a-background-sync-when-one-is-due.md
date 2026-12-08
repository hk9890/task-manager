# 0013: After `sync init`, any `taskmgr` command starts `taskmgr sync` in the background when one is due

A mirror that is published only when a person remembers to sync is out of date most of the
time. Each command checks a few small files and, when `sync_interval` has passed, starts one
short-lived `taskmgr sync` process that it does not wait for. No process outlives its sync.

Rejected: a timer per machine (systemd, launchd, cron), because each machine needs its own
setup, which is as easy to forget as the sync. Rejected: a daemon, for the reasons of
decision 0001. Rejected: syncing inside the command, because a push can take minutes.
