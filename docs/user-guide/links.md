# Links

What a `taskmgr://` link is — to one issue or to a query — how a terminal, a desktop
launcher or another program opens one, why `taskmgr`'s own ids are clickable at a terminal,
and how to turn that off. Read it to register a link handler or to build one.

## The link form

```text
taskmgr://<store>/issue/<id>
taskmgr://task-manager/issue/taskmana-4x2kd4

taskmgr://<store>/query?q=<expression>&all=true&sort=<field>&reverse=true&limit=<n>
taskmgr://task-manager/query?q=ready&sort=id
```

- `<store>` is the registry name of a central store, as `taskmgr store list` prints it.
- `<id>` is the bare issue id.
- A query link carries what `taskmgr list` selects and how it orders it: `q` is a
  [filter expression](queries.md), and `all`, `sort`, `reverse` and `limit` mean what the
  `list` flags of the same names mean. Every parameter is optional; a search is a query
  link too.
- Only a central store has a name, so only its issues and queries have links. A local
  `.tasks/` store has none; promote it with `taskmgr store move --central` to give it one
  ([Where your tasks live](stores.md)).

The link carries everything needed to open the issue or run the query, so a handler needs
no project directory.

Let `taskmgr` write a query link rather than percent-encoding one by hand: add `--link` to
the `list` or `search` command, and it prints the link instead of running the query.

```bash
taskmgr list -q 'type == "bug"' --sort updated --link
# taskmgr://task-manager/query?q=type+%3D%3D+%22bug%22&sort=updated
```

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

Pass a query link to `list`, which runs its query:

```bash
taskmgr list 'taskmgr://task-manager/query?q=ready&sort=id'
```

The link chooses the store, from any directory. A handler that only shows the issue or
the list in a terminal needs nothing else.

### With the Go SDK

A program written in Go reads the link with the SDK, so it parses the grammar the CLI
parses:

```go
import "github.com/hk9890/task-manager/sdk/tasks"

l, err := tasks.ParseLink(raw)   // errors.Is(err, tasks.ErrInvalidLink): not a link this version reads
if err != nil { ... }
s, _, err := tasks.ResolveLink(l) // errors.Is(err, tasks.ErrStoreNotRegistered): no store has that name
if err != nil { ... }
switch l.Kind {
case tasks.LinkIssue:
    issue, err := s.Get(l.ID)     // errors.Is(err, tasks.ErrNotFound): the store has no such issue
case tasks.LinkQuery:
    f, _ := l.Filter()            // never fails for a query link
    page, err := s.ListPage(f)    // the link's selection, sort and limit; page.Total counts every match
}
```

- `ParseLink` accepts the scheme in any case and one trailing `/`, because a launcher may
  hand the link over in either shape.
- `ResolveLink` takes the exact store name, else the one store whose name differs only in
  case, because a launcher may lower-case the part after `://`.
- `ParseLink` refuses a link kind it does not know. Report that to the user as a link
  from a newer `taskmgr`; do not read it as an issue link.
- `ParseLink` ignores a query parameter it does not know. Only `q` selects issues, so a
  link from a newer `taskmgr` still shows the same issues, perhaps in another order.
- Show the user the query's expression, `l.Expr`, as it is: it can hold `||`, `!=` and
  parentheses that a search box of fields cannot.
- `Link.String()` writes a link back in its one form. `tasks.QueryLink(store, filter)`
  makes the link of the list a viewer shows, for its user to copy.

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
