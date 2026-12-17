# Reviewing

**Local delta —** call the Skill tool with `code-review` for the correctness pass; this file
is what a task-manager review must cover on top of it. A rule below states its condition in
full, or names the document that owns it: read that document, and flag what the change does
not respect. Where the skill and this file disagree, this file wins.

## Blocking

- **The normative spec for the touched area was updated in the same change.** Flag a
  behaviour or structural change whose spec the diff leaves unchanged; a mismatch between
  code and spec is a bug. The touched area names the spec:
  - a CLI command or flag, or a public `sdk/tasks` function, type or semantics → the
    matching one of [CLI](specs/CLI-SPEC.md), [SDK](specs/SDK-SPEC.md),
    [STORAGE](specs/TASK-STORAGE-SPEC.md), [QUERY](specs/QUERY-SPEC.md);
  - hook events, hook config or payloads → [HOOK](specs/HOOK-SPEC.md), and every other
    spec that specifies a part of the hook contract
    ([HOOK-SPEC §9](specs/HOOK-SPEC.md#9-surface-and-versioning) lists them);
  - the per-user config, the central registry, or store resolution →
    [CONFIG](specs/CONFIG-SPEC.md);
  - the project `config.yaml` → [STORAGE](specs/TASK-STORAGE-SPEC.md) §4.2;
  - a structural change (packages, a seam) →
    [ARCHITECTURE](specs/ARCHITECTURE-SPEC.md) §5.

  The `spec_*_conformance_test.go` suites cover the sections named in their own headers and
  nothing more, so an un-updated spec is a review finding, not a test failure.
- **A file added to `mayDeclareStoreMethods`, `mayImportVFS`, `mayImportEnv` or
  `mayImportExec` in `sdk/tasks/importboundary_test.go`.** The guard passes either way — that is the point of
  the maps — so this is where the pure-core boundary erodes. A file belongs on a list only
  when it genuinely cannot do its job over plain values, and being on one list is not a
  reason to add it to the other;
  [ARCHITECTURE-SPEC §5](specs/ARCHITECTURE-SPEC.md#5-the-engine) is the standard.
  Adding one to make a build pass is a blocking finding.
- **A disk, process, or environment call outside its seam** — an inline `os.Getenv` or
  `os/exec` in `sdk/tasks`, blocking even where the guard test does not reach it
  ([CODING.md § Single-writer rule](CODING.md#single-writer-rule) names the three seams).
- **A mutation that lengthens the in-lock path.** Pre-hooks and the write already run
  under the store `flock` ([HOOK-SPEC §8](specs/HOOK-SPEC.md)); work added there serializes
  every other writer, in every process.

## Also check

- **Test layer.** A test that breaks [TESTING.md § Conventions](TESTING.md#conventions)
  is a finding.
- **User-facing docs, in the same PR.** A change a user would notice — a new or changed
  command, flag, JSON field or error message — updates the page covering it in
  [user-guide/](user-guide/); a new package reaches
  [OVERVIEW.md § Repository layout](OVERVIEW.md#repository-layout). Flag a diff that has
  the change and not the page. `check:docs` only proves a cited path still exists — it can
  never prove a new one is cited.
- **Cross-module compatibility.** A change to a `sdk/tasks` exported symbol that `cmd/`
  now depends on has to survive `mise run verify:pin` at release time
  ([RELEASING.md](RELEASING.md)); flag one that will not.
- **Release signing, SBOMs and the release job.** A change to `sboms:` or `signs:` in
  `.goreleaser.yaml`, or to a step of the `release` job in `release.yml`, links a passing
  `workflow_dispatch` dry run of `release.yml` on its head commit; the PR snapshot job
  runs neither. That job holds a signing token and write access, so it runs only on a
  branch of this repository whose diff a maintainer has read. Flag one that does not.

## Quality rules

How finished code must look. Each rule is a condition to check on the diff, with the
correct form.

- **Flag structs**: a command in `cmd/` keeps its flag values in its own struct, named
  `<command>Flags` — `closeFlags`, `commentAddFlags`. Flag a struct that two sibling
  subcommands read; give each its own. The persistent-flag struct of a group, read by
  each subcommand of that group, is no finding
  ([CODING.md § Where changes go](CODING.md#where-changes-go) owns that mechanism), and
  neither is a struct type that two commands each hold in a variable of their own
  (`filterFlags` behind `listFlags` and `searchFlags`).
- **Package-level flag variables**: the only ones in `cmd/` are the `<command>Flags`
  structs, the persistent-flag struct of a group (`configFlags`), and the root persistent
  flags `flagJSON`/`flagDir`/`flagStoreName`. Flag any other; move it into the struct of
  its command. A flag variable is one that a flag is bound to and writes its value into.
  A variable that holds flag names (`createFromSetFlags`) or the values a flag accepts
  (`validSortValues`) is none.
- **Doc text**: a new, changed or moved Markdown file under `docs/`, or `AGENTS.md`,
  `CLAUDE.md`, `README.md` or `CONTRIBUTING.md`, meets the
  `instruction-writing:writing-project-docs` standard. Call the Skill tool with it and an
  argument that says the review only reads its standard, even where it loaded earlier in
  this session, and apply every rule of the files it names as its standard to the lines
  the change wrote and to the name and place of each doc it creates or moves.

## Not a finding

- Anything `mise run quality:full` already rejects — formatting, `go vet`,
  golangci-lint, a failing layer. Report only what a green gate would still ship broken.
- Naming and style the linter accepts and no rule above states. The enabled set is
  deliberately small (`.golangci.yml`); a preference neither encodes is a suggestion, not
  a blocker.
- A missing `write` log record for a comment, dependency or related-link edit. Those are
  not lifecycle transitions and log nothing by design
  ([MONITORING.md § What `write` covers](MONITORING.md#what-write-covers)).
