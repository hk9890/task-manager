# Change Workflow

All feature work happens on a branch in a git worktree and lands through a pull
request. **No direct commits to `main`.**

## Branch + worktree per feature

- **Start** every feature in a worktree: use the `EnterWorktree` tool, never
  `git worktree add`.
- **Finish** with the `ExitWorktree` tool once the PR has landed: `action: "remove"`,
  or `action: "keep"` to come back.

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
- Stop at the reviewed PR; the user merges it. Tell the user to run
  `/worktree-flow:worktree-merge <pr>`, which squash-merges it into `main`.
- Update tracker state with `taskmgr`: close finished issues and file follow-ups.
- **Not done** until the branch is pushed, the PR is open or merged, and the
  tracker state is synced.
