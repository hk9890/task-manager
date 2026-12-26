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

package tasks

import (
	"bytes"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

// L2 tests for the three store-move operations (CONFIG-SPEC §5), hermetic on
// vfs.Mem + env.Fake: MoveToCentral (promote), RenameCentral, RelinkCentral.
// Shared fixtures (fakeEnv, makeStore, writeRegistry, testCentral) live in
// resolve_test.go.

// storeDirFor returns the central store directory for a registry name.
func storeDirFor(name string) string {
	return filepath.Join(testCentral, storesSubdir, name)
}

func TestMoveToCentral_MovesFilesAndRegisters(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/myproj", "/dev/myproj/.tasks", "myp")
	if err := m.WriteAtomic("/dev/myproj/.tasks/myp-abc123.md", []byte("---\nid: myp-abc123\n---\n"), 0o644); err != nil {
		t.Fatalf("seed task: %v", err)
	}

	s, err := moveToCentralWith("/dev/myproj", "myproj", m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("moveToCentral: %v", err)
	}

	want := storeDirFor("myproj")
	if s.Dir() != want {
		t.Errorf("store dir = %q, want %q", s.Dir(), want)
	}
	// The project path — not the store's parent — stays the hook working dir.
	if s.Root() != "/dev/myproj" {
		t.Errorf("root = %q, want /dev/myproj", s.Root())
	}
	// The promoted store is registered, so it now has a name to report.
	if s.Name() != "myproj" {
		t.Errorf("name = %q, want myproj", s.Name())
	}
	// The prefix survives, so existing IDs stay valid.
	if s.Prefix() != "myp" {
		t.Errorf("prefix = %q, want myp", s.Prefix())
	}
	if _, err := m.ReadFile(filepath.Join(want, "myp-abc123.md")); err != nil {
		t.Errorf("task file did not move: %v", err)
	}
	if _, err := m.Stat("/dev/myproj/.tasks"); !vfs.IsNotExist(err) {
		t.Errorf("local .tasks must be gone: %v", err)
	}

	// The project now resolves to the central store.
	_, info, err := resolveWith(ResolveOptions{WorkDir: "/dev/myproj"}, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("resolve after promote: %v", err)
	}
	if info.Kind != ResolvedCentral || info.StorePath != want {
		t.Errorf("resolve = %v %q, want central %q", info.Kind, info.StorePath, want)
	}
}

func TestMoveToCentral_Rejections(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/a", "/dev/a/.tasks", "aaa")
	makeStore(t, m, "/dev/b", "/dev/b/.tasks", "bbb")

	// No local store to promote.
	if _, err := moveToCentralWith("/dev/nothing", "nothing", m, fakeEnv(nil), nil); !errors.Is(err, ErrNoStore) {
		t.Errorf("missing local store err = %v, want ErrNoStore", err)
	}
	// Invalid store name.
	if _, err := moveToCentralWith("/dev/a", "bad/name", m, fakeEnv(nil), nil); err == nil {
		t.Error("invalid store name should be rejected")
	}

	if _, err := moveToCentralWith("/dev/a", "taken", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("first promote: %v", err)
	}
	// Duplicate store name.
	if _, err := moveToCentralWith("/dev/b", "taken", m, fakeEnv(nil), nil); !errors.Is(err, ErrStoreExists) {
		t.Errorf("duplicate name err = %v, want ErrStoreExists", err)
	}
	// Duplicate project path: /dev/a is already registered, and a second local
	// store there must not produce a second entry.
	makeStore(t, m, "/dev/a", "/dev/a/.tasks", "aaa")
	if _, err := moveToCentralWith("/dev/a", "other", m, fakeEnv(nil), nil); err == nil {
		t.Error("a project with an entry already should be rejected")
	}
	// The refused promote left the second local store alone.
	if _, err := m.Stat("/dev/a/.tasks"); err != nil {
		t.Errorf("local store must survive a refused promote: %v", err)
	}
}

// TestMoveToCentral_RollsBackEntryOnMoveFailure pins the recovery path: the
// entry is written before the move, but a move that *returns an error* undoes
// it, so the promote can simply be run again. Without the rollback the entry
// blocks every retry — under the same name and, because the project path is
// taken, under any other.
func TestMoveToCentral_RollsBackEntryOnMoveFailure(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/myproj", "/dev/myproj/.tasks", "myp")
	boom := errors.New("move failed")
	m.FailOn("MoveTree", "/dev/myproj/.tasks", boom)

	if _, err := moveToCentralWith("/dev/myproj", "myproj", m, fakeEnv(nil), nil); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the injected move failure", err)
	}

	entries, err := loadRegistry(m, testCentral, testHome)
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("entries = %+v, want the entry rolled back", entries)
	}
	// The local store is intact and still wins resolution, so the project works.
	_, info, err := resolveWith(ResolveOptions{WorkDir: "/dev/myproj"}, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("resolve after failed promote: %v", err)
	}
	if info.Kind != ResolvedLocal || info.StorePath != "/dev/myproj/.tasks" {
		t.Errorf("resolve = %v %q, want the local store to still win", info.Kind, info.StorePath)
	}
	// The retry (the fault is consumed) succeeds under the same name.
	s, err := moveToCentralWith("/dev/myproj", "myproj", m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("retry after a rolled-back promote: %v", err)
	}
	if s.Dir() != storeDirFor("myproj") {
		t.Errorf("retry landed at %q", s.Dir())
	}
}

// TestRenameCentral_RollsBackFolderOnRegistryFailure pins the other half of the
// recovery path: the folder moves first, so a registry write that fails must put
// it back or the store is left with nothing naming it.
func TestRenameCentral_RollsBackFolderOnRegistryFailure(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/myproj", "/dev/myproj/.tasks", "myp")
	if _, err := moveToCentralWith("/dev/myproj", "old", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("promote: %v", err)
	}
	boom := errors.New("registry write failed")
	m.FailOn("WriteAtomic", filepath.Join(testCentral, registryFileName), boom)

	if _, err := renameCentralWith("old", "new", m, fakeEnv(nil)); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the injected registry failure", err)
	}

	if _, err := m.Stat(storeDirFor("new")); !vfs.IsNotExist(err) {
		t.Errorf("the folder should have been moved back, but %s exists", storeDirFor("new"))
	}
	if _, err := m.ReadFile(filepath.Join(storeDirFor("old"), ConfigFileName)); err != nil {
		t.Errorf("store not restored to its old name: %v", err)
	}
	// The project still resolves, unchanged.
	_, info, err := resolveWith(ResolveOptions{WorkDir: "/dev/myproj"}, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("resolve after failed rename: %v", err)
	}
	if info.StorePath != storeDirFor("old") {
		t.Errorf("resolve = %q, want the store still at its old name", info.StorePath)
	}
}

// TestResolve_ReportsIncompleteStore pins that a folder without a config.yaml is
// REPORTED, not skipped.
//
// Skipping it treats a store whose config went missing as if the project had no
// store at all: `taskmgr list` fails with "no .tasks directory found — run
// 'taskmgr init'", and following that advice creates a second, empty store
// beside a folder that still holds every issue file. A folder that is entirely
// absent is a different case — a dangling entry, which is skipped (CONFIG-SPEC
// §3) and is covered below.
func TestResolve_ReportsIncompleteStore(t *testing.T) {
	m := vfs.NewMem()
	writeRegistry(t, m, testCentral, registryEntry{Path: "/dev/proj", Store: "half"})
	// A folder with issue files but no config.
	if err := m.MkdirAll(storeDirFor("half"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := m.WriteAtomic(filepath.Join(storeDirFor("half"), "hlf-abc123.md"), []byte("---\nid: hlf-abc123\n---\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}

	_, _, err := resolveWith(ResolveOptions{WorkDir: "/dev/proj"}, m, fakeEnv(nil), nil)
	if err == nil {
		t.Fatal("resolving into a half-built store should fail")
	}
	if errors.Is(err, ErrNoStore) {
		t.Errorf("err = %v, want a diagnostic rather than ErrNoStore", err)
	}
	if !strings.Contains(err.Error(), "not a finished store") {
		t.Errorf("err = %v, want it to name the incomplete store", err)
	}
	// Named explicitly, the error says the same thing.
	_, _, err = resolveWith(ResolveOptions{StoreName: "half"}, m, fakeEnv(nil), nil)
	if err == nil {
		t.Fatal("--store-name on a half-built store should fail")
	}
	if !strings.Contains(err.Error(), "not a finished store") {
		t.Errorf("err = %v, want it to name the incomplete store", err)
	}
}

// TestResolve_SkipsDanglingEntry pins the other half: an entry whose folder is
// gone entirely is skipped, so a hard-killed promote leaves the project able to
// resolve elsewhere instead of wedged (CONFIG-SPEC §3).
func TestResolve_SkipsDanglingEntry(t *testing.T) {
	m := vfs.NewMem()
	writeRegistry(t, m, testCentral, registryEntry{Path: "/dev/proj", Store: "gone"})

	if _, _, err := resolveWith(ResolveOptions{WorkDir: "/dev/proj"}, m, fakeEnv(nil), nil); !errors.Is(err, ErrNoStore) {
		t.Errorf("err = %v, want ErrNoStore for an entry with no folder", err)
	}
}

func TestRenameCentral_MovesFolderAndEntry(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/myproj", "/dev/myproj/.tasks", "myp")
	if _, err := moveToCentralWith("/dev/myproj", "old", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("promote: %v", err)
	}

	dir, err := renameCentralWith("old", "new", m, fakeEnv(nil))
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if dir != storeDirFor("new") {
		t.Errorf("dir = %q, want %q", dir, storeDirFor("new"))
	}
	if _, err := m.Stat(storeDirFor("old")); !vfs.IsNotExist(err) {
		t.Errorf("old folder must be gone: %v", err)
	}
	if _, err := m.ReadFile(filepath.Join(dir, ConfigFileName)); err != nil {
		t.Errorf("config did not move: %v", err)
	}

	entries, err := loadRegistry(m, testCentral, testHome)
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	if len(entries) != 1 || entries[0].Store != "new" || entries[0].Path != "/dev/myproj" {
		t.Errorf("entries = %+v, want the entry renamed with its path kept", entries)
	}
	// The project still resolves, now through the new name.
	_, info, err := resolveWith(ResolveOptions{WorkDir: "/dev/myproj"}, m, fakeEnv(nil), nil)
	if err != nil || info.StorePath != dir {
		t.Errorf("resolve after rename = %v %q (err %v)", info.Kind, info.StorePath, err)
	}
}

func TestRenameCentral_Rejections(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/a", "/dev/a/.tasks", "aaa")
	makeStore(t, m, "/dev/b", "/dev/b/.tasks", "bbb")
	if _, err := moveToCentralWith("/dev/a", "a", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("promote a: %v", err)
	}
	if _, err := moveToCentralWith("/dev/b", "b", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("promote b: %v", err)
	}

	if _, err := renameCentralWith("ghost", "x", m, fakeEnv(nil)); !errors.Is(err, ErrStoreNotRegistered) {
		t.Errorf("unknown store err = %v, want ErrStoreNotRegistered", err)
	}
	if _, err := renameCentralWith("a", "b", m, fakeEnv(nil)); !errors.Is(err, ErrStoreExists) {
		t.Errorf("taken name err = %v, want ErrStoreExists", err)
	}
	if _, err := renameCentralWith("a", "bad/name", m, fakeEnv(nil)); err == nil {
		t.Error("invalid store name should be rejected")
	}
	// Every refusal left both stores where they were.
	if _, err := m.Stat(storeDirFor("a")); err != nil {
		t.Errorf("store a must survive: %v", err)
	}
	if _, err := m.Stat(storeDirFor("b")); err != nil {
		t.Errorf("store b must survive: %v", err)
	}
}

// TestRenameCentral_RefusesAFolderTheRegistryDoesNotKnow covers the on-disk half
// of the clash check. TestRenameCentral_Rejections covers only the registry-level
// clash, where an entry already carries the new name; this is the other leftover
// — a folder under stores/ with no entry pointing at it, which is exactly what an
// interrupted rename or promote leaves behind.
//
// Without the guard the rename moves a live store onto that folder and the files
// already there are the destination MoveTree refuses, or worse, silently mixes.
func TestRenameCentral_RefusesAFolderTheRegistryDoesNotKnow(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/a", "/dev/a/.tasks", "aaa")
	if _, err := moveToCentralWith("/dev/a", "a", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("promote a: %v", err)
	}

	// An orphaned folder: on disk under stores/, named by no registry entry.
	orphan := storeDirFor("leftover")
	if err := m.MkdirAll(orphan, 0o755); err != nil {
		t.Fatalf("seed the orphaned folder: %v", err)
	}

	if _, err := renameCentralWith("a", "leftover", m, fakeEnv(nil)); !errors.Is(err, ErrStoreExists) {
		t.Errorf("rename onto an orphaned folder: got %v, want ErrStoreExists", err)
	}
	// The refusal must leave the store where it was.
	if _, err := m.Stat(storeDirFor("a")); err != nil {
		t.Errorf("store a must survive a refused rename: %v", err)
	}
}

// TestMoveToCentral_RefusesAFolderTheRegistryDoesNotKnow is the sibling guard in
// the promote path. It shares its shape with the rename guard above and fails the
// same way: a promote onto a leftover folder would put a live store on top of
// files nothing accounts for.
func TestMoveToCentral_RefusesAFolderTheRegistryDoesNotKnow(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/proj", "/dev/proj/.tasks", "prj")

	orphan := storeDirFor("proj")
	if err := m.MkdirAll(orphan, 0o755); err != nil {
		t.Fatalf("seed the orphaned folder: %v", err)
	}

	if _, err := moveToCentralWith("/dev/proj", "proj", m, fakeEnv(nil), nil); !errors.Is(err, ErrStoreExists) {
		t.Errorf("promote onto an orphaned folder: got %v, want ErrStoreExists", err)
	}
	// The project store must still be where it started.
	if _, err := m.Stat("/dev/proj/.tasks"); err != nil {
		t.Errorf("the project store must survive a refused promote: %v", err)
	}
}

func TestRelinkCentral_RepointsEntry(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/oldhome", "/dev/oldhome/.tasks", "prj")
	if _, err := moveToCentralWith("/dev/oldhome", "prj", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("promote: %v", err)
	}
	// The project moves on disk.
	if err := m.MkdirAll("/dev/newhome", 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	project, err := relinkCentralWith("/dev/newhome", "prj", m, fakeEnv(nil))
	if err != nil {
		t.Fatalf("relink: %v", err)
	}
	if project != "/dev/newhome" {
		t.Errorf("project = %q, want /dev/newhome", project)
	}

	// The new location resolves; the old one no longer does.
	_, info, err := resolveWith(ResolveOptions{WorkDir: "/dev/newhome"}, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("resolve at new path: %v", err)
	}
	if info.Kind != ResolvedCentral || info.ProjectPath != "/dev/newhome" {
		t.Errorf("resolve = %v %q", info.Kind, info.ProjectPath)
	}
	if _, _, err := resolveWith(ResolveOptions{WorkDir: "/dev/oldhome"}, m, fakeEnv(nil), nil); !errors.Is(err, ErrNoStore) {
		t.Errorf("old path err = %v, want ErrNoStore", err)
	}
	// Relink touches no files.
	if _, err := m.ReadFile(filepath.Join(storeDirFor("prj"), ConfigFileName)); err != nil {
		t.Errorf("store files must be untouched: %v", err)
	}
}

func TestRelinkCentral_Rejections(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/a", "/dev/a/.tasks", "aaa")
	makeStore(t, m, "/dev/b", "/dev/b/.tasks", "bbb")
	if _, err := moveToCentralWith("/dev/a", "a", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("promote a: %v", err)
	}
	if _, err := moveToCentralWith("/dev/b", "b", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("promote b: %v", err)
	}

	if _, err := relinkCentralWith("/dev/a", "ghost", m, fakeEnv(nil)); !errors.Is(err, ErrStoreNotRegistered) {
		t.Errorf("unknown store err = %v, want ErrStoreNotRegistered", err)
	}
	// Pointing b's entry at a's project would give one path two stores.
	if _, err := relinkCentralWith("/dev/a", "b", m, fakeEnv(nil)); err == nil {
		t.Error("re-pointing onto an already-registered path should be rejected")
	}
	// Re-pointing an entry at the path it already has is a no-op, not a clash.
	if _, err := relinkCentralWith("/dev/a", "a", m, fakeEnv(nil)); err != nil {
		t.Errorf("self-relink should be allowed: %v", err)
	}
}

// TestRelinkCentral_RefusesMissingProject pins the guard against a typo'd path:
// canonicalize falls back to the lexical form for a path that does not exist, so
// without an explicit check a typo silently points a live entry at nothing.
func TestRelinkCentral_RefusesMissingProject(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/a", "/dev/a/.tasks", "aaa")
	if _, err := moveToCentralWith("/dev/a", "a", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("promote: %v", err)
	}

	if _, err := relinkCentralWith("/dev/typo", "a", m, fakeEnv(nil)); err == nil {
		t.Fatal("re-pointing at a nonexistent directory should be rejected")
	}
	// The entry still points where it did.
	entries, err := loadRegistry(m, testCentral, testHome)
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "/dev/a" {
		t.Errorf("entries = %+v, want the original path untouched", entries)
	}
}

// TestCentralNameClash_ErrorNamesCentralStore pins the error wording: a central
// name collision must not report ".tasks directory already exists", which points
// the reader at the project's local store instead of the registry.
func TestCentralNameClash_ErrorNamesCentralStore(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/a", "/dev/a/.tasks", "aaa")
	makeStore(t, m, "/dev/b", "/dev/b/.tasks", "bbb")
	if _, err := moveToCentralWith("/dev/a", "taken", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("promote a: %v", err)
	}

	_, err := moveToCentralWith("/dev/b", "taken", m, fakeEnv(nil), nil)
	if !errors.Is(err, ErrStoreExists) {
		t.Fatalf("err = %v, want ErrStoreExists", err)
	}
	if !strings.Contains(err.Error(), `central store "taken"`) {
		t.Errorf("err = %q, want it to name the central store", err)
	}
	if strings.Contains(err.Error(), DataDirName) {
		t.Errorf("err = %q, must not point at a local %s directory", err, DataDirName)
	}

	_, err = renameCentralWith("taken", "taken", m, fakeEnv(nil))
	if !errors.Is(err, ErrStoreExists) || !strings.Contains(err.Error(), "central store") {
		t.Errorf("rename onto a taken name err = %v, want a central-store ErrStoreExists", err)
	}
}

// TestRelinkCentral_RefusesDanglingEntry checks the guard that keeps relink from
// writing an entry resolution would ignore.
func TestRelinkCentral_RefusesDanglingEntry(t *testing.T) {
	m := vfs.NewMem()
	writeRegistry(t, m, testCentral, registryEntry{Path: "/dev/gone", Store: "ghost"})
	if err := m.MkdirAll("/dev/newhome", 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	if _, err := relinkCentralWith("/dev/newhome", "ghost", m, fakeEnv(nil)); !errors.Is(err, ErrNoStore) {
		t.Errorf("err = %v, want ErrNoStore for a missing store folder", err)
	}
	// The registry is unchanged.
	entries, err := loadRegistry(m, testCentral, testHome)
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "/dev/gone" {
		t.Errorf("entries = %+v, want the original entry untouched", entries)
	}
}

// crossFS is a Mem on which the central root is a filesystem of its own: no tree
// moves in or out of it by a rename.
type crossFS struct {
	*vfs.Mem
	keep string // a tree RemoveAll cannot remove
}

func (f crossFS) MoveTree(src, dst string) error {
	if isAncestorOrEqual(testCentral, src) != isAncestorOrEqual(testCentral, dst) {
		return vfs.ErrCrossDevice
	}
	return f.Mem.MoveTree(src, dst)
}

func (f crossFS) RemoveAll(path string) error {
	if path == f.keep {
		return errors.New("permission denied")
	}
	return f.Mem.RemoveAll(path)
}

func newCrossFS(t *testing.T) (fs crossFS, staging string) {
	t.Helper()
	fs = crossFS{Mem: vfs.NewMem()}
	makeStore(t, fs.Mem, "/dev/proj", "/dev/proj/.tasks", "prj")
	if err := fs.WriteAtomic("/dev/proj/.tasks/prj-abc123.md", []byte("issue"), 0o644); err != nil {
		t.Fatal(err)
	}
	return fs, filepath.Join(testCentral, storesSubdir, stagingPrefix+"demo")
}

func TestMoveToCentral_CrossDevice_MovesTheWholeStore(t *testing.T) {
	fs, staging := newCrossFS(t)
	if _, err := moveToCentralWith("/dev/proj", "demo", fs, fakeEnv(nil), nil); err != nil {
		t.Fatalf("moveToCentral: %v", err)
	}
	if got, err := fs.ReadFile(filepath.Join(storeDirFor("demo"), "prj-abc123.md")); err != nil || string(got) != "issue" {
		t.Errorf("issue in the central store = %q, %v", got, err)
	}
	for _, gone := range []string{"/dev/proj/.tasks", "/dev/proj/.tasks" + movedSuffix, staging} {
		if _, err := fs.Stat(gone); !vfs.IsNotExist(err) {
			t.Errorf("%s is still there after the move: %v", gone, err)
		}
	}
}

// Each step that can fail before the store is published leaves it whole and in
// use at the project, and the same command works when the cause is gone.
func TestMoveToCentral_CrossDevice_FailedStep_LeavesTheStoreAndAllowsARetry(t *testing.T) {
	boom := errors.New("simulated failure")
	for name, inject := range map[string]func(fs crossFS, staging string){
		"copy":      func(fs crossFS, _ string) { fs.FailOn("CopyTree", "/dev/proj/.tasks", boom) },
		"set aside": func(fs crossFS, _ string) { fs.FailOn("MoveTree", "/dev/proj/.tasks", boom) },
		"publish":   func(fs crossFS, staging string) { fs.FailOn("MoveTree", staging, boom) },
	} {
		t.Run(name, func(t *testing.T) {
			fs, staging := newCrossFS(t)
			inject(fs, staging)
			if _, err := moveToCentralWith("/dev/proj", "demo", fs, fakeEnv(nil), nil); !errors.Is(err, boom) {
				t.Fatalf("err = %v, want the injected failure", err)
			}
			_, info, err := resolveWith(ResolveOptions{WorkDir: "/dev/proj"}, fs, fakeEnv(nil), nil)
			if err != nil || info.Kind != ResolvedLocal {
				t.Fatalf("resolve = %+v, %v; want the local store", info, err)
			}
			if _, err := fs.Stat("/dev/proj/.tasks/prj-abc123.md"); err != nil {
				t.Errorf("the issue left the project: %v", err)
			}
			if _, err := moveToCentralWith("/dev/proj", "demo", fs, fakeEnv(nil), nil); err != nil {
				t.Errorf("retry: %v", err)
			}
		})
	}
}

// Old files that cannot be removed do not undo a move that is complete.
func TestMoveToCentral_CrossDevice_UnremovableSource_SucceedsAndLogsTheLeftover(t *testing.T) {
	fs, _ := newCrossFS(t)
	fs.keep = "/dev/proj/.tasks" + movedSuffix
	var buf bytes.Buffer
	lg := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if _, err := moveToCentralWith("/dev/proj", "demo", fs, fakeEnv(nil), []Option{WithLogger(lg)}); err != nil {
		t.Fatalf("moveToCentral: %v", err)
	}
	if rec := find(records(t, &buf), "store_move_leftover"); rec == nil || rec["path"] != fs.keep {
		t.Errorf("store_move_leftover record = %v, want one naming %s", rec, fs.keep)
	}
	_, info, err := resolveWith(ResolveOptions{WorkDir: "/dev/proj"}, fs, fakeEnv(nil), nil)
	if err != nil || info.StorePath != storeDirFor("demo") {
		t.Errorf("resolve = %+v, %v; want the central store", info, err)
	}
}

// A staging directory this run did not make may hold the only copy of a store.
func TestMoveToCentral_CrossDevice_ForeignStaging_RefusedAndKept(t *testing.T) {
	fs, staging := newCrossFS(t)
	if err := fs.MkdirAll(staging, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(staging, "old-aaa111.md")
	if err := fs.WriteAtomic(old, []byte("another project's issue"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := moveToCentralWith("/dev/proj", "demo", fs, fakeEnv(nil), nil); err == nil || !strings.Contains(err.Error(), staging) {
		t.Errorf("err = %v, want a refusal that names %s", err, staging)
	}
	if _, err := fs.Stat(old); err != nil {
		t.Errorf("the staged copy was deleted: %v", err)
	}
}

// killedPromote leaves the state of a promote that was killed with the registry
// entry written: before the store was set aside, or after.
func killedPromote(t *testing.T, setAside bool) (fs crossFS, staging string) {
	t.Helper()
	fs, staging = newCrossFS(t)
	writeRegistry(t, fs.Mem, testCentral, registryEntry{Path: "/dev/proj", Store: "demo"})
	if err := fs.MkdirAll(filepath.Dir(staging), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fs.CopyTree("/dev/proj/.tasks", staging); err != nil {
		t.Fatal(err)
	}
	if setAside {
		if err := fs.MoveTree("/dev/proj/.tasks", "/dev/proj/.tasks"+movedSuffix); err != nil {
			t.Fatal(err)
		}
	}
	return fs, staging
}

func TestMoveToCentral_KilledDuringTheCopy_RetryNamesTheStagingThenWorks(t *testing.T) {
	fs, staging := killedPromote(t, false)
	if _, err := moveToCentralWith("/dev/proj", "demo", fs, fakeEnv(nil), nil); err == nil || !strings.Contains(err.Error(), staging) {
		t.Fatalf("retry = %v, want a refusal that names %s", err, staging)
	}
	if err := fs.RemoveAll(staging); err != nil {
		t.Fatal(err)
	}
	if _, err := moveToCentralWith("/dev/proj", "demo", fs, fakeEnv(nil), nil); err != nil {
		t.Errorf("retry without the staging directory: %v", err)
	}
}

func TestResolve_PromoteKilledBeforeThePublish_NamesBothCopies(t *testing.T) {
	fs, staging := killedPromote(t, true)
	aside := "/dev/proj/.tasks" + movedSuffix
	for name, opts := range map[string]ResolveOptions{"directory": {WorkDir: "/dev/proj"}, "store name": {StoreName: "demo"}} {
		_, _, err := resolveWith(opts, fs, fakeEnv(nil), nil)
		if err == nil || errors.Is(err, ErrNoStore) || !strings.Contains(err.Error(), aside) || !strings.Contains(err.Error(), staging) {
			t.Errorf("resolve by %s = %v, want an error that names %s and %s", name, err, aside, staging)
		}
	}
}

// A finished promote can leave .tasks.moved with a part of the old files. When the
// central store goes missing later, they must not be offered as the whole store.
func TestResolve_LeftoverOfAFinishedPromote_IsNotAnInterruptedMove(t *testing.T) {
	fs, staging := killedPromote(t, true)
	if err := fs.RemoveAll(staging); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveWith(ResolveOptions{WorkDir: "/dev/proj"}, fs, fakeEnv(nil), nil); !errors.Is(err, ErrNoStore) {
		t.Errorf("resolve = %v, want ErrNoStore", err)
	}
}

// stuckFS fails the publish of the copy and every rename back to the project.
type stuckFS struct{ crossFS }

func (f stuckFS) MoveTree(src, dst string) error {
	if strings.Contains(src, stagingPrefix) || dst == "/dev/proj/.tasks" {
		return errors.New("read-only file system")
	}
	return f.crossFS.MoveTree(src, dst)
}

func TestMoveToCentral_StoreCannotBePutBack_KeepsTheEntryThatNamesIt(t *testing.T) {
	cross, staging := newCrossFS(t)
	fs := stuckFS{cross}
	if _, err := moveToCentralWith("/dev/proj", "demo", fs, fakeEnv(nil), nil); !errors.Is(err, errNotRestored) {
		t.Fatalf("move = %v, want errNotRestored", err)
	}
	_, _, err := resolveWith(ResolveOptions{WorkDir: "/dev/proj"}, fs, fakeEnv(nil), nil)
	if err == nil || errors.Is(err, ErrNoStore) || !strings.Contains(err.Error(), staging) {
		t.Errorf("resolve = %v, want the interrupted move named", err)
	}
	if _, err := initCentralWith("/dev/proj", "demo", "", fs, fakeEnv(nil), nil); err == nil {
		t.Error("init made an empty store beside the two copies")
	}
}

// setAsideFS sets the store aside, reports a failure, and cannot rename it back.
type setAsideFS struct{ crossFS }

func (f setAsideFS) MoveTree(src, dst string) error {
	if dst == "/dev/proj/.tasks" {
		return errors.New("read-only file system")
	}
	err := f.crossFS.MoveTree(src, dst)
	if err == nil && src == "/dev/proj/.tasks" {
		err = errors.New("fsync failed")
	}
	return err
}

func TestMoveToCentral_SetAsideNotDurableNorUndone_KeepsBothCopies(t *testing.T) {
	cross, staging := newCrossFS(t)
	if _, err := moveToCentralWith("/dev/proj", "demo", setAsideFS{cross}, fakeEnv(nil), nil); !errors.Is(err, errNotRestored) {
		t.Fatalf("move = %v, want errNotRestored", err)
	}
	for _, dir := range []string{staging, "/dev/proj/.tasks" + movedSuffix} {
		if _, err := cross.Stat(filepath.Join(dir, "prj-abc123.md")); err != nil {
			t.Errorf("the copy at %s is not whole: %v", dir, err)
		}
	}
}

func TestRenameCentral_RegistryWrittenButNotDurable_KeepsTheOldName(t *testing.T) {
	m := vfs.NewMem()
	writeRegistry(t, m, testCentral, registryEntry{Path: "/dev/proj", Store: "old"})
	makeStore(t, m, "/dev/proj", storeDirFor("old"), "prj")
	fs := &undurableWrites{Mem: m, left: 1}
	if _, err := renameCentralWith("old", "new", fs, fakeEnv(nil)); err == nil {
		t.Fatal("rename reported success")
	}
	_, info, err := resolveWith(ResolveOptions{WorkDir: "/dev/proj"}, m, fakeEnv(nil), nil)
	if err != nil || info.StorePath != storeDirFor("old") {
		t.Errorf("resolve = %+v, %v; want the store under its old name", info, err)
	}
	if _, err := renameCentralWith("old", "new", fs, fakeEnv(nil)); err != nil {
		t.Errorf("retry: %v", err)
	}
}

// oneWayFS renames a central store, reports a failure, and cannot rename it back.
type oneWayFS struct{ *vfs.Mem }

func (f oneWayFS) MoveTree(src, dst string) error {
	if dst == storeDirFor("old") {
		return errors.New("read-only file system")
	}
	return errors.Join(f.Mem.MoveTree(src, dst), errors.New("fsync failed"))
}

func TestRenameCentral_CannotBeUndone_EntryFollowsTheStore(t *testing.T) {
	m := vfs.NewMem()
	writeRegistry(t, m, testCentral, registryEntry{Path: "/dev/proj", Store: "old"})
	makeStore(t, m, "/dev/proj", storeDirFor("old"), "prj")
	if _, err := renameCentralWith("old", "new", oneWayFS{m}, fakeEnv(nil)); !errors.Is(err, errNotRestored) {
		t.Fatalf("rename = %v, want errNotRestored", err)
	}
	_, info, err := resolveWith(ResolveOptions{WorkDir: "/dev/proj"}, m, fakeEnv(nil), nil)
	if err != nil || info.StorePath != storeDirFor("new") {
		t.Errorf("resolve = %+v, %v; want the store under its new name", info, err)
	}
}

// undurableFS does the rename of the tree at from and then reports a failure, as
// a rename whose directory cannot be synced does.
type undurableFS struct {
	crossFS
	from string
	err  error
}

func (f *undurableFS) MoveTree(src, dst string) error {
	err := f.crossFS.MoveTree(src, dst)
	if err == nil && src == f.from && f.err != nil {
		err, f.err = f.err, nil
	}
	return err
}

func TestMoveToCentral_RenameDoneButNotDurable_PutsTheStoreBack(t *testing.T) {
	boom := errors.New("fsync failed")
	cross, staging := newCrossFS(t)
	for _, from := range []string{"/dev/proj/.tasks", staging} {
		fs := &undurableFS{crossFS: cross, from: from, err: boom}
		if _, err := moveToCentralWith("/dev/proj", "demo", fs, fakeEnv(nil), nil); !errors.Is(err, boom) {
			t.Fatalf("move with a failure on %s = %v, want the failure", from, err)
		}
		_, info, err := resolveWith(ResolveOptions{WorkDir: "/dev/proj"}, fs, fakeEnv(nil), nil)
		if err != nil || info.Kind != ResolvedLocal {
			t.Errorf("after a failure on %s, resolve = %+v, %v; want the local store", from, info, err)
		}
	}
}

func TestMoveToCentral_StoreThatDoesNotOpen_RefusedBeforeAnyWrite(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/proj", "/dev/proj/.tasks", "prj")
	if err := m.Remove("/dev/proj/.tasks/" + ConfigFileName); err != nil {
		t.Fatal(err)
	}
	if _, err := moveToCentralWith("/dev/proj", "demo", m, fakeEnv(nil), nil); err == nil {
		t.Error("a store with no config was moved")
	}
	if _, err := m.Stat("/dev/proj/.tasks"); err != nil {
		t.Errorf("the store left the project: %v", err)
	}
}

// A local store above the project wins resolution, so the promoted store would
// not answer in its own project.
func TestMoveToCentral_BelowAnotherLocalStore_Refused(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/mono", "/mono/.tasks", "mon")
	makeStore(t, m, "/mono/api", "/mono/api/.tasks", "api")
	if _, err := moveToCentralWith("/mono/api", "api", m, fakeEnv(nil), nil); err == nil || !strings.Contains(err.Error(), "/mono/.tasks") {
		t.Errorf("promote below a local store = %v, want a refusal that names it", err)
	}
	if _, err := m.Stat("/mono/api/.tasks"); err != nil {
		t.Errorf("a refused promote moved the store: %v", err)
	}
}

// linkedFS resolves the project's .tasks as a symbolic link to elsewhere.
type linkedFS struct{ *vfs.Mem }

func (f linkedFS) EvalSymlinks(path string) (string, error) {
	if path == "/dev/proj/.tasks" {
		return "/dev/main/.tasks", nil
	}
	return f.Mem.EvalSymlinks(path)
}

func TestMoveToCentral_SymlinkedStore_RefusedBeforeAnyWrite(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/dev/proj", "/dev/proj/.tasks", "prj")
	_, err := moveToCentralWith("/dev/proj", "demo", linkedFS{m}, fakeEnv(nil), nil)
	if err == nil || !strings.Contains(err.Error(), "/dev/main/.tasks") {
		t.Errorf("err = %v, want the link refused, naming its target", err)
	}
	if entries, err := loadRegistry(m, testCentral, testHome); err != nil || len(entries) != 0 {
		t.Errorf("registry = %+v, %v; want no entry", entries, err)
	}
}

// TestRelinkCentral_RefusesAnUnfinishedStore pins that relink applies the same
// completeness test resolution does.
//
// Checking only that the folder is a directory lets relink report success on an
// entry the very next command skips: CLI-SPEC promises relink "will not create a
// dangling entry", and that is exactly what it created.
func TestRelinkCentral_RefusesAnUnfinishedStore(t *testing.T) {
	m := vfs.NewMem()
	writeRegistry(t, m, testCentral, registryEntry{Path: "/dev/old", Store: "half"})
	if err := m.MkdirAll(storeDirFor("half"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.MkdirAll("/dev/new", 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := relinkCentralWith("/dev/new", "half", m, fakeEnv(nil))
	if err == nil {
		t.Fatal("relink onto a folder with no config.yaml should fail")
	}
	if !errors.Is(err, ErrNoStore) {
		t.Errorf("err = %v, want ErrNoStore", err)
	}
	if !strings.Contains(err.Error(), "not a finished store") {
		t.Errorf("err = %v, want it to say the store is unfinished", err)
	}
}

// A launcher may lower-case a link's store name, so a new name that differs from
// a registered one only in case is refused wherever a name is chosen.
func TestNewStoreName_RefusesACaseOnlyTwin(t *testing.T) {
	m := vfs.NewMem()
	mkProject(t, m, "/dev/a")
	mkProject(t, m, "/dev/b")
	if _, err := initCentralWith("/dev/a", "Proj", "", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("init Proj: %v", err)
	}
	if _, err := initCentralWith("/dev/b", "proj", "", m, fakeEnv(nil), nil); !errors.Is(err, ErrStoreExists) {
		t.Errorf("init proj beside Proj: err = %v, want ErrStoreExists", err)
	}

	makeStore(t, m, "/dev/c", "/dev/c/.tasks", "ccc")
	if _, err := moveToCentralWith("/dev/c", "PROJ", m, fakeEnv(nil), nil); !errors.Is(err, ErrStoreExists) {
		t.Errorf("promote to PROJ beside Proj: err = %v, want ErrStoreExists", err)
	}
	if _, err := moveToCentralWith("/dev/c", "other", m, fakeEnv(nil), nil); err != nil {
		t.Fatalf("promote other: %v", err)
	}
	if _, err := renameCentralWith("other", "pROJ", m, fakeEnv(nil)); !errors.Is(err, ErrStoreExists) {
		t.Errorf("rename to pROJ beside Proj: err = %v, want ErrStoreExists", err)
	}
	// A store may change the case of its own name.
	if _, err := renameCentralWith("Proj", "proj", m, fakeEnv(nil)); err != nil {
		t.Errorf("rename Proj to proj: %v", err)
	}
}
