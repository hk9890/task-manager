# Releasing

task-manager has two release artifacts: the **`taskmgr` CLI binary** and the
**`sdk/tasks` Go module**. The CLI binary is built and published automatically by
**[GoReleaser](https://goreleaser.com)** running in GitHub Actions; the SDK module
is released by pushing a module-path tag (Go consumers fetch it straight from the
tag — there is nothing to build).

## Versioning

- Semantic version tags: `vX.Y.Z`.
- `taskmgr version` prints the build metadata stamped via `-ldflags` into
  `cmd.Version` / `Commit` / `Date`. GoReleaser stamps these from the tag (see
  `.goreleaser.yaml`); a local `make build` / `mise run build` stamps them from
  `git describe --always`, so an untagged checkout reports the short SHA — `dev`
  only when git is unavailable.
- With no `-ldflags` at all (`go install …/cmd/taskmgr@vX.Y.Z`), `cmd/root.go`
  falls back to `debug.ReadBuildInfo` for the module version and `vcs.revision`.
- The SDK is a **separate Go module** (`sdk/`). Go consumers pin it with a
  module-path tag, `sdk/vX.Y.Z` (`go get …/sdk@vX.Y.Z`). Keep it in step with the
  CLI tag.
- The CLI module **depends on the SDK by version** (`require …/sdk vX.Y.Z`, no
  `replace`). Local development uses the committed `go.work` workspace, so the CLI
  builds against the in-tree SDK; released builds and downstream `go install`
  ignore `go.work` and resolve the SDK from its published `sdk/vX.Y.Z` tag.
  **That is why the SDK tag must be pushed before the CLI tag** (see step 4).

## Cutting a release

Pushing a `vX.Y.Z` tag triggers `.github/workflows/release.yml`, which runs
GoReleaser to cross-compile the binary, build per-platform archives + a
`checksums.txt`, and open a **draft** GitHub release. Run from the repository root
on a clean, up-to-date tree.

1. Confirm a clean tree and sync:

   ```bash
   git status
   git pull --rebase
   ```

2. Green gate — the full pre-handoff gate, not the fast one
   (see [TESTING.md](TESTING.md)):

   ```bash
   mise run quality:full
   ```

3. Pick the version and confirm it is unused:

   ```bash
   git tag --list "v*"
   ```

4. **Release the SDK module first** (the CLI depends on it by version). Tag and
   push the SDK on the current `main` commit, then pin the CLI to the just-published tag.
   `GOWORK=off` bypasses the dev workspace so the real published module is
   resolved into `go.mod` + `go.sum`:

   ```bash
   git tag -a sdk/vX.Y.Z -m "sdk/tasks vX.Y.Z"
   git push origin sdk/vX.Y.Z      # does NOT trigger the Release workflow

   GOWORK=off go get github.com/hk9890/task-manager/sdk@vX.Y.Z
   GOWORK=off go mod tidy
   ```

   The pin is an ordinary code change: land it via PR, never directly on `main`
   ([CHANGE-WORKFLOW.md](CHANGE-WORKFLOW.md)). No SDK change may land between the
   SDK tag and the CLI tag.

   Then confirm the pin actually resolves:

   ```bash
   mise run verify:pin
   ```

   **It is the only check that fails on a stale pin before the tag.** CI builds inside
   `go.work` and cannot see the pin, and the dry run of step 5 only warns, so a stale pin
   passes every CI job while `go install …/cmd/taskmgr@vX.Y.Z` fails to compile for every
   user.

5. **Dry-run the release workflow on the commit you are about to tag.** This is
   the same job that runs on a tag push — same build, same signing, same SBOMs —
   with `--snapshot`, so it publishes nothing. A warning on either of its two SDK
   checks means a tag push from this commit would fail or ship the wrong SDK:
   finish step 4 and run it again.

   ```bash
   gh workflow run release.yml --ref main
   sleep 5 && gh run list --workflow=release.yml --limit 1   # grab the run id, then `gh run watch <id>`
   ```

   Do not skip it. **A pushed tag cannot be taken back**: the Go module proxy
   caches `vX.Y.Z` against that commit the moment the tag lands, so a release that
   dies partway through burns the version and the next one has to be `vX.Y.Z+1`.
   Signing runs only here and on the tag push ([below](#validating-the-config-locally)).

6. Tag the CLI on the commit that pins the SDK and push it — this starts the
   Release workflow (it filters to `v[0-9]*`, so only this tag triggers it):

   ```bash
   git pull --rebase    # on main: HEAD is now the merged pin commit
   git tag -a vX.Y.Z -m "task-manager vX.Y.Z"
   git push origin vX.Y.Z
   ```

7. Replace the changelog with [release notes](#release-notes), then publish:

   ```bash
   gh release edit vX.Y.Z --notes-file <notes.md>
   gh release edit vX.Y.Z --draft=false
   ```

   The release is a draft (`draft: true` in `.goreleaser.yaml`) so that it cannot
   go out with the generated changelog.

## Release notes

The draft arrives with one line per merged PR. That list is the input, not the
notes: a user reads the notes to learn what changed for them, and a commit subject
does not say it.

- Write one flat bullet list. No headings, commit hashes, PR numbers or author names.
- Write one bullet per change a user of `taskmgr` or of `sdk/tasks` notices. Merge
  the commits that give one change. A commit with no visible effect — a refactor,
  the SDK pin — gets no bullet.
- Open each bullet with a bold sentence that states what is true now:
  ``**`taskmgr tree` prints the parent and blocker graph.**`` Then say what it was
  before, and name the flag, JSON key or message the user needs.
- Open a change that can break a caller with `**Action required for <who>:**`, and
  say what to run or write in its place. A change to a release file — the SBOM or
  signature format, an archive name — is one: its caller is whoever parses it.
- Take each command, key and message from the code at the tag, not from the commit
  subject: a later commit in the range can have reworded it.

The notes of [v0.12.0](https://github.com/hk9890/task-manager/releases/tag/v0.12.0)
are the worked example.

### Validating the config locally

GoReleaser config changes are checked on every PR that touches `.goreleaser.yaml`
or the workflow (a snapshot build, no publish). To run the same checks by hand:

```bash
goreleaser check                                          # validate .goreleaser.yaml
goreleaser release --snapshot --clean --skip=sign,sbom    # build every target into ./dist (no publish)
```

`--skip=sign,sbom` matches `release.yml`'s snapshot path: those steps need `cosign`
and `syft` on `PATH`, which snapshot validation does not install. Drop the flag only
if you have both. The PR job skips both steps and is not the `release` job, so it
never runs a change to `sboms:`, `signs:` or the `release` job
([REVIEWING.md § Also check](REVIEWING.md#also-check)).

**Signing is not covered by either of those.** Keyless cosign needs an `id-token`
from GitHub's OIDC provider, which no local run has and which the PR job must never
be given — it builds unreviewed code. So the signing step runs in exactly two
places: a real tag push, and the dry run of step 5 (`workflow_dispatch` on
`release.yml`, plus a weekly schedule that surfaces drift on its own). Run the dry
run and signing is verified while the version is still recoverable; skip it and the
tag push is the first execution.

> **The cosign binary is pinned** (`cosign-release` in `release.yml`); a cosign major is
> a deliberate upgrade, because it can change the published artifact and the verify
> command under [Verifying](#verifying). GoReleaser is a floating `~> v2` constraint;
> the weekly dry run covers it.

## Verifying

The release carries the archives, `checksums.txt`, per-archive SBOMs, and
`checksums.txt.bundle`. Needs cosign 3.x. From a downloaded set:

```bash
# 1. Contents match the manifest
sha256sum -c checksums.txt

# 2. The manifest itself is authentically ours (keyless / Sigstore)
cosign verify-blob checksums.txt \
  --bundle checksums.txt.bundle \
  --certificate-identity-regexp '^https://github\.com/hk9890/task-manager/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The bundle carries the signature, the Fulcio certificate and the transparency-log
entry together, so it is the only file `verify-blob` needs.

Then confirm the binary and the module resolve as expected:

```bash
taskmgr version                                        # tagged version / commit / date
go get github.com/hk9890/task-manager/sdk@vX.Y.Z       # must resolve the sdk/vX.Y.Z tag
```
