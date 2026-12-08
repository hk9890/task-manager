# AGENTS.md — task-manager routing

## Repository purpose

A lean, file-based task tracker: issues, dependencies, and ready-work as Markdown files
under `.tasks/`. Two Go modules — the cobra CLI (`taskmgr`) and a dependency-light SDK
(`sdk/tasks`) — over one storage engine, which is the only code that touches the store.

## Use-case routing

Every route below is **mandatory, not advisory**. Load the document BEFORE the first
action of that kind — loading it afterwards does not count, and no route becomes
skippable because the change looks small.

### Coding and file changes

**MUST read [docs/CODING.md](docs/CODING.md) before creating or editing ANY file under
`cmd/`, `sdk/`, or `scripts/`.** It holds where each kind of change goes, which the tree
does not show, and which seam a disk, process or environment call uses.

### Changing a decided design

**MUST read the records in [docs/decisions/](docs/decisions/) that bear on the change
before editing `sdk/`, `cmd/`, `docs/specs/`, or a store file under `.tasks/` or
`<central_root>/stores/<name>/`, `config.yaml` included.** Each holds a decision in force, and a change against one is the
user's call — name the record and ask.

### Research, planning, architecture — and finding anything at all

**MUST read [docs/OVERVIEW.md](docs/OVERVIEW.md) before your first `rg`, `grep`, `Glob`
or `ls` of the source tree, and before writing any plan or design for a change.** It is
the map, and it carries the search expressions that land on the right file first time.

### Writing project docs

**MUST read [docs/DOCUMENTING.md](docs/DOCUMENTING.md) AND invoke the
`instruction-writing:writing-project-docs` skill before creating or editing ANY Markdown
file under `docs/`, or `AGENTS.md`, `CLAUDE.md`, `README.md`, or `CONTRIBUTING.md`.**
A doc change is gated here, and some gaps in the set are deliberate.

### Testing and verification

**MUST read [docs/TESTING.md](docs/TESTING.md) before writing a test, before your first
`mise run test*` or `go test`, and before reporting a change as green.** Which layer a
test belongs in, and which gate makes a change green, are both fixed there.

### Running `taskmgr` by hand, or reproducing a reported bug

**MUST read [docs/RUNNING.md](docs/RUNNING.md) before running a `taskmgr` binary against
any store, and before reproducing a reported bug by hand.** A command run from this
repository writes to a real store.

### Reviewing a PR or a diff

**MUST read [docs/REVIEWING.md](docs/REVIEWING.md) before your first `git diff` or
`gh pr diff` run to judge a change, and whenever a review is requested.** It carries the
quality rules a finished change is held to, and what is not a finding here.

### Commit, branch, worktree, PR, merge

**MUST read [docs/CHANGE-WORKFLOW.md](docs/CHANGE-WORKFLOW.md) before any git command
that writes** — commit, branch, worktree, push — **before opening a PR, and before
merging one.** It carries how a change lands: branch, PR, review and merge.

### Tracker work

**MUST run `taskmgr guide filing` before filing or editing an issue in the
`task-manager` store, and `taskmgr guide progress` before updating or closing one.**
They carry the body sections the store refuses an issue without, and its closing rules.

### Release

**MUST read [docs/RELEASING.md](docs/RELEASING.md) before cutting a release**, and before
editing `.goreleaser.yaml`, `.github/workflows/release.yml`, or the `sdk` version pinned
in `go.mod`. It holds the tag order, the pin check and the dry run; a pushed tag cannot be
taken back.

### Diagnosing a failure, or inspecting what a past run did

**MUST read [docs/MONITORING.md](docs/MONITORING.md) before reading a captured
`TASKMGR_LOG` run, and before your first edit made in response to a failed `taskmgr`
command.** Most of what looks like a bug is visible in one run's records first.
