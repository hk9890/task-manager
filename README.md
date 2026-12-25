# task-manager

[![CI](https://github.com/hk9890/task-manager/actions/workflows/ci.yml/badge.svg)](https://github.com/hk9890/task-manager/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/hk9890/task-manager/sdk/tasks.svg)](https://pkg.go.dev/github.com/hk9890/task-manager/sdk/tasks)
[![Latest release](https://img.shields.io/github/v/release/hk9890/task-manager?sort=semver)](https://github.com/hk9890/task-manager/releases)
[![License: Apache-2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

A lean, file-based task tracker — issues, dependencies, and ready-work. No database,
no server: every task is a Markdown file with YAML frontmatter in a store — a named
central store by default, or a `.tasks/` directory versioned alongside your code. You work with it through **`taskmgr`**, the
command-line tool, or embed the storage engine directly via the **`sdk/tasks`** Go module.

- **Plain files** — every issue is one Markdown file you can read, grep, and diff.
- **Dependencies & ready-work** — model `blocked_by` / `parent` / `related` edges
  and ask "what can I work on now?" with `taskmgr ready`.
- **Single writer** — `taskmgr` (and the SDK) is the only thing that writes the
  store; it validates every field and serializes concurrent writers with an
  advisory lock, so the on-disk state can never go malformed.
- **Machine-readable** — add `--json` to any command for scripting and agents.

## Install

```bash
# Go 1.27+ — installs the latest tagged release into $GOBIN (default ~/go/bin)
go install github.com/hk9890/task-manager/cmd/taskmgr@latest
```

Or download a prebuilt binary for your OS and architecture from the
[Releases page](https://github.com/hk9890/task-manager/releases).

`taskmgr` runs on Linux and macOS. On Windows, use it inside WSL: a native build cannot
create or change an issue.

Building from a checkout is covered in [CONTRIBUTING.md](CONTRIBUTING.md).

## Usage

```bash
cd your-project
taskmgr init --prefix proj                 # create a central store for this project

# IDs are opaque random tokens (proj-3k9f2x), never sequential — capture, don't guess.
id=$(taskmgr create --title "First task" --type task --priority 1 --json | jq -r .id)
taskmgr create --title "Depends on it" --blocked-by "$id"

taskmgr ready                              # what can I work on now?
taskmgr show "$id"
taskmgr update "$id" --status in_progress
taskmgr close "$id" --reason "done"
taskmgr ready                              # the dependent is now ready
```

Run `taskmgr guide` for a built-in how-to and `taskmgr commands` for the full
machine-readable catalog.

## Use as a Go library

The storage engine is an importable, dependency-light module:

```bash
go get github.com/hk9890/task-manager/sdk@latest
```

```go
package main

import (
	"fmt"
	"log"

	"github.com/hk9890/task-manager/sdk/tasks"
)

func main() {
	store, _, err := tasks.Resolve(tasks.ResolveOptions{}) // the store of the working directory
	if err != nil {
		log.Fatal(err)
	}

	res, err := store.Create(tasks.CreateInput{Title: "Fix nav", Type: tasks.TypeBug})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("created", res.Issue.ID)

	ready, err := store.Ready() // issues with no open blockers
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("ready:", len(ready))
}
```

See the [package reference on pkg.go.dev](https://pkg.go.dev/github.com/hk9890/task-manager/sdk/tasks).

## Documentation

- [docs/user-guide/](docs/user-guide/README.md) — **start here.**
- [docs/specs/](docs/specs/) — the authoritative specs (CLI, SDK, storage format,
  query language, hooks, config, architecture).
- [CONTRIBUTING.md](CONTRIBUTING.md) — how to build, test, and submit changes.
- [SECURITY.md](SECURITY.md) — how to report a vulnerability.

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE).
