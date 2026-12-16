# 0014: At a terminal, the human output writes an issue id of a central store as a hyperlink whose text is the bare id, and nowhere else

A person clicks an issue id in the terminal to open it in the handler of the `taskmgr`
scheme. The visible text stays the bare id, so the columns, a copied id and every reader of
the text see what they saw before. Output that a program reads — a pipe, a file, `--json`,
Mermaid, stderr — gets no escape bytes, and neither does a coding agent, detected by its
marker variable, because some agents run commands in a pseudo-terminal and would read them.

Rejected: the link form as visible text, because it is four times longer than the id and
breaks the tables. Rejected: links in piped output, because a program would read the escape
bytes. Rejected: a link for a local store, because it has no registry name to put in it.
