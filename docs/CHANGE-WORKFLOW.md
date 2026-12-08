# Change Workflow

All feature work happens on a branch in a git worktree and lands through a pull
request. **No direct commits to `main`.**

## Branch + worktree per feature

Start every feature in a worktree with the `EnterWorktree` tool, never
`git worktree add`. The merge step removes it.

## Change loop

1. Make the change on the feature branch.
2. Update the docs that [REVIEWING.md § Blocking](REVIEWING.md#blocking) and
   [§ Also check](REVIEWING.md#also-check) require, in the same change.
3. Run `mise run quality`, then commit on the branch.
4. Run the green gate, `mise run quality:full`, before `git push`.
   [TESTING.md](TESTING.md) owns both gates.

## Land via pull request

```bash
git push -u origin <feature>
gh pr create --fill
```

- Review the PR against [REVIEWING.md](REVIEWING.md) before the merge: call the Skill
  tool with `worktree-flow:worktree-review` and the argument `<pr>`.
- List resolved issue ids in the PR body; close none. File follow-ups with `taskmgr`.
- Stop at the reviewed PR. The user runs `/worktree-flow:worktree-merge <pr>`: it
  squash-merges into `main`, removes the worktree and closes the issues the PR resolves.
