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
	"errors"
	"fmt"
	iofs "io/fs"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/hk9890/task-manager/sdk/tasks/internal/env"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

// --- pure helpers (L1) ----------------------------------------------------

func TestResolve_ExpandHomeAndLexCanon(t *testing.T) {
	const home = "/home/u"
	cases := []struct{ in, base, want string }{
		{"~", "/x", "/home/u"},
		{"~/dev/p", "/x", "/home/u/dev/p"},
		{"/abs/p", "/x", "/abs/p"},
		{"rel/p", "/base", "/base/rel/p"},
		{"~root/p", "/x", "/x/~root/p"}, // only a leading "~" or "~/" expands
		{"/a/b/../c", "/x", "/a/c"},     // Clean
	}
	for _, c := range cases {
		if got := lexCanon(c.in, home, c.base); got != c.want {
			t.Errorf("lexCanon(%q, home, %q) = %q, want %q", c.in, c.base, got, c.want)
		}
	}
}

func TestIsAncestorOrEqual_SegmentBoundary(t *testing.T) {
	yes := [][2]string{{"/a", "/a"}, {"/a", "/a/b"}, {"/a/b", "/a/b/c"}, {"/", "/a"}}
	no := [][2]string{{"/a/project", "/a/projectX"}, {"/a/b", "/a"}, {"/x", "/y"}}
	for _, p := range yes {
		if !isAncestorOrEqual(p[0], p[1]) {
			t.Errorf("isAncestorOrEqual(%q,%q) = false, want true", p[0], p[1])
		}
	}
	for _, p := range no {
		if isAncestorOrEqual(p[0], p[1]) {
			t.Errorf("isAncestorOrEqual(%q,%q) = true, want false", p[0], p[1])
		}
	}
}

func TestResolve_LongestAncestorIndex(t *testing.T) {
	paths := []string{"/a", "/a/b", "/other"}
	if got := longestAncestorIndex("/a/b/c", paths); got != 1 {
		t.Errorf("longest = %d, want 1 (/a/b)", got)
	}
	if got := longestAncestorIndex("/a/x", paths); got != 0 {
		t.Errorf("longest = %d, want 0 (/a)", got)
	}
	if got := longestAncestorIndex("/nope", paths); got != -1 {
		t.Errorf("longest = %d, want -1", got)
	}
}

func TestValidStoreName_Grammar(t *testing.T) {
	ok := []string{"a", "my-project", "Proj_1", "a.b", "x" + string(make([]byte, 0))}
	bad := []string{"", ".", "..", ".hidden", "-leading", "with/slash", "with space"}
	for _, n := range ok {
		if !validStoreName(n) {
			t.Errorf("validStoreName(%q) = false, want true", n)
		}
	}
	for _, n := range bad {
		if validStoreName(n) {
			t.Errorf("validStoreName(%q) = true, want false", n)
		}
	}
	// 64 chars ok, 65 not.
	if !validStoreName(repeat("a", 64)) {
		t.Error("64-char name should be valid")
	}
	if validStoreName(repeat("a", 65)) {
		t.Error("65-char name should be invalid")
	}
}

func TestDerivePrefix_FromProjectName(t *testing.T) {
	cases := map[string]string{
		"/home/u/My-Project": "myprojec", // lowercased, non-alnum stripped, truncated to 8
		"/home/u/123abc":     "abc",      // leading digits removed
		"/home/u/999":        "task",     // nothing usable
	}
	for in, want := range cases {
		if got := DerivePrefix(in); got != want {
			t.Errorf("DerivePrefix(%q) = %q, want %q", in, got, want)
		}
	}
}

func repeat(s string, n int) string {
	out := make([]byte, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, s[0])
	}
	return string(out)
}

// --- resolution (L2, hermetic via Mem + env.Fake) -------------------------

const testHome = "/home/u"
const testCentral = "/home/u/.taskmgr"

// fakeEnv returns an env.Fake rooted at testHome with the given extra vars.
func fakeEnv(vars map[string]string) env.Fake {
	return env.Fake{Home: testHome, Vars: vars}
}

// makeStore creates a store at dir (data dir) tracking project root in m.
func makeStore(t *testing.T, m *vfs.Mem, root, dir, prefix string) {
	t.Helper()
	if _, err := initData(root, dir, prefix, m, env.NewOS(), nil); err != nil {
		t.Fatalf("initData(%s): %v", dir, err)
	}
}

// writeRegistry writes mapping.yaml under croot with the given entries.
func writeRegistry(t *testing.T, m *vfs.Mem, croot string, entries ...registryEntry) {
	t.Helper()
	if err := m.MkdirAll(croot, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", croot, err)
	}
	data, err := yaml.Marshal(registryFile{Version: 1, Stores: entries})
	if err != nil {
		t.Fatalf("marshal registry: %v", err)
	}
	if err := m.WriteAtomic(filepath.Join(croot, registryFileName), data, 0o644); err != nil {
		t.Fatalf("write registry: %v", err)
	}
}

func TestResolve_LocalOnly(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/proj", "/proj/.tasks", "prj")

	s, info, err := resolveWith(ResolveOptions{WorkDir: "/proj/src/deep"}, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if info.Kind != ResolvedLocal {
		t.Errorf("kind = %v, want ResolvedLocal", info.Kind)
	}
	if info.StorePath != "/proj/.tasks" || info.ProjectPath != "/proj" {
		t.Errorf("paths = %q / %q", info.StorePath, info.ProjectPath)
	}
	if s.Prefix() != "prj" {
		t.Errorf("prefix = %q", s.Prefix())
	}
}

func TestResolve_CentralFallback(t *testing.T) {
	m := vfs.NewMem()
	storeDir := filepath.Join(testCentral, storesSubdir, "proj")
	makeStore(t, m, "/proj", storeDir, "prj")
	writeRegistry(t, m, testCentral, registryEntry{Path: "/proj", Store: "proj"})

	s, info, err := resolveWith(ResolveOptions{WorkDir: "/proj/src"}, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if info.Kind != ResolvedCentral {
		t.Errorf("kind = %v, want ResolvedCentral", info.Kind)
	}
	if info.StorePath != storeDir || info.ProjectPath != "/proj" {
		t.Errorf("paths = %q / %q", info.StorePath, info.ProjectPath)
	}
	// The store must be usable: its root (hook cwd) is the project, not the central dir.
	if s.Root() != "/proj" {
		t.Errorf("central store Root() = %q, want /proj (hook working dir)", s.Root())
	}
}

func TestResolve_LocalWins(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/proj", "/proj/.tasks", "loc")
	storeDir := filepath.Join(testCentral, storesSubdir, "proj")
	makeStore(t, m, "/proj", storeDir, "cen")
	writeRegistry(t, m, testCentral, registryEntry{Path: "/proj", Store: "proj"})

	_, info, err := resolveWith(ResolveOptions{WorkDir: "/proj"}, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if info.Kind != ResolvedLocal || info.StorePath != "/proj/.tasks" {
		t.Errorf("expected local win, got kind=%v path=%q", info.Kind, info.StorePath)
	}
}

func TestResolve_LongestPrefix(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/a", filepath.Join(testCentral, storesSubdir, "a"), "aa")
	makeStore(t, m, "/a/b", filepath.Join(testCentral, storesSubdir, "ab"), "ab")
	writeRegistry(t, m, testCentral,
		registryEntry{Path: "/a", Store: "a"},
		registryEntry{Path: "/a/b", Store: "ab"},
	)
	_, info, err := resolveWith(ResolveOptions{WorkDir: "/a/b/c"}, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if info.ProjectPath != "/a/b" {
		t.Errorf("project = %q, want /a/b (longest prefix)", info.ProjectPath)
	}
}

func TestResolve_DanglingSkipped(t *testing.T) {
	m := vfs.NewMem()
	// Registry references a store whose subfolder was never created.
	writeRegistry(t, m, testCentral, registryEntry{Path: "/proj", Store: "ghost"})
	_, _, err := resolveWith(ResolveOptions{WorkDir: "/proj"}, m, fakeEnv(nil), nil)
	if !errors.Is(err, ErrNoStore) {
		t.Errorf("dangling-only registry should yield ErrNoStore, got %v", err)
	}
}

func TestResolve_TildeIsTheUsersHome(t *testing.T) {
	m := vfs.NewMem()
	writeRegistry(t, m, testCentral, registryEntry{Path: "~/dev/proj", Store: "proj"})
	makeStore(t, m, testHome+"/dev/proj", storeDirFor("proj"), "prj")
	if err := m.WriteAtomic(filepath.Join(testCentral, globalConfigName), []byte("central_root: ~/.taskmgr\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, vars := range map[string]map[string]string{"default home": nil, "TASKMGR_HOME": {"TASKMGR_HOME": testCentral}} {
		_, info, err := resolveWith(ResolveOptions{WorkDir: testHome + "/dev/proj/sub"}, m, fakeEnv(vars), nil)
		if err != nil || info.StorePath != storeDirFor("proj") || info.ProjectPath != testHome+"/dev/proj" {
			t.Errorf("%s: resolve = %+v, %v; want the store of ~/dev/proj", name, info, err)
		}
	}
}

// movingFS finishes a rename of the store old to new when resolution waits for
// the central-root lock, as the process that holds the lock would.
type movingFS struct {
	*vfs.Mem
	finish func()
}

func (f movingFS) TryLock(path string) (func() error, bool, error) {
	f.finish()
	return f.Mem.TryLock(path)
}

func TestResolve_StoreBeingRenamed_WaitsInsteadOfTakingTheAncestor(t *testing.T) {
	m := vfs.NewMem()
	outer := registryEntry{Path: "/w", Store: "mono"}
	writeRegistry(t, m, testCentral, outer, registryEntry{Path: "/w/app", Store: "app"})
	makeStore(t, m, "/w", storeDirFor("mono"), "mon")
	makeStore(t, m, "/w/app", storeDirFor("app2"), "app")
	fs := movingFS{Mem: m, finish: func() {
		writeRegistry(t, m, testCentral, outer, registryEntry{Path: "/w/app", Store: "app2"})
	}}
	_, info, err := resolveWith(ResolveOptions{WorkDir: "/w/app"}, fs, fakeEnv(nil), nil)
	if err != nil || info.StorePath != storeDirFor("app2") {
		t.Errorf("resolve during a rename = %+v, %v; want the store under its new name", info, err)
	}
}

// The store that is being moved can be the only one that covers the directory,
// can be named, and can be on its way from the project to the central root.
func TestResolve_StoreBeingMoved_WaitsWhereNothingElseAnswers(t *testing.T) {
	for name, opts := range map[string]ResolveOptions{"directory": {WorkDir: "/w/app"}, "store name": {StoreName: "app"}} {
		m := vfs.NewMem()
		writeRegistry(t, m, testCentral, registryEntry{Path: "/w/app", Store: "app"})
		fs := movingFS{Mem: m, finish: func() { makeStore(t, m, "/w/app", storeDirFor("app"), "app") }}
		_, info, err := resolveWith(opts, fs, fakeEnv(nil), nil)
		if err != nil || info.StorePath != storeDirFor("app") {
			t.Errorf("resolve by %s during a move = %+v, %v; want the store", name, info, err)
		}
	}
}

// leavingFS moves the store dir away between the check that finds it and the
// read of its config.
type leavingFS struct {
	movingFS
	dir   string
	leave func()
	left  *bool
}

func (f leavingFS) ReadFile(name string) ([]byte, error) {
	if !*f.left && name == filepath.Join(f.dir, ConfigFileName) {
		*f.left = true
		f.leave()
	}
	return f.movingFS.ReadFile(name)
}

func TestResolve_StoreLeavesDuringTheOpen_ResolvesAgain(t *testing.T) {
	for name, dir := range map[string]string{"central": storeDirFor("app"), "local": "/w/app/.tasks"} {
		m := vfs.NewMem()
		moved := registryEntry{Path: "/w/app", Store: "app2"}
		writeRegistry(t, m, testCentral, registryEntry{Path: "/w/app", Store: "app"})
		makeStore(t, m, "/w/app", dir, "app")
		if err := m.MkdirAll(filepath.Join(testCentral, storesSubdir), 0o755); err != nil {
			t.Fatal(err)
		}
		fs := leavingFS{
			movingFS: movingFS{Mem: m, finish: func() { writeRegistry(t, m, testCentral, moved) }},
			dir:      dir,
			left:     new(bool),
			leave: func() {
				if err := m.MoveTree(dir, storeDirFor("app2")); err != nil {
					t.Fatal(err)
				}
			},
		}
		_, info, err := resolveWith(ResolveOptions{WorkDir: "/w/app"}, fs, fakeEnv(nil), nil)
		if err != nil || info.StorePath != storeDirFor("app2") {
			t.Errorf("%s: resolve = %+v, %v; want the store at its new place", name, info, err)
		}
	}
}

// The holder of the central-root lock can wait for a store whose hook runs this
// very command, so the wait has an end.
func TestResolve_CentralLockHeldThroughout_GivesUpWithoutAnAnswer(t *testing.T) {
	m := vfs.NewMem()
	writeRegistry(t, m, testCentral, registryEntry{Path: "/w", Store: "mono"}, registryEntry{Path: "/w/app", Store: "gone"})
	makeStore(t, m, "/w", storeDirFor("mono"), "mon")
	unlock, err := m.Lock(filepath.Join(testCentral, centralLockName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unlock() }()
	for name, opts := range map[string]ResolveOptions{"directory": {WorkDir: "/w/app"}, "store name": {StoreName: "gone"}} {
		if _, info, err := resolveWith(opts, m, fakeEnv(nil), nil); !errors.Is(err, errCentralStoresBusy) {
			t.Errorf("resolve by %s = %+v, %v; want errCentralStoresBusy", name, info, err)
		}
	}
}

// busyFS holds the central-root lock for a number of tries, then finishes the
// move that held it.
type busyFS struct {
	*vfs.Mem
	tries  *int
	finish func()
}

func (f busyFS) TryLock(path string) (func() error, bool, error) {
	if *f.tries--; *f.tries > 0 {
		return nil, false, nil
	}
	f.finish()
	return f.Mem.TryLock(path)
}

func TestResolve_StoreBeingMovedForAWhile_WaitsForIt(t *testing.T) {
	m := vfs.NewMem()
	writeRegistry(t, m, testCentral, registryEntry{Path: "/w/app", Store: "app"})
	tries := 4
	fs := busyFS{Mem: m, tries: &tries, finish: func() { makeStore(t, m, "/w/app", storeDirFor("app"), "app") }}
	_, info, err := resolveWith(ResolveOptions{StoreName: "app"}, fs, fakeEnv(nil), nil)
	if err != nil || info.StorePath != storeDirFor("app") {
		t.Errorf("resolve = %+v, %v; want the store once the move is done", info, err)
	}
}

// Versions up to v0.18 read ~ as the taskmgr home, so the stores of a user with
// such a central_root are there.
func TestResolve_StoresWhereAnEarlierVersionReadTheTilde_NamesBothPlaces(t *testing.T) {
	m := vfs.NewMem()
	old := testCentral + "/tasks"
	writeRegistry(t, m, old, registryEntry{Path: "/dev/proj", Store: "proj"})
	if err := m.WriteAtomic(filepath.Join(testCentral, globalConfigName), []byte("central_root: ~/tasks\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, resolveErr := resolveWith(ResolveOptions{WorkDir: "/dev/proj"}, m, fakeEnv(nil), nil)
	_, initErr := initCentralWith("/dev/other", "other", "", m, fakeEnv(nil), nil)
	if check, err := checkPublishWith(m, fakeEnv(nil)); err != nil || check != (PublishCheck{}) {
		t.Errorf("sync check where sync is not set up = %+v, %v; want nothing", check, err)
	}
	if err := m.MkdirAll(old+"/stores/.git", 0o755); err != nil {
		t.Fatal(err)
	}
	_, checkErr := checkPublishWith(m, fakeEnv(nil))
	for name, err := range map[string]error{"resolve": resolveErr, "init": initErr, "sync check": checkErr} {
		if err == nil || errors.Is(err, ErrNoStore) || !strings.Contains(err.Error(), old) || !strings.Contains(err.Error(), testHome+"/tasks") {
			t.Errorf("%s = %v, want an error that names both places", name, err)
		}
	}
	writeRegistry(t, m, testHome+"/tasks", registryEntry{Path: "/dev/proj", Store: "proj"})
	makeStore(t, m, "/dev/proj", testHome+"/tasks/stores/proj", "prj")
	if _, _, err := resolveWith(ResolveOptions{WorkDir: "/dev/proj"}, m, fakeEnv(nil), nil); err != nil {
		t.Errorf("resolve with the stores at the new place: %v", err)
	}
}

func TestResolve_DanglingEntryThatDoesNotDecide_TakesNoLock(t *testing.T) {
	m := vfs.NewMem()
	writeRegistry(t, m, testCentral, registryEntry{Path: "/w", Store: "gone"}, registryEntry{Path: "/w/app", Store: "app"})
	makeStore(t, m, "/w/app", storeDirFor("app"), "app")
	fs := movingFS{Mem: m, finish: func() { t.Error("resolution took the central-root lock") }}
	if _, _, err := resolveWith(ResolveOptions{WorkDir: "/w/app"}, fs, fakeEnv(nil), nil); err != nil {
		t.Fatal(err)
	}
}

func TestInitCentral_SecondInit_SaysTheProjectHasAStore(t *testing.T) {
	m := vfs.NewMem()
	mkProject(t, m, "/dev/proj")
	if _, err := initCentralWith("/dev/proj", "proj", "", m, fakeEnv(nil), nil); err != nil {
		t.Fatal(err)
	}
	_, err := initCentralWith("/dev/proj", "proj", "", m, fakeEnv(nil), nil)
	if err == nil || errors.Is(err, ErrStoreExists) || !strings.Contains(err.Error(), "already registered for \"/dev/proj\"") {
		t.Errorf("second init = %v, want the project named as registered, not its store name as taken", err)
	}
}

func TestResolve_NoStore(t *testing.T) {
	m := vfs.NewMem()
	_, _, err := resolveWith(ResolveOptions{WorkDir: "/elsewhere"}, m, fakeEnv(nil), nil)
	if !errors.Is(err, ErrNoStore) {
		t.Errorf("err = %v, want ErrNoStore", err)
	}
}

func TestResolve_OverrideName(t *testing.T) {
	m := vfs.NewMem()
	storeDir := filepath.Join(testCentral, storesSubdir, "proj")
	makeStore(t, m, "/proj", storeDir, "prj")
	writeRegistry(t, m, testCentral, registryEntry{Path: "/proj", Store: "proj"})

	_, info, err := resolveWith(ResolveOptions{StoreName: "proj", WorkDir: "/elsewhere"}, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("resolve by name: %v", err)
	}
	if info.Kind != ResolvedOverrideName || info.StorePath != storeDir {
		t.Errorf("kind=%v path=%q", info.Kind, info.StorePath)
	}

	_, _, err = resolveWith(ResolveOptions{StoreName: "nope"}, m, fakeEnv(nil), nil)
	if !errors.Is(err, ErrStoreNotRegistered) {
		t.Errorf("unknown name err = %v, want ErrStoreNotRegistered", err)
	}
}

func TestStores_Enumerate(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/p1", filepath.Join(testCentral, storesSubdir, "p1"), "p1")
	makeStore(t, m, "/p2", filepath.Join(testCentral, storesSubdir, "p2"), "p2")
	writeRegistry(t, m, testCentral,
		registryEntry{Path: "/p1", Store: "p1"},
		registryEntry{Path: "/p2", Store: "p2"},
	)
	got, err := storesWith(m, fakeEnv(nil))
	if err != nil {
		t.Fatalf("stores: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d entries, want 2", len(got))
	}
	if got[0].Store != "p1" || got[0].StorePath != filepath.Join(testCentral, storesSubdir, "p1") {
		t.Errorf("entry[0] = %+v", got[0])
	}
	for _, e := range got {
		if e.Health != StoreOK {
			t.Errorf("entry %q health = %v, want StoreOK", e.Store, e.Health)
		}
	}
}

// TestStores_Health checks that a listing classifies an entry the same way
// resolution does (CONFIG-SPEC §3). A listing that reports a dangling or broken
// entry as usable hands a client rows that fail the moment they are opened.
func TestStores_Health(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/ok", filepath.Join(testCentral, storesSubdir, "ok"), "ok")

	// Broken: the folder exists, but holds no config.yaml.
	brokenDir := filepath.Join(testCentral, storesSubdir, "broken")
	if err := m.MkdirAll(brokenDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", brokenDir, err)
	}

	// Dangling: registered, with no folder at all.
	writeRegistry(t, m, testCentral,
		registryEntry{Path: "/ok", Store: "ok"},
		registryEntry{Path: "/broken", Store: "broken"},
		registryEntry{Path: "/gone", Store: "gone"},
	)

	got, err := storesWith(m, fakeEnv(nil))
	if err != nil {
		t.Fatalf("stores: %v", err)
	}
	want := map[string]StoreHealth{"ok": StoreOK, "broken": StoreBroken, "gone": StoreDangling}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d", len(got), len(want))
	}
	for _, e := range got {
		if e.Health != want[e.Store] {
			t.Errorf("entry %q health = %v, want %v", e.Store, e.Health, want[e.Store])
		}
	}
}

// TestStoreHealth_String pins the agent-facing tokens: they are the CLI's
// `store list` JSON contract (CLI-SPEC §6), so a rename here is a breaking
// change for every client parsing it.
func TestStoreHealth_String(t *testing.T) {
	for _, tc := range []struct {
		h    StoreHealth
		want string
	}{
		{StoreOK, "ok"},
		{StoreDangling, "dangling"},
		{StoreBroken, "broken"},
		{StoreHealth(99), "unknown"},
	} {
		if got := tc.h.String(); got != tc.want {
			t.Errorf("StoreHealth(%d).String() = %q, want %q", tc.h, got, tc.want)
		}
	}
}

// TestStore_Name reports the registry name a store was opened under, and empty
// for a local store — the value the CLI renders as the issue JSON's "store".
func TestStore_Name(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/proj", filepath.Join(testCentral, storesSubdir, "proj"), "prj")
	writeRegistry(t, m, testCentral, registryEntry{Path: "/proj", Store: "proj"})

	for _, tc := range []struct {
		name string
		opts ResolveOptions
		want string
	}{
		{"by name", ResolveOptions{StoreName: "proj", WorkDir: "/elsewhere"}, "proj"},
		{"by project path", ResolveOptions{WorkDir: "/proj"}, "proj"},
	} {
		s, _, err := resolveWith(tc.opts, m, fakeEnv(nil), nil)
		if err != nil {
			t.Fatalf("%s: resolve: %v", tc.name, err)
		}
		if s.Name() != tc.want {
			t.Errorf("%s: Name() = %q, want %q", tc.name, s.Name(), tc.want)
		}
	}

	// A local store has no registry entry, so it has no name to report.
	makeStore(t, m, "/local", filepath.Join("/local", DataDirName), "loc")
	s, info, err := resolveWith(ResolveOptions{WorkDir: "/local"}, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("resolve local: %v", err)
	}
	if info.Kind != ResolvedLocal {
		t.Fatalf("kind = %v, want ResolvedLocal", info.Kind)
	}
	if s.Name() != "" {
		t.Errorf("local Name() = %q, want empty", s.Name())
	}
}

func mkProject(t *testing.T, m *vfs.Mem, dir string) {
	t.Helper()
	if err := m.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestInitCentral_NoSuchProject_RegistersNothing(t *testing.T) {
	m := vfs.NewMem()
	if _, err := initCentralWith("/dev/typo", "app", "", m, fakeEnv(nil), nil); err == nil {
		t.Error("a store was registered for a directory that does not exist")
	}
	mkProject(t, m, "/dev/app")
	if _, err := initCentralWith("/dev/app", "app", "", m, fakeEnv(nil), nil); err != nil {
		t.Errorf("init of the real project after the typo: %v", err)
	}
}

func TestInitCentral_RegistryWriteFails_RetryWorks(t *testing.T) {
	m := vfs.NewMem()
	mkProject(t, m, "/dev/app")
	boom := errors.New("disk full")
	m.FailOn("WriteAtomic", filepath.Join(testCentral, registryFileName), boom)
	if _, err := initCentralWith("/dev/app", "app", "", m, fakeEnv(nil), nil); !errors.Is(err, boom) {
		t.Fatalf("init = %v, want the write failure", err)
	}
	if _, err := initCentralWith("/dev/app", "app", "", m, fakeEnv(nil), nil); err != nil {
		t.Errorf("retry: %v", err)
	}
}

// The write of the registry can fail after it replaced the file. The entry must
// not stay without its store.
func TestInitCentral_RegistryWrittenButNotDurable_RetryWorks(t *testing.T) {
	m := vfs.NewMem()
	mkProject(t, m, "/dev/app")
	fs := &undurableWrites{Mem: m, left: 1}
	if _, err := initCentralWith("/dev/app", "app", "", fs, fakeEnv(nil), nil); err == nil {
		t.Fatal("init reported success")
	}
	if _, err := initCentralWith("/dev/app", "app", "", fs, fakeEnv(nil), nil); err != nil {
		t.Errorf("retry: %v", err)
	}
}

// undurableWrites writes the registry and reports a failure, left times.
type undurableWrites struct {
	*vfs.Mem
	left int
}

func (f *undurableWrites) WriteAtomic(name string, data []byte, perm iofs.FileMode) error {
	err := f.Mem.WriteAtomic(name, data, perm)
	if filepath.Base(name) == registryFileName && f.left > 0 {
		f.left--
		return errors.New("fsync failed")
	}
	return err
}

func TestInitCentral_CreatesAndRegisters(t *testing.T) {
	m := vfs.NewMem()
	mkProject(t, m, "/dev/myproj")
	mkProject(t, m, "/dev/other")
	mkProject(t, m, "/dev/x")
	s, err := initCentralWith("/dev/myproj", "myproj", "", m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("initCentral: %v", err)
	}
	wantDir := filepath.Join(testCentral, storesSubdir, "myproj")
	if s.Dir() != wantDir {
		t.Errorf("dir = %q, want %q", s.Dir(), wantDir)
	}
	if s.Prefix() != "myproj" { // derived from project base
		t.Errorf("prefix = %q, want myproj", s.Prefix())
	}
	// It is registered as it is created, so it reports its name straight away.
	if s.Name() != "myproj" {
		t.Errorf("name = %q, want myproj", s.Name())
	}
	// It must now resolve by name and by central fallback.
	_, info, err := resolveWith(ResolveOptions{WorkDir: "/dev/myproj"}, m, fakeEnv(nil), nil)
	if err != nil || info.Kind != ResolvedCentral {
		t.Fatalf("post-create resolve: kind=%v err=%v", info.Kind, err)
	}

	// Duplicate name or path is rejected.
	if _, err := initCentralWith("/dev/other", "myproj", "x", m, fakeEnv(nil), nil); !errors.Is(err, ErrStoreExists) {
		t.Errorf("duplicate name err = %v, want ErrStoreExists", err)
	}
	if _, err := initCentralWith("/dev/myproj", "myproj2", "x", m, fakeEnv(nil), nil); err == nil {
		t.Error("duplicate path should be rejected")
	}
	// Invalid store name.
	if _, err := initCentralWith("/dev/x", "bad/name", "x", m, fakeEnv(nil), nil); err == nil {
		t.Error("invalid store name should be rejected")
	}
}

func TestLoadGlobalConfig_DefaultsAndCustomRoot(t *testing.T) {
	m := vfs.NewMem()
	// missing → defaults, central root = home
	cfg, err := loadGlobalConfig(m, testHome)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got, err := centralRoot(cfg, fakeEnv(nil), testCentral); err != nil || got != testCentral {
		t.Errorf("default central root = %q, %v; want %q", got, err, testCentral)
	}
	// custom central_root with ~ expansion
	if err := m.MkdirAll(testHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.WriteAtomic(filepath.Join(testHome, globalConfigName), []byte("version: 1\ncentral_root: ~/stores-root\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadGlobalConfig(m, testHome)
	if err != nil {
		t.Fatalf("load custom: %v", err)
	}
	if got, err := centralRoot(cfg, fakeEnv(nil), testCentral); err != nil || got != testHome+"/stores-root" {
		t.Errorf("custom central root = %q, %v; want it under the user's home, not the taskmgr home", got, err)
	}
	if got, err := centralRoot(cfg, env.Fake{}, testCentral); err == nil {
		t.Errorf("central_root %q without a home directory = %q, want an error", cfg.CentralRoot, got)
	}
	if got, err := centralRoot(GlobalConfig{CentralRoot: "elsewhere"}, env.Fake{}, testCentral); err != nil || got != testCentral+"/elsewhere" {
		t.Errorf("relative central root = %q, %v; want it under the taskmgr home", got, err)
	}
	// corrupt → error (unterminated flow sequence is invalid YAML)
	if err := m.WriteAtomic(filepath.Join(testHome, globalConfigName), []byte("version: [1, 2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadGlobalConfig(m, testHome); err == nil {
		t.Error("corrupt config should error")
	}
}

func TestLoadRegistry_Validation(t *testing.T) {
	m := vfs.NewMem()
	// missing → empty, no error
	if entries, err := loadRegistry(m, testCentral, testHome); err != nil || entries != nil {
		t.Errorf("missing registry: entries=%v err=%v", entries, err)
	}
	// duplicate path
	writeRegistry(t, m, testCentral,
		registryEntry{Path: "/p", Store: "a"},
		registryEntry{Path: "/p", Store: "b"},
	)
	if _, err := loadRegistry(m, testCentral, testHome); err == nil {
		t.Error("duplicate path should error")
	}
	// duplicate store name
	writeRegistry(t, m, testCentral,
		registryEntry{Path: "/p1", Store: "a"},
		registryEntry{Path: "/p2", Store: "a"},
	)
	if _, err := loadRegistry(m, testCentral, testHome); err == nil {
		t.Error("duplicate store name should error")
	}
	// invalid store name
	writeRegistry(t, m, testCentral, registryEntry{Path: "/p", Store: "bad/name"})
	if _, err := loadRegistry(m, testCentral, testHome); err == nil {
		t.Error("invalid store name should error")
	}
	// missing field
	writeRegistry(t, m, testCentral, registryEntry{Path: "", Store: "a"})
	if _, err := loadRegistry(m, testCentral, testHome); err == nil {
		t.Error("missing path should error")
	}
}

// TestResolve_StoreInheritsTheResolutionEnvironment: the store a resolution
// returns must carry the environment seam that resolution used. It did not — the
// constructors replaced it with env.NewOS() — so a store resolved through an
// injected home still read the real ~/.taskmgr for the machine-wide packages a
// write inherits (HOOK-SPEC §3.5), and that inheritance was testable nowhere but
// a developer's own home directory.
func TestResolve_StoreInheritsTheResolutionEnvironment(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/proj", "/proj/.tasks", "prj")
	if err := m.MkdirAll(testCentral, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	// A machine-wide package that exists only in the injected home.
	raw := "version: 1\nuse:\n    - name: machine\n"
	if err := m.WriteAtomic(filepath.Join(testCentral, globalConfigName), []byte(raw), 0o644); err != nil {
		t.Fatalf("write global config: %v", err)
	}
	writeHomePackage(t, m, testCentral, "repo", "machine", []Hook{
		{ID: "gate", Event: "pre-create", Run: []string{"true"}},
	})

	s, _, err := resolveWith(ResolveOptions{WorkDir: "/proj"}, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	hs, err := s.hooks()
	if err != nil {
		t.Fatalf("hooks: %v", err)
	}
	got := hs.forEvent(eventPreCreate)
	if len(got) != 1 || got[0].id != "pkg:machine:gate" {
		t.Fatalf("pre-create hooks = %+v, want the one inherited from the injected home", got)
	}
}

func TestResolveLink_OpensTheNamedStoreFromAnywhere(t *testing.T) {
	m := vfs.NewMem()
	storeDir := filepath.Join(testCentral, storesSubdir, "Proj")
	makeStore(t, m, "/proj", storeDir, "prj")
	writeRegistry(t, m, testCentral, registryEntry{Path: "/proj", Store: "Proj"})

	// A launcher may lower-case the part after the scheme, as it would a host.
	for _, name := range []string{"Proj", "proj"} {
		s, info, err := resolveLinkWith(Link{Store: name, Kind: LinkIssue, ID: "prj-abc123"}, m, fakeEnv(nil), nil)
		if err != nil {
			t.Fatalf("resolve link to %q: %v", name, err)
		}
		if s.Name() != "Proj" || info.StorePath != storeDir {
			t.Errorf("link to %q opened %q at %q", name, s.Name(), info.StorePath)
		}
	}

	if _, _, err := resolveLinkWith(Link{Store: "nope", Kind: LinkIssue, ID: "prj-abc123"}, m, fakeEnv(nil), nil); !errors.Is(err, ErrStoreNotRegistered) {
		t.Errorf("unknown store err = %v, want ErrStoreNotRegistered", err)
	}
}

func TestResolveLink_RefusesACaseOnlyMatchOfTwoStores(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/a", filepath.Join(testCentral, storesSubdir, "Proj"), "pa")
	makeStore(t, m, "/b", filepath.Join(testCentral, storesSubdir, "PROJ"), "pb")
	writeRegistry(t, m, testCentral, registryEntry{Path: "/a", Store: "Proj"}, registryEntry{Path: "/b", Store: "PROJ"})

	if _, _, err := resolveLinkWith(Link{Store: "proj", Kind: LinkIssue, ID: "pa-abc123"}, m, fakeEnv(nil), nil); err == nil {
		t.Fatal("a name two stores match only by case resolved")
	}
	s, _, err := resolveLinkWith(Link{Store: "PROJ", Kind: LinkIssue, ID: "pb-abc123"}, m, fakeEnv(nil), nil)
	if err != nil || s.Name() != "PROJ" {
		t.Errorf("exact name: store %v, err %v; want PROJ", s, err)
	}
}

// A query link opens its store by name, like an issue link, and its Filter
// selects and orders there exactly what the same Filter written by hand does.
func TestResolveLink_QueryLinkListsWhatItsFilterSelects(t *testing.T) {
	m := vfs.NewMem()
	makeStore(t, m, "/proj", filepath.Join(testCentral, storesSubdir, "proj"), "prj")
	writeRegistry(t, m, testCentral, registryEntry{Path: "/proj", Store: "proj"})
	l, err := ParseLink("taskmgr://proj/query?q=type+%3D%3D+%22bug%22&all=true&sort=id&reverse=true&limit=2")
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := resolveLinkWith(l, m, fakeEnv(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	var bugs []string
	for i := range 3 {
		bugs = append(bugs, mustCreate(t, s, CreateInput{Title: fmt.Sprint("bug ", i), Type: TypeBug}).ID)
	}
	mustCreate(t, s, CreateInput{Title: "a task"})
	if _, err := s.Close(bugs[0], "fixed"); err != nil {
		t.Fatal(err)
	}

	f, err := l.Filter()
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.List(f)
	if err != nil {
		t.Fatal(err)
	}
	want, err := s.List(Filter{Expr: `type == "bug"`, IncludeClosed: true, Sort: SortID, Reverse: true, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || issueIDs(got) != issueIDs(want) {
		t.Errorf("the link listed %s, the hand-built filter %s", issueIDs(got), issueIDs(want))
	}
}

func issueIDs(issues []*Issue) string {
	out := make([]string, len(issues))
	for i, iss := range issues {
		out[i] = iss.ID
	}
	return strings.Join(out, " ")
}
