# 0015: A query link selects issues only through its `q` expression, so a reader ignores a parameter it does not know

A query link, `taskmgr://<store>/query?q=<expr>&all=true&sort=<field>&reverse=true&limit=<n>`,
carries what `list` selects and how it orders it, so the taskmgr UI can open a search or a
filtered list a person clicked. `q` holds the whole selection in the query language; every
other parameter, now and later, only orders or sizes the result. That is what lets a reader
ignore a parameter it does not know: an older reader shows the same issues, perhaps in
another order, and never more. Everything else is strict, so a hand-written link with an
unescaped `&&` fails instead of selecting more than its author meant.

Rejected: one parameter per field (`status=`, `label=`), because it would be a second,
weaker selection grammar, with no `||` and no `!=`. Rejected: refusing an unknown parameter,
because every link a later version writes would then fail in every older reader. Rejected:
an offset, because a link names a result, not a page of it. Rejected: a `search` kind,
because a search is the query `tasks.SearchExpr` builds. Rejected: a query stored under a
name in the store, because it would be a second kind of record beside issues, with its own
file format and lifecycle; the link carries the whole query, so nothing needs storing.
