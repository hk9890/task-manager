# Coding

What a change to this repository needs in order to work.

## Build & test

`mise run build` builds `./bin/taskmgr`. The test tasks and the gates are
[TESTING.md](TESTING.md)'s.

One task per `mise run`: trailing words become arguments to the first task, so
`mise run fmt vet lint` runs `fmt` with two bogus paths instead of three tasks.

## Single-writer rule

Only `sdk/tasks` — through `internal/vfs` — touches files under `.tasks/` and
`<central_root>/stores/`, and only it runs the git that publishes the central stores.
`cmd/` and every consumer go through the SDK API
([decision 0002](decisions/0002-one-engine-is-the-only-code-that-touches-a-store.md)). **Within `sdk/tasks`, only the three
seams `internal/vfs` (disk), `internal/exec` (processes: hooks and git), and `internal/env`
(user environment — CONFIG-SPEC) may import `os`/`syscall`;** the pure core imports
none of them. Enforced by `sdk/tasks/importboundary_test.go`. The rule is SDK-only:
`cmd/` is the process boundary and uses `os` directly for args and exit codes.

## Reading git

Code that runs git decides only on its exit status and on plumbing output (`rev-parse`,
`ls-remote`, `symbolic-ref`, `config --get`). It never matches git's stderr or a
porcelain message: git translates them, and a new release may reword them. git's message
goes into an error or a log record as text to pass on, never as a value to compare.
Where only a message would tell a case apart, ask git a plumbing question instead, as
the publish's divergence check does in `sdk/tasks/publishrun.go` (`ls-remote`, then
`merge-base --is-ancestor`). A test against real git holds to the same rule: it asserts
the sentinel and the refs git leaves behind, never git's text.

## Where changes go

| Change | Goes in |
|---|---|
| CLI command / flag | `cmd/`, registered with `rootCmd.AddCommand` in its own file's `init()`; calls the SDK, never the FS, git or any store file — except that it reads input files (`--from`, `--file`, `--description-file`), and `package repo add`/`update`/`list` run git and touch the package directory. A selector every subcommand of a group reads is that group's own *persistent* flag (`configFlags` on `config`), which also makes it accept in both positions |
| Stored field / store behaviour | `sdk/tasks` (`model`/`frontmatter`/`validate`/`store`) |
| Filter-expression language | `sdk/tasks/internal/query` (pure; no `os`, no `tasks` import) |
| Any disk operation | `sdk/tasks/internal/vfs` (the seam) — never inline `os` elsewhere |
| Spawning a process the engine runs — a hook, or git to publish the central stores | `sdk/tasks/internal/exec` (the process seam) — never inline `os/exec` elsewhere |
| Reading the environment (home, any `TASKMGR_*`, the hostname) | in `sdk/tasks`, `internal/env` (the env seam) — never inline `os.Getenv`/`os.UserHomeDir` elsewhere; in `cmd/`, which cannot import it, `cmd/env.go`, enforced by `TestEnvReads_GoThroughTheSeam` |
| Store resolution / global config / registry | `sdk/tasks` (`resolve.go` pure matching; `config.go`/`registry.go` shell, via the vfs/env seams) — see [CONFIG-SPEC](specs/CONFIG-SPEC.md) |
| Hook packages: the format, `use:` resolution, the `argv[0]` rule | `sdk/tasks` (`packages.go` pure; `packageload.go` reads a package directory) |
| Hook compilation / orchestration | `sdk/tasks` (`hooks.go` compile+validate, `hookrun.go` run, `hookpayload.go`) |
| Pure logic (`ids`, `ready`, `refs`, `resolve`) | its own file in `sdk/tasks`, no FS import **and no `*Store` method** → unit-tests at L1 |
| Repo tooling that ships with neither binary | `scripts/<name>/` — its own `main` package, stdlib only, run from a `mise` task |

## Guide sections

`guideSections` in `cmd/guide.go` is the text `taskmgr guide` prints.

- Add a section only for a *job* someone sets out to do, never for a concept the tool
  has, and only if it is true of every store. Put content that fails either test in a
  package guide fragment ([HOOK-SPEC §3.7](specs/HOOK-SPEC.md#37-guide-fragments)).
- Add it only if it names a CLI mechanic a caller would otherwise get wrong.
- Give it an `id` and a one-line `summary`. The summary is its line in the job list that
  every bare `taskmgr guide` prints, so write it with care.
- Change the text of an existing section only to keep it true.
- The fixed text of the bare overview, before and after the job list in `cmd/guide.go`,
  routes.
  Add a line that teaches only for a rule every caller needs after any job, in every
  store, and state in [CLI-SPEC §5.1](specs/CLI-SPEC.md#51-guide-topics) why a package
  `overview:` fragment cannot carry it.

## How to test

Which layer a test belongs in, and its fixtures: [TESTING.md](TESTING.md).

## Modules

Two modules, root (the CLI) and `sdk/`, wired by the committed `go.work`. Run
`mise run tidy` after changing imports. Authoritative:
[ARCHITECTURE-SPEC §4](specs/ARCHITECTURE-SPEC.md#4-modules).
