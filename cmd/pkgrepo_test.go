// Copyright 2026 Hans Kohlreiter
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// SPDX-License-Identifier: Apache-2.0

// pkgrepo_test.go — `taskmgr package repo`, in-process through cmd.Run
// (CLI-SPEC §2.3).
//
// Every origin here is a git repository in a temp directory, so the tests
// exercise the real clone and pull paths without reaching a network.
package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hk9890/task-manager/sdk/tasks"
)

// The whole flow, in the order a user meets it: install a repository, see what
// it provides, use one of its packages, and find that package gating the store.
func TestPackageRepoAdd_ClonesAndItsPackagesBecomeUsable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	origin := originRepo(t, "task-writing")
	root := newStore(t)

	out, errOut, code := run(t, "package", "repo", "add", origin)
	if code != 0 {
		t.Fatalf("repo add: exit %d, stderr %q", code, errOut)
	}
	if !strings.Contains(out, "It provides: task-writing") || strings.Contains(out, "next:") {
		t.Errorf("stdout = %q, want the result alone, with the package the repository provides", out)
	}
	if want := "next: taskmgr package add task-writing --global\n"; errOut != want {
		t.Errorf("stderr = %q, want %q", errOut, want)
	}

	// The name is the URL's last segment, and the clone is the install.
	installed := filepath.Join(home, "packages", filepath.Base(origin), "task-writing")
	if _, err := os.Stat(filepath.Join(installed, "taskmgr-package.yaml")); err != nil {
		t.Fatalf("want the package installed at %s: %v", installed, err)
	}

	if _, errOut, code := run(t, "package", "add", "--global", "task-writing"); code != 0 {
		t.Fatalf("package add: exit %d, stderr %q", code, errOut)
	}
	out, _, code = run(t, "--dir", root, "--json", "hook", "list")
	if code != 0 {
		t.Fatalf("hook list: exit %d", code)
	}
	if !strings.Contains(out, "pkg:task-writing:gate") {
		t.Errorf("hook list = %q, want the installed package gating the store", out)
	}
}

func TestPackageRepoAdd_NoPackageInIt_WarnsOnStderr(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	out, errOut, code := run(t, "package", "repo", "add", originRepo(t), "--as", "empty")
	if code != 0 || !strings.HasPrefix(errOut, "warning: empty provides no packages") || strings.Contains(out, "warning") {
		t.Errorf("exit %d, stdout %q, stderr %q; want the warning on stderr alone", code, out, errOut)
	}
}

func TestPackageRepoList_ReportsPackagesAndWhichAreUsed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	origin := originRepo(t, "task-writing", "doc-policy")

	if _, errOut, code := run(t, "package", "repo", "add", origin); code != 0 {
		t.Fatalf("repo add: exit %d, stderr %q", code, errOut)
	}
	if _, errOut, code := run(t, "package", "add", "--global", "doc-policy"); code != 0 {
		t.Fatalf("package add: exit %d, stderr %q", code, errOut)
	}

	out, _, code := run(t, "--json", "package", "repo", "list")
	if code != 0 {
		t.Fatalf("repo list: exit %d", code)
	}
	var repos []struct {
		Name     string   `json:"name"`
		URL      string   `json:"url"`
		Packages []string `json:"packages"`
		Used     []string `json:"used"`
	}
	if err := json.Unmarshal([]byte(out), &repos); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(repos) != 1 {
		t.Fatalf("listed %d repositories, want 1:\n%s", len(repos), out)
	}
	if got := strings.Join(repos[0].Packages, ","); got != "doc-policy,task-writing" {
		t.Errorf("packages = %q, want both, sorted", got)
	}
	if got := strings.Join(repos[0].Used, ","); got != "doc-policy" {
		t.Errorf("used = %q, want only the package the config names", got)
	}
	if repos[0].URL != origin {
		t.Errorf("url = %q, want the clone's origin %q", repos[0].URL, origin)
	}
}

// `used` is about what an entry resolves to: a `path:` entry outside the
// repository does not use the repository's package of the same name.
func TestPackageRepoList_APathEntryOfTheSameNameIsNotUsed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	origin := originRepo(t, "task-writing")
	writeCmdPackageAt(t, filepath.Join(home, "vendored", "task-writing"), `hooks:
  - id: gate
    event: pre-create
    run: ["/bin/true"]
`)

	if _, _, code := run(t, "package", "repo", "add", origin); code != 0 {
		t.Fatal("setup: repo add")
	}
	if _, errOut, code := run(t, "package", "add", "--global", "--path", "vendored/task-writing"); code != 0 {
		t.Fatalf("setup: package add --path: %s", errOut)
	}

	out, errOut, code := run(t, "package", "repo", "list", "--json")
	if code != 0 {
		t.Fatalf("repo list: exit %d, stderr %q", code, errOut)
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("repo list --json: %v\n%s", err, out)
	}
	if len(got) != 1 {
		t.Fatalf("repo list = %v, want one repository", got)
	}
	if _, ok := got[0]["used"]; ok {
		t.Errorf("repo list = %v, want no used key", got)
	}
}

// useAbsolutePath writes a per-user config whose only `use:` entry is the
// absolute path of a repository's package: an entry that is refused, and so
// resolves to nothing, while its text equals a directory the repository holds.
func useAbsolutePath(t *testing.T, home, repo, pkg string) {
	t.Helper()
	body := "use:\n  - path: " + filepath.Join(home, "packages", repo, pkg) + "\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPackageRepoList_AnEntryThatDoesNotResolveIsNotUsed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	if _, _, code := run(t, "package", "repo", "add", originRepo(t, "task-writing"), "--as", "first"); code != 0 {
		t.Fatal("setup: repo add")
	}
	useAbsolutePath(t, home, "first", "task-writing")

	out, errOut, code := run(t, "package", "repo", "list", "--json")
	if code != 0 {
		t.Fatalf("repo list: exit %d, stderr %q", code, errOut)
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("repo list --json: %v\n%s", err, out)
	}
	if len(got) != 1 {
		t.Fatalf("repo list = %v, want one repository", got)
	}
	if _, ok := got[0]["used"]; ok {
		t.Errorf("repo list = %v, want no used key", got)
	}
	if out, _, _ := run(t, "package", "list", "--global", "--json"); !strings.Contains(out, `"status": "broken"`) {
		t.Errorf("package list = %s, want the entry still reported broken", out)
	}
}

// `used` asks where an entry resolves, not whether the package loads.
func TestPackageRepoList_APackageThatDoesNotLoadIsStillUsed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	if _, _, code := run(t, "package", "repo", "add", originRepo(t, "task-writing"), "--as", "first"); code != 0 {
		t.Fatal("setup: repo add")
	}
	if _, _, code := run(t, "package", "add", "--global", "task-writing"); code != 0 {
		t.Fatal("setup: package add")
	}
	manifest := filepath.Join(home, "packages", "first", "task-writing", "taskmgr-package.yaml")
	if err := os.WriteFile(manifest, []byte("hooks: ["), 0o644); err != nil {
		t.Fatal(err)
	}

	out, errOut, code := run(t, "package", "repo", "list", "--json")
	if code != 0 {
		t.Fatalf("repo list: exit %d, stderr %q", code, errOut)
	}
	var got []struct {
		Used []string `json:"used"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("repo list --json: %v\n%s", err, out)
	}
	if len(got) != 1 || strings.Join(got[0].Used, ",") != "task-writing" {
		t.Errorf("repo list = %s, want task-writing used", out)
	}
}

// The name is derived from the URL, so two repositories whose URLs end the same
// way collide. Overwriting either would delete a package a config still names,
// so the collision is refused and --as is named as the way past it.
func TestPackageRepoAdd_ANameAlreadyTakenIsRefusedAndNamesTheFlag(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	origin := originRepo(t, "task-writing")

	if _, _, code := run(t, "package", "repo", "add", origin); code != 0 {
		t.Fatal("setup: repo add")
	}
	_, errOut, code := run(t, "package", "repo", "add", origin)
	if code == 0 {
		t.Fatal("installing over an existing repository must be refused")
	}
	if !strings.Contains(errOut, "--as") {
		t.Errorf("stderr = %q, want it to name --as", errOut)
	}

	if _, errOut, code := run(t, "package", "repo", "add", origin, "--as", "second"); code != 0 {
		t.Fatalf("repo add --as: exit %d, stderr %q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(home, "packages", "second")); err != nil {
		t.Errorf("--as must install under the given name: %v", err)
	}
}

// Two installed repositories providing one package name cannot both mint
// "pkg:<name>:<hook>", so the name is refused with both repositories named.
func TestPackageAdd_ANameTwoRepositoriesProvideIsRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	origin := originRepo(t, "task-writing")

	if _, _, code := run(t, "package", "repo", "add", origin, "--as", "first"); code != 0 {
		t.Fatal("setup: repo add first")
	}
	if _, _, code := run(t, "package", "repo", "add", origin, "--as", "second"); code != 0 {
		t.Fatal("setup: repo add second")
	}

	_, errOut, code := run(t, "package", "add", "--global", "task-writing")
	if code == 0 {
		t.Fatal("an ambiguous package name must be refused")
	}
	for _, repo := range []string{"first", "second"} {
		if !strings.Contains(errOut, repo) {
			t.Errorf("stderr = %q, want it to name %s", errOut, repo)
		}
	}
}

func TestPackageRepoUpdate_PullsWhatTheOriginGained(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	origin := originRepo(t, "task-writing")

	if _, _, code := run(t, "package", "repo", "add", origin); code != 0 {
		t.Fatal("setup: repo add")
	}

	writeCmdPackageAt(t, filepath.Join(origin, "doc-policy"), `hooks:
  - id: gate
    event: pre-create
    run: ["/bin/true"]
`)
	git(t, origin, "add", "-A")
	git(t, origin, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "--quiet", "-m", "add doc-policy")

	if _, errOut, code := run(t, "package", "repo", "update"); code != 0 {
		t.Fatalf("repo update: exit %d, stderr %q", code, errOut)
	}
	out, _, _ := run(t, "package", "repo", "list")
	if !strings.Contains(out, "doc-policy") {
		t.Errorf("repo list = %q, want the package the pull brought in", out)
	}
}

// git gives a hook the variables that name the hook's own repository.
func TestPackageRepo_InsideAGitHook_WorksOnThePackageRepositoryOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	origin := originRepo(t, "task-writing")
	project := originRepo(t, "project-files")
	before := git(t, project, "rev-parse", "HEAD")
	t.Setenv("GIT_DIR", filepath.Join(project, ".git"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(project, ".git", "index"))
	t.Setenv("GIT_WORK_TREE", project)

	if _, errOut, code := run(t, "package", "repo", "add", origin, "--as", "pkgs"); code != 0 {
		t.Fatalf("repo add: exit %d, stderr %q", code, errOut)
	}
	if out, _, _ := run(t, "package", "repo", "list"); !strings.Contains(out, origin) {
		t.Errorf("repo list = %q, want the origin %s of the clone", out, origin)
	}
	if _, errOut, code := run(t, "package", "repo", "update"); code != 0 {
		t.Errorf("repo update: exit %d, stderr %q", code, errOut)
	}
	if after := git(t, project, "rev-parse", "HEAD"); after != before {
		t.Errorf("the project moved from %s to %s", before, after)
	}
}

func TestPackageRepoUpdate_DamagedClone_NeverPullsAnEnclosingRepository(t *testing.T) {
	outer := originRepo(t, "outer")
	clone := filepath.Join(t.TempDir(), "outer-clone")
	git(t, filepath.Dir(clone), "clone", "--quiet", outer, clone)
	t.Setenv("TASKMGR_HOME", clone)
	if err := os.MkdirAll(filepath.Join(clone, "packages", "pkgs", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, _, code := run(t, "package", "repo", "update", "pkgs"); code != 1 {
		t.Errorf("repo update of a damaged clone: exit %d, %q; want 1", code, out)
	}
}

func TestPackageRepo_LoginInTheURL_IsNeverPrinted(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	origin := originRepo(t, "task-writing")
	if _, errOut, code := run(t, "package", "repo", "add", origin, "--as", "pkgs"); code != 0 {
		t.Fatalf("repo add: %s", errOut)
	}
	git(t, filepath.Join(home, "packages", "pkgs"), "remote", "set-url", "origin", "https://user:s3@cret@127.0.0.1:1/r.git")
	for _, args := range [][]string{
		{"package", "repo", "list"},
		{"--json", "package", "repo", "list"},
		{"package", "repo", "update"},
		{"package", "repo", "add", "https://user:s3@cret@127.0.0.1:1/other.git"},
		{"package", "repo", "add", "https://user:s3@cret@127.0.0.1"},
		{"package", "repo", "add", "https://s3cret@127.0.0.1/.git"},
	} {
		out, errOut, _ := run(t, args...)
		if strings.Contains(out+errOut, "cret") {
			t.Errorf("%v prints the password: %s%s", args, out, errOut)
		}
	}
}

// The SDK has a redactor of its own, redactUserinfo, which a test there runs over
// the same cases.
func TestWithoutLogin_SharedCases_KeepNoCredential(t *testing.T) {
	data, err := os.ReadFile("../sdk/tasks/testdata/url_credentials.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ In, Want string }
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("the file holds no case: the test checked nothing")
	}
	for _, tc := range cases {
		if got := withoutLogin(tc.In); got != tc.Want {
			t.Errorf("withoutLogin(%q) = %q, want %q", tc.In, got, tc.Want)
		}
	}
}

// fakeGit puts a shell script in the place of git.
func fakeGit(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestClonePackageRepo_OutOfTime_NamesTheLimitAndLeavesNoDirectory(t *testing.T) {
	fakeGit(t, `mkdir -p "$4/.git"; echo "connecting to $3" >&2; exec sleep 60`)
	dir := filepath.Join(t.TempDir(), "pkgs")
	const timeout = 500 * time.Millisecond

	err := clonePackageRepo(timeout, "https://user:s3cret@host/pkgs.git", dir)
	if want := "git clone timed out after 500ms: connecting to https://host/pkgs.git"; err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the clone left %s: %v", dir, err)
	}
}

func TestPackageRepoUpdate_TheRemoteLostTheBranch_IsAnError(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	origin := originRepo(t, "gate-a")
	if _, errOut, code := run(t, "package", "repo", "add", origin, "--as", "pkgs"); code != 0 {
		t.Fatalf("repo add: %s", errOut)
	}
	git(t, origin, "branch", "-m", "main", "other")

	if out, _, code := run(t, "package", "repo", "update"); code != 1 {
		t.Errorf("repo update exited %d with %q, want 1: the clone can no longer follow its branch", code, out)
	}
}

func TestPullPackageRepo_OutOfTime_NamesTheFetchAndMergesNothing(t *testing.T) {
	merged := filepath.Join(t.TempDir(), "merged")
	fakeGit(t, `[ "$1" = merge ] && touch '`+merged+`'; exec sleep 60`)
	err := pullPackageRepo(100*time.Millisecond, t.TempDir())
	if want := "git fetch timed out after 100ms"; !errors.Is(err, errGitTimedOut) || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
	if _, err := os.Stat(merged); !os.IsNotExist(err) {
		t.Errorf("a merge ran after the fetch timed out: %v", err)
	}
}

// A credential cache that git starts outlives it and holds its output open.
func TestPullPackageRepo_GitLeavesAProcessBehind_SucceedsWithoutWaitingForIt(t *testing.T) {
	fakeGit(t, `[ "$1" = fetch ] && sleep 30 & exit 0`)
	start := time.Now()
	if err := pullPackageRepo(time.Minute, t.TempDir()); err != nil {
		t.Errorf("error = %v, want the pull to succeed", err)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("the pull took %v: it waited for the process git left behind", took)
	}
}

func TestClonePackageRepo_GitFails_IsNoTimeoutAndDeletesNothing(t *testing.T) {
	fakeGit(t, "exit 128")
	dir := t.TempDir()

	err := clonePackageRepo(time.Minute, "https://host/pkgs.git", dir)
	if err == nil || errors.Is(err, errGitTimedOut) {
		t.Errorf("error = %v, want git's own failure", err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("a directory another command made is gone: %v", err)
	}
}

func TestPackageRepoUpdate_AnUninstalledNameIsAnError(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	_, errOut, code := run(t, "package", "repo", "update", "nope")
	if code == 0 {
		t.Fatal("updating a repository that is not installed must fail")
	}
	if !strings.Contains(errOut, "nope") {
		t.Errorf("stderr = %q, want it to name the repository", errOut)
	}
}

// Removing a repository leaves the `use:` entries alone — `package rm` is the
// verb for those — but says which of them stop resolving, because until they
// are removed they fail every mutation in the stores that name them.
func TestPackageRepoRm_RemovesTheCloneAndWarnsAboutUsedPackages(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	origin := originRepo(t, "task-writing")

	if _, _, code := run(t, "package", "repo", "add", origin); code != 0 {
		t.Fatal("setup: repo add")
	}
	if _, _, code := run(t, "package", "add", "--global", "task-writing"); code != 0 {
		t.Fatal("setup: package add")
	}

	out, errOut, code := run(t, "package", "repo", "rm", filepath.Base(origin))
	if code != 0 {
		t.Fatalf("repo rm: exit %d, stderr %q", code, errOut)
	}
	if !strings.HasPrefix(errOut, "warning: the per-user config still uses task-writing") || strings.Contains(out, "warning") {
		t.Errorf("stdout %q, stderr %q; want the warning on stderr alone", out, errOut)
	}
	if _, err := os.Stat(filepath.Join(home, "packages", filepath.Base(origin))); !os.IsNotExist(err) {
		t.Errorf("the clone must be gone, got %v", err)
	}

	// The entry is still there, and now reports what to reinstall.
	out, _, _ = run(t, "package", "list", "--global")
	if !strings.Contains(out, "missing") {
		t.Errorf("package list = %q, want the orphaned entry reported missing", out)
	}
}

// The orphans are references the removal broke, so they print under their own
// key: under `packages` a caller reads them as what was removed.
func TestPackageRepoRm_JSON_NamesUsedPackagesUnderStillUsed(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	origin := originRepo(t, "task-writing")

	if _, _, code := run(t, "package", "repo", "add", origin); code != 0 {
		t.Fatal("setup: repo add")
	}
	if _, _, code := run(t, "package", "add", "--global", "task-writing"); code != 0 {
		t.Fatal("setup: package add")
	}

	name := filepath.Base(origin)
	got := repoRmJSON(t, name)
	if want := []any{"task-writing"}; !reflect.DeepEqual(got["still_used"], want) {
		t.Errorf("still_used = %v, want %v", got["still_used"], want)
	}
	if _, ok := got["packages"]; ok {
		t.Errorf("output = %v, want no packages key", got)
	}
	if path, _ := got["path"].(string); got["name"] != name || filepath.Base(path) != name {
		t.Errorf("output = %v, want the name and path of the removed repository", got)
	}
}

func TestPackageRepoRm_JSON_NothingUsedOmitsStillUsed(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	origin := originRepo(t, "task-writing")

	if _, _, code := run(t, "package", "repo", "add", origin); code != 0 {
		t.Fatal("setup: repo add")
	}

	got := repoRmJSON(t, filepath.Base(origin))
	for _, key := range []string{"still_used", "packages"} {
		if _, ok := got[key]; ok {
			t.Errorf("output = %v, want no %s key", got, key)
		}
	}
}

// A `path:` entry names a directory outside the repository, so it resolves
// after the removal whatever its last segment is called.
func TestPackageRepoRm_JSON_APathEntryOfTheSameNameIsNotStillUsed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	origin := originRepo(t, "task-writing")
	writeCmdPackageAt(t, filepath.Join(home, "vendored", "task-writing"), `hooks:
  - id: gate
    event: pre-create
    run: ["/bin/true"]
`)

	if _, _, code := run(t, "package", "repo", "add", origin); code != 0 {
		t.Fatal("setup: repo add")
	}
	if _, errOut, code := run(t, "package", "add", "--global", "--path", "vendored/task-writing"); code != 0 {
		t.Fatalf("setup: package add --path: %s", errOut)
	}

	got := repoRmJSON(t, filepath.Base(origin))
	if _, ok := got["still_used"]; ok {
		t.Errorf("output = %v, want no still_used key", got)
	}
	if out, _, _ := run(t, "package", "list", "--global"); strings.Contains(out, "missing") {
		t.Errorf("package list = %q, want the path entry to resolve", out)
	}
}

// An entry that does not resolve was broken before the removal, so the removal
// orphans nothing and the human form offers no remedy for it.
func TestPackageRepoRm_AnEntryThatDoesNotResolveIsNotStillUsed(t *testing.T) {
	for _, form := range []string{"json", "human"} {
		t.Run(form, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("TASKMGR_HOME", home)
			if _, _, code := run(t, "package", "repo", "add", originRepo(t, "task-writing"), "--as", "first"); code != 0 {
				t.Fatal("setup: repo add")
			}
			useAbsolutePath(t, home, "first", "task-writing")

			if form == "json" {
				if got := repoRmJSON(t, "first"); got["still_used"] != nil {
					t.Errorf("output = %v, want no still_used key", got)
				}
				return
			}
			out, errOut, code := run(t, "package", "repo", "rm", "first")
			if code != 0 {
				t.Fatalf("repo rm: exit %d, stderr %q", code, errOut)
			}
			if strings.Contains(out+errOut, "warning:") {
				t.Errorf("stdout %q, stderr %q, want no warning", out, errOut)
			}
		})
	}
}

// With a second repository that provides the same name, the entry resolves into
// neither while both are installed, and into the one that stays afterwards.
func TestPackageRepoRm_JSON_APackageAnotherRepositoryProvidesIsNotStillUsed(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	origin := originRepo(t, "task-writing")

	if _, _, code := run(t, "package", "repo", "add", origin, "--as", "first"); code != 0 {
		t.Fatal("setup: repo add first")
	}
	if _, _, code := run(t, "package", "add", "--global", "task-writing"); code != 0 {
		t.Fatal("setup: package add")
	}
	if _, _, code := run(t, "package", "repo", "add", origin, "--as", "second"); code != 0 {
		t.Fatal("setup: repo add second")
	}

	got := repoRmJSON(t, "first")
	if _, ok := got["still_used"]; ok {
		t.Errorf("output = %v, want no still_used key", got)
	}
	if out, _, _ := run(t, "package", "list", "--global"); strings.Contains(out, "missing") {
		t.Errorf("package list = %q, want the entry to resolve into the repository that stays", out)
	}
}

func TestPackageRepoAdd_JSON_NamesProvidedPackagesUnderPackages(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	origin := originRepo(t, "task-writing")

	out, errOut, code := run(t, "package", "repo", "add", origin, "--json")
	if code != 0 {
		t.Fatalf("repo add: exit %d, stderr %q", code, errOut)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("repo add --json: %v\n%s", err, out)
	}
	if want := []any{"task-writing"}; !reflect.DeepEqual(got["packages"], want) {
		t.Errorf("packages = %v, want %v", got["packages"], want)
	}
}

// repoRmJSON removes one installed repository and returns what it printed.
func repoRmJSON(t *testing.T, name string) map[string]any {
	t.Helper()
	out, errOut, code := run(t, "package", "repo", "rm", name, "--json")
	if code != 0 {
		t.Fatalf("repo rm: exit %d, stderr %q", code, errOut)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("repo rm --json: %v\n%s", err, out)
	}
	return got
}

func TestPackageRepoRm_AnUninstalledNameIsAnError(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	if _, _, code := run(t, "package", "repo", "rm", "nope"); code == 0 {
		t.Fatal("removing a repository that is not installed must fail")
	}
}

// A repository is installed for the machine, so the selector that chooses
// between a store and the per-user config has no meaning here and is refused
// rather than silently ignored.
func TestPackageRepo_RejectsGlobal(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	_, errOut, code := run(t, "package", "repo", "list", "--global")
	if code == 0 {
		t.Fatal("--global must be refused on the repo group")
	}
	if !strings.Contains(errOut, "--global") {
		t.Errorf("stderr = %q, want it to name the flag", errOut)
	}
}

func TestPackageRepoList_NothingInstalled(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	out, _, code := run(t, "package", "repo", "list")
	if code != 0 {
		t.Fatalf("repo list: exit %d", code)
	}
	if !strings.Contains(out, "no package repository is installed") {
		t.Errorf("stdout = %q, want it to say nothing is installed", out)
	}
}

// `package rm` takes a `path:` entry by its path, so the remedy for one names
// --path: the name form exits 1 for it.
func TestPackageRepoRm_APathEntryIntoTheRepository_NamesTheRemedyThatRemovesIt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	if _, _, code := run(t, "package", "repo", "add", originRepo(t, "task-writing"), "--as", "first"); code != 0 {
		t.Fatal("setup: repo add")
	}
	if _, errOut, code := run(t, "package", "add", "--global", "--path", "packages/first/task-writing"); code != 0 {
		t.Fatalf("setup: package add --path: %s", errOut)
	}

	_, errOut, code := run(t, "package", "repo", "rm", "first")
	if code != 0 {
		t.Fatalf("repo rm: exit %d, stderr %q", code, errOut)
	}
	want := "remove it with 'taskmgr package rm --path packages/first/task-writing --global'"
	if !strings.Contains(errOut, want) {
		t.Fatalf("stderr = %q, want %q", errOut, want)
	}
	if _, errOut, code := run(t, "package", "rm", "--path", "packages/first/task-writing", "--global"); code != 0 {
		t.Errorf("the printed remedy: exit %d, stderr %q", code, errOut)
	}
}

// One warning for each entry, each with the form that removes that entry, and
// the package once in `still_used` (CLI-SPEC §2.4).
func TestPackageRepoRm_TwoEntriesForOnePackage_WarnForEachAndNameThePackageOnce(t *testing.T) {
	for _, form := range []string{"json", "human"} {
		t.Run(form, func(t *testing.T) {
			t.Setenv("TASKMGR_HOME", t.TempDir())
			if _, _, code := run(t, "package", "repo", "add", originRepo(t, "task-writing"), "--as", "first"); code != 0 {
				t.Fatal("setup: repo add")
			}
			if _, errOut, code := run(t, "package", "add", "--global", "task-writing"); code != 0 {
				t.Fatalf("setup: package add: %s", errOut)
			}
			if _, errOut, code := run(t, "package", "add", "--global", "--path", "packages/first/task-writing"); code != 0 {
				t.Fatalf("setup: package add --path: %s", errOut)
			}

			if form == "json" {
				got := repoRmJSON(t, "first")
				if want := []any{"task-writing"}; !reflect.DeepEqual(got["still_used"], want) {
					t.Errorf("still_used = %v, want %v", got["still_used"], want)
				}
				return
			}
			_, errOut, code := run(t, "package", "repo", "rm", "first")
			if code != 0 {
				t.Fatalf("repo rm: exit %d, stderr %q", code, errOut)
			}
			if got := strings.Count(errOut, "warning:"); got != 2 {
				t.Errorf("stderr = %q, want two warnings, got %d", errOut, got)
			}
			for _, want := range []string{
				"still uses task-writing; remove it with 'taskmgr package rm task-writing --global'",
				"still uses path packages/first/task-writing; remove it with 'taskmgr package rm --path packages/first/task-writing --global'",
			} {
				if !strings.Contains(errOut, want) {
					t.Errorf("stderr = %q, want %q", errOut, want)
				}
			}
		})
	}
}

// The resolution reads a blank `path:` beside a name as a `name:` entry, so the
// remedy for it is the name form.
func TestRemoveArgs_ABlankPathBesideANameIsANameEntry(t *testing.T) {
	if got := removeArgs(tasks.PackageRef{Name: "task-writing", Path: "  "}); got != "task-writing" {
		t.Errorf("removeArgs = %q, want the name", got)
	}
}
