# Links

What a `taskmgr://` link is, how a terminal, a desktop launcher or another program opens
one, why `taskmgr`'s own ids are clickable at a terminal, and how to turn that off. Read it
to register a link handler or to build one.

## The link form

```text
taskmgr://<store>/issue/<id>
taskmgr://task-manager/issue/taskmana-4x2kd4
```

- `<store>` is the registry name of a central store, as `taskmgr store list` prints it.
- `<id>` is the bare issue id.
- Only a central store has a name, so only its issues have links. A local `.tasks/`
  store has none; promote it with `taskmgr store move --central` to give it one
  ([Where your tasks live](stores.md)).

The link carries everything needed to open the issue, so a handler needs no project
directory.

## In terminal output

At a terminal, `taskmgr` writes each issue id of a central store as a hyperlink to its
link: the text you see is the bare id, and a click opens the link. Your terminal must
support OSC 8 hyperlinks (kitty, WezTerm, iTerm2, GNOME Terminal, Windows Terminal and
others do), and the `taskmgr` scheme must be registered (below).

- A copied id is the bare id; "copy link" gives the link. Every command takes both.
- `--json`, `tree --format mermaid`, piped output and a file carry no hyperlinks.
- A local store prints bare ids: it has no link.
- On Windows, `taskmgr` prints no hyperlinks.
- A terminal or multiplexer that prints the escape sequence as text (GNU screen, tmux
  before 3.4): set `TASKMGR_NO_LINKS=1` or `NO_COLOR=1` in its environment. tmux 3.4 or
  later passes hyperlinks on with `set -ga terminal-features "*:hyperlinks"`.

A coding agent gets bare ids, also where it runs `taskmgr` in a pseudo-terminal. It gives
you links by writing the link form in its reply, as `taskmgr guide` tells it to
([Agents](agents.md)).

## Opening a link

### With the CLI

Pass the link as it is to any command that takes an issue id:

```bash
taskmgr show taskmgr://task-manager/issue/taskmana-4x2kd4
taskmgr --json show taskmgr://task-manager/issue/taskmana-4x2kd4
```

The link chooses the store, from any directory. A handler that only shows the issue in a
terminal needs nothing else.

### With the Go SDK

A program written in Go reads the link with the SDK, so it parses the grammar the CLI
parses:

```go
import "github.com/hk9890/task-manager/sdk/tasks"

l, err := tasks.ParseLink(raw)   // errors.Is(err, tasks.ErrInvalidLink): not a link this version reads
if err != nil { ... }
s, _, err := tasks.ResolveLink(l) // errors.Is(err, tasks.ErrStoreNotRegistered): no store has that name
if err != nil { ... }
issue, err := s.Get(l.ID)         // errors.Is(err, tasks.ErrNotFound): the store has no such issue
```

- `ParseLink` accepts the scheme in any case and one trailing `/`, because a launcher may
  hand the link over in either shape.
- `ResolveLink` takes the exact store name, else the one store whose name differs only in
  case, because a launcher may lower-case the part after `://`.
- `ParseLink` refuses a link kind it does not know. Report that to the user as a link
  from a newer `taskmgr`; do not read it as an issue link.
- `Link.String()` writes a link back in its one form.

The full contract is in the
[SDK reference](https://pkg.go.dev/github.com/hk9890/task-manager/sdk/tasks).

## Registering the scheme

### Linux desktop

Register the handler as the `x-scheme-handler/taskmgr` MIME type. A desktop entry,
`~/.local/share/applications/taskmgr-open.desktop`:

```ini
[Desktop Entry]
Type=Application
Name=taskmgr link
Exec=your-handler %u
MimeType=x-scheme-handler/taskmgr;
NoDisplay=true
```

```bash
xdg-mime default taskmgr-open.desktop x-scheme-handler/taskmgr
xdg-open taskmgr://task-manager/issue/taskmana-4x2kd4   # test it
```

### kitty

Add `taskmgr` to `url_prefixes` in `kitty.conf`, so kitty marks a link written as plain
text, such as in an agent's reply; a hyperlink from `taskmgr` output needs no prefix. Add a
`protocol taskmgr` entry to `open-actions.conf` that runs the handler with the link.
