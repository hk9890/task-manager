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

// packagerepo_test.go — resolving a `name:` entry against the installed package
// repositories, and listing what they provide (HOOK-SPEC §3.5).
package tasks

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks/internal/env"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

// repoHome writes packages into named repositories under /hm and returns the
// seam they live on. Each entry is "<repo>/<package>".
func repoHome(t *testing.T, packages ...string) vfs.FS {
	t.Helper()
	fs := vfs.NewMem()
	for _, p := range packages {
		repo, name, ok := strings.Cut(p, "/")
		if !ok {
			t.Fatalf("fixture %q is not <repo>/<package>", p)
		}
		writeHomePackage(t, fs, "/hm", repo, name, []Hook{{ID: "g", Event: "pre-create", Run: []string{"/bin/true"}}})
	}
	return fs
}

func TestResolveRef_NameResolvesInsideTheRepositoryThatProvidesIt(t *testing.T) {
	fs := repoHome(t, "packages-a/doc-policy")

	dir, name, err := resolveRef(fs, PackageRef{Name: "doc-policy"}, "/hm", "/store/.tasks")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if dir != "/hm/packages/packages-a/doc-policy" {
		t.Errorf("dir = %q, want it inside the repository that provides the name", dir)
	}
	if name != "doc-policy" {
		t.Errorf("name = %q, want the package name", name)
	}
}

// The package name is what mints an effective hook id, so a name two
// repositories provide is refused rather than resolved by an ordering rule: a
// denial reporting "pkg:doc-policy:gate" could not otherwise say which package
// refused.
func TestResolveRef_NameInTwoRepositoriesIsRefused(t *testing.T) {
	fs := repoHome(t, "packages-a/doc-policy", "packages-b/doc-policy")

	_, _, err := resolveRef(fs, PackageRef{Name: "doc-policy"}, "/hm", "/store/.tasks")
	if !errors.Is(err, ErrPackageAmbiguous) {
		t.Fatalf("err = %v, want ErrPackageAmbiguous", err)
	}
	for _, repo := range []string{"packages-a", "packages-b"} {
		if !strings.Contains(err.Error(), repo) {
			t.Errorf("error %q must name %s, so the reader knows what to choose between", err, repo)
		}
	}
}

// A name nothing provides is `missing`, not `broken`: the entry is well formed
// and the repair is an install. Callers tell the two apart with errors.Is, and
// `package add` writes a missing entry with a warning rather than refusing it.
func TestResolveRef_NameInNoRepositoryIsMissing(t *testing.T) {
	fs := repoHome(t, "packages-a/other")

	_, _, err := resolveRef(fs, PackageRef{Name: "doc-policy"}, "/hm", "/store/.tasks")
	if !errors.Is(err, ErrPackageMissing) {
		t.Fatalf("err = %v, want ErrPackageMissing", err)
	}
}

func TestResolveRef_NoRepositoriesInstalledIsMissing(t *testing.T) {
	_, _, err := resolveRef(vfs.NewMem(), PackageRef{Name: "doc-policy"}, "/hm", "/store/.tasks")
	if !errors.Is(err, ErrPackageMissing) {
		t.Fatalf("err = %v, want ErrPackageMissing for a home with no packages directory", err)
	}
}

// A `name:` entry with no home resolves to nothing rather than to the relative
// "packages/...", which would resolve against the process working directory —
// a path any local process can plant a hook in.
func TestResolveRef_NameWithNoHomeIsAnError(t *testing.T) {
	_, _, err := resolveRef(vfs.NewMem(), PackageRef{Name: "lint"}, "", "/store/.tasks")
	if err == nil || !strings.Contains(err.Error(), "no taskmgr home") {
		t.Fatalf("err = %v, want it to say the home could not be located", err)
	}
}

// A package directory with no manifest still resolves. Reporting it "not
// installed" would point at the wrong repair — the package is there, and what
// is wrong with it is loadPackage's answer to give.
func TestResolveRef_ADirectoryWithNoManifestStillResolves(t *testing.T) {
	fs := vfs.NewMem()
	if err := fs.MkdirAll("/hm/packages/packages-a/half-written", 0o755); err != nil {
		t.Fatal(err)
	}

	dir, _, err := resolveRef(fs, PackageRef{Name: "half-written"}, "/hm", "/store/.tasks")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := loadPackage(fs, dir, "half-written"); err == nil {
		t.Error("loading it must fail, and that is the error the caller should see")
	} else if errors.Is(err, ErrPackageMissing) {
		t.Errorf("err = %v, want a broken package rather than a missing one", err)
	}
}

func TestPackageRepos_ListsRepositoriesAndWhatTheyProvide(t *testing.T) {
	fs := repoHome(t, "packages-b/lint", "packages-a/doc-policy", "packages-a/style")

	repos, err := packageRepos(fs, "/hm/packages")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(repos) != 2 {
		t.Fatalf("listed %d repositories, want 2: %+v", len(repos), repos)
	}
	// Sorted, so a listing does not reorder itself between runs.
	if repos[0].Name != "packages-a" || repos[1].Name != "packages-b" {
		t.Errorf("names = %q, %q, want them sorted", repos[0].Name, repos[1].Name)
	}
	if got := strings.Join(repos[0].Packages, ","); got != "doc-policy,style" {
		t.Errorf("packages-a provides %q, want doc-policy,style", got)
	}
}

// A repository's own README, licence and .git directory are not packages. A
// listing that reported them would send the reader looking for a manifest that
// was never meant to be there.
func TestPackageRepos_IgnoresWhatIsNotAPackage(t *testing.T) {
	fs := repoHome(t, "packages-a/doc-policy")
	if err := fs.WriteAtomic("/hm/packages/packages-a/README.md", []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fs.MkdirAll("/hm/packages/packages-a/.git/objects", 0o755); err != nil {
		t.Fatal(err)
	}

	repos, err := packageRepos(fs, "/hm/packages")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(repos) != 1 || len(repos[0].Packages) != 1 || repos[0].Packages[0] != "doc-policy" {
		t.Errorf("repos = %+v, want only the one package", repos)
	}
}

func TestPackageRepos_ARepositoryProvidingNothingSaysSo(t *testing.T) {
	fs := vfs.NewMem()
	if err := fs.MkdirAll("/hm/packages/empty-repo", 0o755); err != nil {
		t.Fatal(err)
	}

	repos, err := packageRepos(fs, "/hm/packages")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(repos) != 1 {
		t.Fatalf("listed %d repositories, want the empty one reported: %+v", len(repos), repos)
	}
	if repos[0].Detail == "" {
		t.Error("a repository that provides no package must explain itself")
	}
}

// Nothing installed is a state a fresh machine is in, and a listing can say so.
func TestPackageRepos_NoPackagesDirectoryIsNotAnError(t *testing.T) {
	repos, err := packageRepos(vfs.NewMem(), "/hm/packages")
	if err != nil {
		t.Fatalf("a home with no packages directory must list empty, not fail: %v", err)
	}
	if len(repos) != 0 {
		t.Errorf("repos = %+v, want none", repos)
	}
}

func TestRemovePackageRepo_RemovesOnlyTheNamedRepository(t *testing.T) {
	fs := repoHome(t, "first/lint", "second/style")

	dir, err := removePackageRepoWith("first", fs, env.Fake{Vars: map[string]string{"TASKMGR_HOME": "/hm"}})
	if err != nil || dir != "/hm/packages/first" {
		t.Fatalf("remove = %q, %v; want /hm/packages/first", dir, err)
	}
	assertInstalledRepos(t, fs, "second")
}

func TestRemovePackageRepo_Refused_RemovesNothing(t *testing.T) {
	home := env.Fake{Vars: map[string]string{"TASKMGR_HOME": "/hm"}}
	cases := []struct {
		name, repo string
		env        env.Fake
		errWant    string
	}{
		{"not installed", "absent", home, "is installed at /hm/packages/absent"},
		{"parent directory", "..", home, "invalid repository name"},
		{"path", "first/lint", home, "invalid repository name"},
		{"empty name", "", home, "invalid repository name"},
		{"no home", "first", env.Fake{}, "locate taskmgr home"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := repoHome(t, "first/lint")
			dir, err := removePackageRepoWith(c.repo, fs, c.env)
			if err == nil || !strings.Contains(err.Error(), c.errWant) || dir != "" {
				t.Errorf("remove = %q, %v; want an error with %q", dir, err, c.errWant)
			}
			assertInstalledRepos(t, fs, "first")
		})
	}
}

func TestRemovePackageRepo_DiskFault_IsReturned(t *testing.T) {
	for _, op := range []string{"Stat", "RemoveAll"} {
		t.Run(op, func(t *testing.T) {
			fs := repoHome(t, "first/lint")
			denied := errors.New("permission denied")
			fs.(*vfs.Mem).FailOn(op, "/hm/packages/first", denied)

			dir, err := removePackageRepoWith("first", fs, env.Fake{Vars: map[string]string{"TASKMGR_HOME": "/hm"}})
			if !errors.Is(err, denied) || dir != "" {
				t.Errorf("remove = %q, %v; want the %s fault", dir, err, op)
			}
			assertInstalledRepos(t, fs, "first")
		})
	}
}

func assertInstalledRepos(t *testing.T, fs vfs.FS, want ...string) {
	t.Helper()
	repos, err := packageRepos(fs, "/hm/packages")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range repos {
		got = append(got, r.Name)
	}
	if !slices.Equal(got, want) {
		t.Errorf("installed repositories = %v, want %v", got, want)
	}
}

// globalUses writes the per-user config of /hm and resolves its `use:` list.
func globalUses(t *testing.T, fs vfs.FS, configYAML string) []PackageUse {
	t.Helper()
	if err := fs.WriteAtomic("/hm/config.yaml", []byte(configYAML), 0o644); err != nil {
		t.Fatalf("write global config: %v", err)
	}
	uses, err := globalPackageUses(fs, env.Fake{Vars: map[string]string{"TASKMGR_HOME": "/hm"}})
	if err != nil {
		t.Fatalf("globalPackageUses: %v", err)
	}
	return uses
}

// globalDirs is globalUses reduced to the directories.
func globalDirs(t *testing.T, fs vfs.FS, configYAML string) []string {
	t.Helper()
	uses := globalUses(t, fs, configYAML)
	dirs := make([]string, len(uses))
	for i, u := range uses {
		dirs[i] = u.Dir
	}
	return dirs
}

// The entry travels with its directory: a caller that tells the user how to
// remove it needs the spelling the config holds.
func TestGlobalPackageUses_CarriesTheEntryOfEachDirectory(t *testing.T) {
	fs := repoHome(t, "first/task-writing", "first/doc-policy")

	uses := globalUses(t, fs, "use:\n  - path: packages/first/doc-policy\n  - name: task-writing\n")
	if len(uses) != 2 {
		t.Fatalf("uses = %+v, want two", uses)
	}
	if uses[0].Ref.Path != "packages/first/doc-policy" || uses[0].Ref.Name != "" || uses[0].Dir != "/hm/packages/first/doc-policy" {
		t.Errorf("path entry = %+v", uses[0])
	}
	if uses[1].Ref.Name != "task-writing" || uses[1].Ref.Path != "" || uses[1].Dir != "/hm/packages/first/task-writing" {
		t.Errorf("name entry = %+v", uses[1])
	}
}

func TestGlobalPackageUses_ReturnsWhatEachEntryResolvesToInListOrder(t *testing.T) {
	fs := repoHome(t, "first/task-writing", "first/doc-policy")

	got := globalDirs(t, fs, "use:\n  - name: task-writing\n  - path: packages/first/doc-policy\n")
	want := "/hm/packages/first/task-writing,/hm/packages/first/doc-policy"
	if strings.Join(got, ",") != want {
		t.Errorf("dirs = %v, want %s", got, want)
	}
}

// An absolute `path:` is refused, so it resolves to nothing — also when its
// text spells a directory that exists.
func TestGlobalPackageUses_SkipsAnEntryThatDoesNotResolve(t *testing.T) {
	fs := repoHome(t, "first/task-writing")

	got := globalDirs(t, fs, "use:\n  - path: /hm/packages/first/task-writing\n  - name: not-installed\n")
	if len(got) != 0 {
		t.Errorf("dirs = %v, want none", got)
	}
}

// Resolving reads no manifest: a package that does not load is still in use.
func TestGlobalPackageUses_APackageThatDoesNotLoadStillResolves(t *testing.T) {
	fs := repoHome(t, "first/task-writing")
	if err := fs.WriteAtomic("/hm/packages/first/task-writing/"+PackageManifestName, []byte("hooks: ["), 0o644); err != nil {
		t.Fatal(err)
	}

	got := globalDirs(t, fs, "use:\n  - name: task-writing\n")
	if len(got) != 1 || got[0] != "/hm/packages/first/task-writing" {
		t.Errorf("dirs = %v, want the package directory", got)
	}
}

// A fault fires once, on the first read it matches. One that is still armed
// after the call is the proof that nothing read the manifest. The entry has to
// resolve first: a skipped entry reads no manifest either.
func TestGlobalPackageUses_ReadsNoManifest(t *testing.T) {
	fs := repoHome(t, "first/task-writing")
	manifest := "/hm/packages/first/task-writing/" + PackageManifestName
	armed := errors.New("armed fault")
	fs.(*vfs.Mem).FailOn("ReadFile", manifest, armed)

	if got := globalDirs(t, fs, "use:\n  - name: task-writing\n"); len(got) != 1 {
		t.Fatalf("dirs = %v, want the entry to resolve", got)
	}
	if _, err := fs.ReadFile(manifest); !errors.Is(err, armed) {
		t.Errorf("read after the call = %v, want the fault still armed: resolving read the manifest", err)
	}
}
