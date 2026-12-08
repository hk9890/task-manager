# Documenting

**Local delta —** the generic standard is the `instruction-writing:writing-project-docs`
skill: which file owns what, and how a project doc is written. This file records only the
delta, and wins where the two disagree.

## The gate

`mise run check:docs` (`scripts/checkdocs`) runs in `quality`, `quality:full`, and the CI
lint job; `scripts/checkdocs/main.go` holds the full list of checks. Two conventions it
enforces:

- **Cite the symbol, not a line number** — `path:42` and `path#L42` both fail. A symbol
  is greppable; a line number is not.
- **Link a heading.** The gate reads fenced blocks like prose, but a `#` line inside a
  fence mints no anchor.

What the gate cannot see is everything below.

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
- Renumber a spec section only together with every `<SPEC> §N` citation of it, Go
  comments included. `check:docs` resolves Markdown links only; find the plain-text
  citations with `rg -n '<SPEC>.*§N\b'` over the tree (lists such as `§1, §6` and
  `(§3/§4/§6)` included), `rg -n '§N\b' docs/specs/<SPEC>.md` inside the spec, and a
  search for the spec's short name (`storage spec §N`).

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

- **`taskmgr guide` overlaps [user-guide/](user-guide/) on purpose.** The binary ships a
  hand-maintained how-to so an agent needs no files at all; that is why it is plain text
  and links nowhere. It covers the issue model and the everyday loop, as `user-guide/`
  does: a guide that omitted them would not be a guide. New *user-facing* prose goes to
  `user-guide/`.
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
- **[implementation/PACKAGE-OVERVIEW.md](implementation/PACKAGE-OVERVIEW.md) owns
  nothing**, and says so at its top. It exists because
  [ARCHITECTURE-SPEC §5](specs/ARCHITECTURE-SPEC.md) is normative and long, and an agent
  orienting needs one screen. Promoting it would give the package table two homes.
