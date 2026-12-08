# Agents

`taskmgr` is built to be driven by a coding agent as much as by a person. This page is what
to tell one, the conventions it can rely on, and how to make the issue links it writes
clickable in your terminal.

## Point an agent at it in one line

`taskmgr` explains itself, so a project's agent instructions do not need a taskmgr section.
Name the job in the line when you know it:

> Track work with `taskmgr`. Run `taskmgr guide filing` before you file an issue.

An agent told which job to fetch spends one command, where an agent left to work it out
spends two or three arriving at the same text. When the job is not known in advance, point
at the bare guide:

> Track work with `taskmgr`. Run `taskmgr guide` first.

A named job does not print the rules that the store's packages set for the whole store;
the bare `taskmgr guide` does. In a store with packages, keep that line too.

`taskmgr guide` prints the job list: which job maps to which command. In a store with
packages it also prints the topics the packages add and their rules for the whole store.
What a job prints is meant to be enough on its own, this project's own rules for that job
included. `taskmgr commands` prints a
catalog of every command with its flags, an example, and the fields its `--json` output
carries; `taskmgr commands show "comment add"` prints only the entries named. The catalog
is generated from the command tree and from the types the commands print, so it does not
go stale the way a written reference does. Both ship inside the binary, so an agent with
the binary needs no files and no network.

## Paste the job list into the agent's instructions

The guide is written to be **injected**, not read. Most agent frameworks can run a command
and paste its output into a prompt before the model sees it.

Inject the named job when you know it, as above, and in a store with packages the bare
`taskmgr guide` as well. Otherwise inject the bare `taskmgr guide`
— it costs the same whatever the agent does next, so the agent fetches the job it needs
and never pays for one it does not.

- **The job list is generated.** Every job is named in it, including one a package of this
  project owns outright. A job a package only adds *rules* to is marked rather than
  listed twice — the rules arrive with the job.
- **It never fails on the state of the machine.** No store, a package that is not
  installed, an unreadable section — each is reported inside the output and the command
  still exits `0`. A framework that treats a non-zero exit as "abort" never loses the
  guide because of a project it happens to be standing in. Only a misspelt built-in topic
  exits non-zero, and the message can suggest the job that holds what you asked for; a
  package topic not installed here prints a note and exits `0`.
- **It is addressable.** `taskmgr guide --list` names every topic, the job list's and the
  ones it leaves out; `taskmgr guide <topic>...` prints only those, in the order you name
  them. An agent that only files issues asks for `filing` and pays nothing for the filter
  language.

```bash
taskmgr guide                    # the job list — inject this
taskmgr guide filing             # the one job an issue-filing agent needs
taskmgr guide packages           # only this project's own conventions
taskmgr guide --list             # every topic as data (--json for JSON)
```

## The conventions it can rely on

- **`--json` on any command** gives stable `snake_case` output. Parse that; never scrape
  the human table, which is formatted for a terminal and free to change.
- **Exit `0` on success, `1` on any error.** The message goes to stderr prefixed
  `taskmgr: `, and stdout stays empty — so a failed command never leaves half a JSON
  document to parse. The exception is a hook denial under `--json`: it prints a
  `hook_denied` object on stdout and no `taskmgr: ` line
  ([Hooks](hooks.md#a-worked-example)).
- **Logs never mix into output.** `TASKMGR_LOG=debug` writes structured records to stderr;
  stdout stays clean.
- **It never prompts.** No confirmations, no interactive editors, no TTY required. Every
  answer comes from flags.
- **A misuse prints help.** A wrong argument or an unknown flag prints the command's usage
  and an example rather than a bare error, and an unknown command suggests the closest
  match.

## Link to an issue

`taskmgr://<id>` is the official link form of an issue: `taskmgr://abc-y9gcem`. Use it
wherever a person reads and clicks the id. Everywhere else write the bare id: commits,
branches, PR bodies, issue text, files, and command arguments.

The bare `taskmgr guide` tells an agent to write each issue it names to you in this form.
A named job alone does not carry the rule: where you want links, inject the bare guide too.

Every command that takes an issue id, and the `--parent`, `--blocked-by` and `--related`
flags, also accept the link form, so a link pasted from a reply works as it is. Input files
and `-q` expressions take the bare id only.

To open a link with a click, register the `taskmgr` scheme in your terminal. Have its
handler run `taskmgr show <link>` in the project's directory, because `taskmgr` finds the
store from the directory it runs in. In kitty, add `taskmgr` to
`url_prefixes`, and add a `protocol taskmgr` entry to `open-actions.conf` that launches the
handler in the window's current directory.

## Who filed what

An issue records the person it is attributed to (`creator`, defaulting to `$USER`) and,
when a coding agent filed it on that person's behalf, which agent, and, for Claude Code,
which session. Comments record the same three for whoever wrote each one. Nobody passes
them: `taskmgr` recognises Claude Code, Gemini CLI, Copilot CLI, Cursor, opencode, pi and
Kiro from the environment those harnesses give the commands they run.

That makes a session's work findable after the fact — which is the point, since a session
is where an agent's reasoning lives and the tracker is what outlives it:

```bash
taskmgr list -q 'agent != ""'                     # everything an agent filed
taskmgr list -q 'agent == ""'                     # everything filed by hand
taskmgr list --all --json -q 'session == "…"'     # one session's issues
```

A session id is only meaningful on the machine that produced it: it names a transcript
there and nothing anywhere else.

`TASKMGR_NO_AGENT=1` records the write as if a person made it. `--agent` and `--session`
on `create` and the `comment` commands set the values outright — for a harness `taskmgr`
does not recognise, or a wrapper that knows better than the environment does.

## Two things a script gets wrong

- **Capture IDs; there is no way to derive one.** They are random tokens, so
  `--json | jq -r .id` is the only source ([Getting started](getting-started.md#file-a-task)
  has the pattern). For a set that depends on itself, `create --from <file>` removes the
  capture: entries name each other by `ref`, and its `--json` returns each entry's `ref`
  beside its new `id`.
- **Write bodies through `--description-file -`, not `--description`,** which stores a
  literal backslash-n ([Concepts](concepts.md#the-description-body)). `comment add --file -`
  reads standard input the same way.

`update`, `close` and `reopen` under `--json` echo the issue without its description or
comments; `create` returns the new `id`, not the issue. Run `show` to confirm what landed.
`show` takes several IDs in one call, and its `--json` is always an array: read a single
issue as `.[0]`. `show --fields status,blocked_by` cuts show's output, human or JSON, to
the named fields.

## The loop worth prescribing

```bash
taskmgr ready --json                       # pick up work
taskmgr update <id> --status in_progress
taskmgr comment add <id> "…what was decided and why…"
taskmgr close <id> --reason "shipped in <commit>"
```

Prefer `close --reason` over `update --status closed`: the reason is the part a later
reader needs, and only `close` records it.

## Give the agent rules it cannot skip

An agent that files and closes its own work will skip a policy that lives in prose.
[Hooks](hooks.md) are the same policy as a gate: `pre-close` runs your check, denies with a
structured reason, and the agent reads the reason, fixes the work, and retries. That loop
needs no supervision, and there is no flag to bypass it.

A package can also carry the rule as prose that `taskmgr guide` prints before the first
attempt — [Hooks](hooks.md#a-package-can-teach-as-well-as-refuse).

## Keep the tracker out of a repository the agent writes to

If the agent should not be touching `.tasks/` in the diff, promote the store out of the
project and it becomes invisible to git while every command keeps working:

```bash
taskmgr store move --central --to my-project
```

See [Where your tasks live](stores.md).
