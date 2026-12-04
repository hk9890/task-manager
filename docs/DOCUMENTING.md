# Documenting

**Local delta —** the generic standard is the `instruction-writing:writing-project-docs`
skill: which file owns what, and how a project doc is written. This file records only the
delta, and wins where the two disagree.

## The gate

`mise run check:docs` (`scripts/checkdocs`) runs in `quality`, `quality:full`, and the CI
lint job. It rejects four things:

- a `cmd/…` or `sdk/…` path that does not exist on disk;
- a citation pinned to a line number — `path:42` and `path#L42` both fail. **Cite the
  symbol**: it is greppable, which a line number is not;
- a relative Markdown link whose target file, or whose `#anchor` inside that file, does
  not resolve;
- a `docs/user-guide/` page that cites the source tree or links to a spec.

The gate reads fenced blocks like any other text: a stale path in a code block misleads a
reader exactly as far as one in prose. The **anchor table** is the exception — a `#` line
inside a fence is a shell comment or an example, and GitHub mints no anchor for it, so a
link to one is dead however the gate reads the fence. What it cannot see is everything
below.

## `docs/specs/`

When a spec is updated, and which one, is
[REVIEWING.md § Blocking](REVIEWING.md#blocking)'s. What goes in it:

- Specify data, contract and algorithm: file formats and their keys, the command surface,
  the resolution rule, the grammar, the hook payload.
- Which spec owns a subject is [OVERVIEW.md § Specifications](OVERVIEW.md#specifications)
  — read it before placing a sentence.
- Test every sentence against a second front end. A rule that only holds because the
  caller is a terminal belongs to the CLI spec, not to the storage, config or query spec.
- Explain a trade-off where the design would otherwise read as arbitrary, and say what was
  rejected. A spec that only states the rule invites the next reader to "simplify" it back.
  Where a record in [decisions/](decisions/) holds the trade-off, state the rule and link
  the record.

## `docs/user-guide/`

- Write for someone who installed `taskmgr` and will never open this repository.
- Name a file path only where the user creates or edits it themselves — `.tasks/config.yaml`,
  `~/.taskmgr/mapping.yaml`. A Go source path, a `mise` task, a build tag or a spec is a
  developer concern and the gate rejects it.
- `taskmgr <command> --help` and `taskmgr commands` are the flag and verb roster. No page
  repeats one; a page says what to do and links the reader to `--help` for the switches.
- Every page opens by saying what it covers, so the index can send a reader straight to it.

## Decisions

What this repository has decided not to document, and why. Re-open one here rather than
filling the gap somewhere else.

- **`cmd/guide.go` grows only by the section.** The binary ships a hand-maintained
  how-to (`taskmgr guide`) so an agent needs no files at all; that is why it is plain
  text and links nowhere. It overlaps [user-guide/](user-guide/) on the issue model and
  the everyday loop, deliberately — a user guide that omitted them would not be a guide.
  New *user-facing* prose still goes to `user-guide/`, and `guideText` still only ever
  changes to stay true.

  What replaced the old "does not grow" rule is a budget rather than a ban, because the
  guide's reader turned out not to be a person in a terminal: it is an agent that pastes
  the output into its own instructions, so the guide is the skill, and a section it lacks
  is a step the caller hardcodes instead ([CLI-SPEC §5.1](specs/CLI-SPEC.md#51-guide-topics)).

  Three things hold the size down in its place. **The bare command prints the job list,
  never the whole guide** — which job maps to which command, and nothing else — so what
  every caller pays for is a constant that a new section does not move. The guide is
  **addressable**, so a section costs only the callers that name it. And a section that is
  *this project's* convention rather than taskmgr's belongs in a package's guide fragment
  ([HOOK-SPEC §3.7](specs/HOOK-SPEC.md#37-guide-fragments)), placed into the job it
  governs, not in the binary.

  The budget that is actually scarce is therefore the **job list**, not the guide. A new
  core section must be a *job* someone sets out to do — not a concept the tool has — must
  be true of every store, must name a mechanic of the CLI that a caller would otherwise
  get wrong, and arrives with its id and one-line summary. The summary is the part that
  lands in the job list, so it is the part to write carefully. Anything failing the first
  two tests is a fragment.
- **`AGENTS.md` routes tracker work to `taskmgr guide`, not to a skill.** The generic
  standard allows a route to a file or a skill only. The binary ships the guide, store
  rules included, so every contributor can follow the route; the `tasks:tasks-core`
  skill carries the same rules but only for those who installed its plugin.
- **No prose command reference.** `taskmgr commands` is derived from the live command tree
  and cannot drift; `--help` carries the flags; [CLI-SPEC](specs/CLI-SPEC.md) is the
  normative contract. A fourth copy in a user-guide page would be the only one that could
  be wrong.
- **No `CHANGELOG.md` entries.** The notes on each GitHub release are the log, written
  for the user from the changelog GoReleaser generates
  ([RELEASING.md § Release notes](RELEASING.md#release-notes)). The tracked file stays
  a pointer at the Releases page, not a second log that would repeat them.
- **[implementation/](implementation/) owns nothing**, and says so at the top of each file.
  It exists because [ARCHITECTURE-SPEC §5](specs/ARCHITECTURE-SPEC.md) is normative and long,
  and an agent orienting needs one screen. Promoting either file would give the package
  table two homes.
