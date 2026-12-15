# Running

**Local delta —** call the Skill tool with `run` for the generic launch-and-drive flow;
everything below is this repository's delta and wins where the two disagree. What each
command *does* is `taskmgr <command> --help` and [user-guide/](user-guide/); the automated
suites are [TESTING.md](TESTING.md)'s, and reading a captured run is
[MONITORING.md](MONITORING.md)'s.

Tracker work is outside this file: filing, updating and closing this project's own
issues uses the installed `taskmgr` against the real `task-manager` store, which the
central registry binds to this checkout (`taskmgr store list` shows it).

## Run the checkout, never the installed release

A `taskmgr` on `PATH` is whatever `make install` or `go install` last put there — not this
working tree.

```bash
go build -o bin/taskmgr ./cmd/taskmgr   # then invoke ./bin/taskmgr
mise run taskmgr -- ready               # builds first, then runs in YOUR shell's directory
```

Every other `mise run` task runs at the project root, which is the wrong store for a
reproduction.

## Point every run at a scratch store first

`taskmgr` resolves a store before it does anything else, and **both fallbacks reach real
data**:

- **Walk-up** finds the first `.tasks/` at or above the working directory. A worktree under
  `.claude/worktrees/` sits *inside* the repository, so a run from one walks up into the
  main checkout and operates on its store.
- **The central registry** answers when no `.tasks/` is found — that is `~/.taskmgr/`, your
  own tasks.

So isolate both halves before running anything that writes:

```bash
export TASKMGR_HOME=$(mktemp -d)        # a throwaway registry; the real ~/.taskmgr is untouched
scratch=$(mktemp -d)
./bin/taskmgr -C "$scratch" init --local --prefix demo   # .tasks/ in $scratch, which the hook recipe below writes into
./bin/taskmgr -C "$scratch" create --title "First task" --type feature --priority 1 --json
./bin/taskmgr -C "$scratch" where       # prints kind/store/project — confirm before you write
```

`where` never errors and never writes; run it whenever you are unsure which store a
directory resolves to.

## Reproduce a reported bug

1. Build the checkout, and isolate as above.
2. Rebuild the reporter's store shape with `init` + `create` — a store is plain files, so a
   fixture is a few commands, and the state is inspectable with `cat` between steps.
3. Replay the exact invocation, flags included. `--json` is the stable surface; the human
   table is not.
4. Read the exit code and stderr together: an error is `taskmgr: <message>` on stderr at
   exit `1`; under `--json` a hook denial prints the `hook_denied` object on stdout
   instead. `TASKMGR_LOG=debug` adds structured records on stderr
   ([MONITORING.md](MONITORING.md)).

## Drive a hook by hand

Write a package into the scratch store, add it, then trigger the transition:

```bash
mkdir -p "$scratch/.tasks/packages/probe"
cat > "$scratch/.tasks/packages/probe/taskmgr-package.yaml" <<'EOF'
version: 1
hooks:
  - id: probe
    event: pre-close
    run: ["sh", "-c", "echo refused >&2; exit 1"]
EOF
./bin/taskmgr -C "$scratch" package add --path packages/probe
./bin/taskmgr -C "$scratch" hook list           # the effective chain, in run order
./bin/taskmgr -C "$scratch" close <id>          # exits 1, prints the hook's reason
./bin/taskmgr -C "$scratch" close <id> --json   # the structured hook_denied error
```

The denial names the hook `pkg:probe:probe`, so a reproduction that spans several
packages still says which one refused.

A write that hangs waits on the store write lock, which another writer, a pre-hook of
another command or a publish staging the central stores can hold, or runs a hook, pre
or post. A `hook`
record is written only when the hook ends, so a hanging hook has none until
`hook_timeout` ends it, and none at all with `hook_timeout: 0`. Read the `hook` records
after the run ([MONITORING.md § Hook timing](MONITORING.md#hook-timing)). A sync that hangs: read the
`publish_stage` and `publish_lock_wait` records
([MONITORING.md § Publishing](MONITORING.md#publishing)).
