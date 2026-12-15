# Links

What a `taskmgr://` link is, and how a terminal, a desktop launcher or another program
opens one. Read it to register a link handler or to build one.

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

Add `taskmgr` to `url_prefixes` in `kitty.conf`, so kitty marks the link, and add a
`protocol taskmgr` entry to `open-actions.conf` that runs the handler with the link.
