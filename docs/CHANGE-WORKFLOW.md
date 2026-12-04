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
2. Before you commit:
   - Run the gate [TESTING.md](TESTING.md) names for a green change.
   - **Behaviour change** → update the matching spec in `docs/specs/` in the same
     change (see [REVIEWING.md](REVIEWING.md#blocking)).
   - **Change a user would notice** → update the page covering it in
     `docs/user-guide/` in the same change (see [REVIEWING.md](REVIEWING.md#also-check)).
3. Commit on the branch.

## Land via pull request

```bash
git push -u origin <feature>
gh pr create --fill
```

- Review the PR against [REVIEWING.md](REVIEWING.md) before the merge: call the Skill
  tool with `worktree-flow:worktree-review` and the argument `<pr>`.
- Merge the PR into `main`.
- Update tracker state with `taskmgr`: close finished issues and file follow-ups.
- **Not done** until the branch is pushed, the PR is open or merged, and the
  tracker state is synced.
