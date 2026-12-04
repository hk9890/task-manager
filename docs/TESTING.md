# Testing

`mise` is the canonical surface; `make` covers only fmt/vet and L1/L2. One-screen
map of the layers: [implementation/TESTING-STRATEGY.md](implementation/TESTING-STRATEGY.md);
the rules are below.

```bash
mise run fmt                # rewrite formatting; the gates run fmt:check, which only reports
mise run vet
mise run lint
mise run test               # L1 + L2, both modules
mise run test:integration   # L3 + L4 (integration build tag), both modules
mise run test:all           # test + test:integration
mise run check:docs         # the doc gate (docs/DOCUMENTING.md)
mise run quality            # pre-commit: fmt:check, vet, lint, check:docs, L1/L2, build:all, fuzz seeds
mise run quality:full       # pre-handoff: quality + L3/L4
```

`make` fallback: `make test` (both modules), `make test-sdk` / `make test-cli` for
one, `make vet`, `make fmt`, `make fmt-check` (fails instead of rewriting).

L3 and the subprocess half of L4 sit behind the `integration` build tag, so a
plain `go test ./...` skips them. Raw equivalent:
`go test -race -tags=integration ./...`, once per module. The CLI's in-process
tests — anything asserting on what a command printed — run untagged through
`cmd.Run` ([§ Conventions](#conventions)).

The tag also carries the few L2 tests whose **cost** puts them out of the fast
loop — `sdk/tasks/edge_bounds_slow_test.go`, which fills a relation list to its
256-item bound twice. Tag an L2 test for cost only when it dominates the default
suite, name the reason in its file comment, keep it in `quality:full`, and add
its file to `costTaggedL2` in `sdk/tasks/test_layout_test.go`.

A change is not green until `quality:full` passes; it covers everything
`.github/workflows/ci.yml` checks **except** two that run only in CI because they
reach the network: the vulnerability scan (`mise run vuln`), and the check that the
`toolchain` line in `go.work` is the newest patch of a supported Go minor
(`mise run check:go`). Run them
by hand to check early.

Two coverage tasks are **manual** and gate nothing: `mise run test:coverage`
(every layer, threshold `COVERAGE_THRESHOLD`, default 75) and
`mise run test:coverage:summary` (least-covered functions per module, then every
uncovered `file:start-end` range; the profile stays in `coverage.out` in each
module). Reach for the summary: it names the lines no test runs. Read coverage as
where to look, not as a verdict: a covered line **ran**, and nothing says a test
asserted its behaviour.

## Conventions

- Tests sit next to the code (`sdk/tasks/*_test.go`).
- Test pure logic at L1: a file with no FS import and no `*Store` method
  ([CODING.md § Where changes go](CODING.md#where-changes-go)). Use L2 on `vfs.Mem` for
  store orchestration and error paths.
- Write a `sdk/tasks` test as black-box (`package tasks_test`). Use `package tasks`
  only when the test must reach an unexported identifier, and then take its store and
  `vfs.Mem` from `newMemStore(t)` in `sdk/tasks/memstore_test.go`.
- Fixtures: `sdk/tasks/internal/storetest` — `.Mem()` for L2 (`.MemFS()` also
  returns the `vfs.Mem` that `AssertStoreInvariants` takes), `.TempDir(t)` for L3,
  `.NewRawFixture(t, root)` to write raw bytes into a `.tasks/` tree (malformed
  frontmatter, a hand-seeded `closed/` entry), and `.RawInto(t, s, fs)` to write them
  into a store on `vfs.Mem`. Never hand-roll a real `.tasks/`:
  the raw fixture is what you reach for instead. `cmd/` tests can't import it;
  they use the public `Store` API, or the built binary at L4.
- **Deterministic time:** `Store.now` inside package `tasks`, `tasks.WithClock`
  at construction from `cmd/` and external consumers. Never assert the wall clock,
  and never set a clock after construction — a test that must move time gives its
  `WithClock` closure state the test still owns.
- **Naming:** a test function is `TestSubject_Behaviour`
  (`TestRemoveDep_Absent_WritesNothing`), and a test file separates words with
  underscores (`store_move_test.go`), except where it mirrors a source file of the
  same name.
- A test in `sdk/` that touches a real disk is L3 and belongs in an `_l3_test.go`
  file behind `//go:build integration`, whatever the subject is. The default
  `mise run test` of `sdk/` must stay disk-free.
  `TestTestLayout_DiskTestsFollowConventions` (`sdk/tasks/test_layout_test.go`)
  fails on a tagged file without the `_l3_test.go` name and on an untagged file
  that creates a temp directory.
  - **Exception — `TestMain` in `sdk/tasks/main_test.go`** creates one empty temp
    directory as `TASKMGR_HOME`, so no test reads the developer's `~/.taskmgr`.
  - **Exception — tests that read only the module's own source files**, such as
    `sdk/tasks/importboundary_test.go` and the layout test above, stay untagged:
    they guard the fast suite, so they run in it.
  - **Exception — the seam packages** `sdk/tasks/internal/vfs`,
    `sdk/tasks/internal/exec` and `sdk/tasks/internal/env`: a test behind
    `//go:build integration` that touches the real disk or spawns processes may
    sit in a file named after the seam source file or the function it tests
    (`os_test.go` for `os.go`, `copytree_internal_test.go` for `copyTree`)
    instead of `_l3_test.go`. Only the file name is exempt: the tag is still required.
- A test in `cmd/` follows the two speeds of L4. An in-process
  `cmd.Run(args, stdout, stderr) int` test is the default for anything whose
  subject is what a command printed; it is untagged and may build its store in
  `t.TempDir()`. Fork the binary only when the process itself is the subject:
  exit codes as the shell sees them, stdin, signals, or two processes contending
  the store lock. A forked test sits in a `*_cli_test.go` file behind
  `//go:build integration` and uses the harness in `cmd/harness_cli_test.go`.
  The CLI spec conformance suite (`cmd/spec_cli_conformance_test.go`) forks the
  binary under its own name. `cmd.Run` drives package-level state, so a test that
  calls it never uses `t.Parallel`.
  `TestTestLayout_ForkingTestsFollowConventions` (`cmd/test_layout_test.go`) fails
  on a tagged file that holds a test under any other name, and on an untagged
  `*_cli_test.go` file.
- Assert errors with `errors.Is` against the sentinels; validation failures are
  `*ValidationError` with a `Field`, query parse failures `*ParseError` with a `Pos`.
- **TDD:** write the layer-appropriate failing test first, then implement.
- **Durability:** assert the parent-directory fsync through the `fsyncDirFn` seam
  in `sdk/tasks/internal/vfs`, from an internal test file in package `vfs`. A test
  that only checks the call returned nil passes with the fsync deleted, because a
  lost directory entry shows up on the next crash and never in the return value.

## Spec conformance

The `spec_*_conformance_test.go` suites cover only the sections their headers
name; the spec-update rule is [REVIEWING.md § Blocking](REVIEWING.md#blocking).
