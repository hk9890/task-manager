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

// store_moved_test.go — L2 for a store directory that leaves its path under an
// open handle: every read and write says ErrStoreMoved, and none answers as if
// only a file were missing.

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks/internal/exec"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

func TestStoreMoved_EveryReadAndWrite_ErrStoreMoved(t *testing.T) {
	s, m := newMemStore(t)
	a := mustCreate(t, s, CreateInput{Title: "a"})
	b := mustCreate(t, s, CreateInput{Title: "b", Description: strings.Repeat("x\n", MaxInlineBody)})
	comment, err := s.AddComment(a.ID, Actor{Name: "n"}, "hi")
	if err != nil {
		t.Fatal(err)
	}
	overflowed, err := s.getUnresolved(b.ID)
	if err != nil || !overflowed.bodyExternal {
		t.Fatalf("getUnresolved = %+v, %v, want an overflowed body", overflowed, err)
	}
	if err := m.MoveTree(s.dir, "/elsewhere"); err != nil {
		t.Fatal(err)
	}

	title := "changed"
	calls := map[string]func() error{
		"Get":         func() error { _, err := s.Get(a.ID); return err },
		"Get no ID":   func() error { _, err := s.Get("../x"); return err },
		"Comments":    func() error { _, err := s.Comments(a.ID); return err },
		"Detail":      func() error { _, err := s.Detail(a.ID); return err },
		"Details":     func() error { _, err := s.Details(a.ID, b.ID); return err },
		"All":         func() error { _, err := s.All(); return err },
		"Graph":       func() error { _, err := s.Graph(); return err },
		"Ready":       func() error { _, err := s.Ready(); return err },
		"Blocked":     func() error { _, err := s.Blocked(); return err },
		"List":        func() error { _, err := s.List(Filter{IncludeClosed: true}); return err },
		"ListPage":    func() error { _, err := s.ListPage(Filter{}); return err },
		"Labels":      func() error { _, err := s.Labels(); return err },
		"Packages":    func() error { _, err := s.Packages(); return err },
		"HookChain":   func() error { _, err := s.HookChain(); return err },
		"GuideTopics": func() error { _, err := s.GuideTopics(); return err },
		"ResolveBody": func() error { return s.ResolveBody(overflowed) },
		"Create":      func() error { _, err := s.Create(CreateInput{Title: "c"}); return err },
		"CreateBatch": func() error {
			_, err := s.CreateBatch([]BatchEntry{{CreateInput: CreateInput{Title: "c"}}})
			return err
		},
		"Import":        func() error { _, err := s.Import(ImportInput{Title: "c"}); return err },
		"Update":        func() error { _, err := s.Update(a.ID, UpdateInput{Title: &title}); return err },
		"Close":         func() error { _, err := s.Close(a.ID, ""); return err },
		"Reopen":        func() error { _, err := s.Reopen(a.ID); return err },
		"AddDep":        func() error { return s.AddDep(a.ID, b.ID) },
		"RemoveDep":     func() error { return s.RemoveDep(a.ID, b.ID) },
		"AddRelated":    func() error { return s.AddRelated(a.ID, b.ID) },
		"RemoveRelated": func() error { return s.RemoveRelated(a.ID, b.ID) },
		"AddComment":    func() error { _, err := s.AddComment(a.ID, Actor{}, "x"); return err },
		"EditComment":   func() error { _, err := s.EditComment(a.ID, comment.ID, Actor{}, "x"); return err },
		"DeleteComment": func() error { return s.DeleteComment(a.ID, comment.ID, Actor{}) },
		"UpdateConfig":  func() error { return s.UpdateConfig(func(*Config) error { return nil }) },
		"SetConfig":     func() error { return s.SetConfig(s.Config()) },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrStoreMoved) || errors.Is(err, ErrNotFound) {
			t.Errorf("%s = %v, want ErrStoreMoved and not ErrNotFound", name, err)
		}
	}

	if err := m.MoveTree("/elsewhere", s.dir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(a.ID); err != nil {
		t.Errorf("Get after the directory came back = %v", err)
	}
	if _, err := s.Get("agt-000000"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get of an unknown ID in a store that is there = %v, want ErrNotFound", err)
	}
}

// goneAfterList removes target once ReadDir has listed the store directory.
type goneAfterList struct {
	*vfs.Mem
	dir, target string
}

func (f goneAfterList) ReadDir(dir string) ([]fs.DirEntry, error) {
	entries, err := f.Mem.ReadDir(dir)
	if err == nil && dir == f.dir {
		err = f.RemoveAll(f.target)
	}
	return entries, err
}

func TestStoreMoved_DuringAScan_ErrStoreMovedNotAShortAnswer(t *testing.T) {
	for name, read := range map[string]func(*Store) (int, error){
		"All":   func(s *Store) (int, error) { out, err := s.All(); return len(out), err },
		"Graph": func(s *Store) (int, error) { out, err := s.Graph(); return len(out), err },
		"List":  func(s *Store) (int, error) { out, err := s.List(Filter{IncludeClosed: true}); return len(out), err },
	} {
		s, m := newMemStore(t)
		kept := mustCreate(t, s, CreateInput{Title: "kept"})
		lost := mustCreate(t, s, CreateInput{Title: "lost"})

		s.fs = goneAfterList{m, s.dir, s.filePath(lost.ID)}
		if n, err := read(s); err != nil || n != 1 {
			t.Errorf("%s with one file gone after ReadDir = %d issues, %v, want %s alone", name, n, err, kept.ID)
		}
		s.fs = goneAfterList{m, s.dir, s.dir}
		if n, err := read(s); !errors.Is(err, ErrStoreMoved) || n != 0 {
			t.Errorf("%s with the store gone after ReadDir = %d issues, %v, want ErrStoreMoved", name, n, err)
		}
	}
}

// goneAtWrite removes the store directory at the first file write.
type goneAtWrite struct {
	*vfs.Mem
	dir string
}

func (f goneAtWrite) WriteAtomic(name string, data []byte, perm fs.FileMode) error {
	if err := f.RemoveAll(f.dir); err != nil {
		return err
	}
	return f.Mem.WriteAtomic(name, data, perm)
}

func TestStoreMoved_WhileAWriteHoldsTheLock_ErrStoreMoved(t *testing.T) {
	s, m := newMemStore(t)
	s.fs = goneAtWrite{m, s.dir}
	if _, err := s.Create(CreateInput{Title: "x"}); !errors.Is(err, ErrStoreMoved) {
		t.Errorf("Create = %v, want ErrStoreMoved", err)
	}
}

// storeMovedByHook returns a store with one issue whose hook for event moves
// the store directory away and then answers with result.
func storeMovedByHook(t *testing.T, event string, result exec.Result) (*Store, *vfs.Mem, *Issue) {
	t.Helper()
	var s *Store
	var m *vfs.Mem
	runner := &exec.Fake{Func: func(exec.Spec) exec.Result {
		if err := m.MoveTree(s.dir, "/elsewhere"); err != nil {
			t.Error(err)
		}
		return result
	}}
	s, m = newMemStore(t, withRunner(runner))
	iss := mustCreate(t, s, CreateInput{Title: "x"})
	storePackage(t, s, "p", []Hook{{Event: event, Run: []string{"slow"}}})
	return s, m, iss
}

// A pre-hook can run for seconds, and a close creates closed/ after it.
func TestStoreMoved_WhileAPreHookRuns_WritesNothingAtTheOldPath(t *testing.T) {
	s, m, iss := storeMovedByHook(t, "pre-close", exec.Allow(""))
	if _, err := s.Close(iss.ID, ""); !errors.Is(err, ErrStoreMoved) {
		t.Errorf("Close = %v, want ErrStoreMoved", err)
	}
	if _, err := m.Stat(s.dir); !vfs.IsNotExist(err) {
		t.Errorf("Stat of the old path = %v, want nothing there", err)
	}
}

func TestStoreMoved_WhileAPreHookDenies_KeepsTheDenial(t *testing.T) {
	s, _, iss := storeMovedByHook(t, "pre-close", exec.Deny(1, "policy says no"))
	var denied *HookDeniedError
	if _, err := s.Close(iss.ID, ""); !errors.As(err, &denied) || denied.Reason != "policy says no" {
		t.Errorf("Close = %v, want the denial with its reason", err)
	}
}

func TestCreateBatch_StoreMoved_BlamesNoEntry(t *testing.T) {
	s, _, _ := storeMovedByHook(t, "pre-create", exec.Allow(""))
	_, err := s.CreateBatch([]BatchEntry{{Ref: "a", CreateInput: CreateInput{Title: "a"}}})
	var entry *BatchEntryError
	if !errors.Is(err, ErrStoreMoved) || errors.As(err, &entry) {
		t.Errorf("CreateBatch = %v, want ErrStoreMoved without an entry", err)
	}
}

// The first write of a handle loads the hook packages before it takes the lock.
func TestStoreMoved_WithAPackageInsideTheStore_IsNotAMissingPackage(t *testing.T) {
	s, m := newMemStore(t)
	pkg := filepath.Join(s.dir, "packages", "probe")
	if err := m.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.WriteAtomic(filepath.Join(pkg, PackageManifestName), []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateConfig(func(c *Config) error {
		c.Use = []PackageRef{{Path: "packages/probe"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.MoveTree(s.dir, "/elsewhere"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(CreateInput{Title: "x"}); !errors.Is(err, ErrStoreMoved) {
		t.Errorf("Create = %v, want ErrStoreMoved", err)
	}
	if err := m.MoveTree("/elsewhere", s.dir); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, s, CreateInput{Title: "x"})
}

// statsUnderLock counts each Stat of the store directory made with the lock held.
type statsUnderLock struct {
	*vfs.Mem
	dir    string
	locked bool
	n      int
}

func (f *statsUnderLock) LockDir(dir, name string) (func() error, error) {
	unlock, err := f.Mem.LockDir(dir, name)
	f.locked = err == nil
	return func() error { f.locked = false; return unlock() }, err
}

func (f *statsUnderLock) Stat(name string) (fs.FileInfo, error) {
	if f.locked && name == f.dir {
		f.n++
	}
	return f.Mem.Stat(name)
}

func TestWrite_Refused_ChecksTheStoreDirectoryOutsideTheLock(t *testing.T) {
	s, m := newMemStore(t)
	title := "changed"
	counted := &statsUnderLock{Mem: m, dir: s.dir}
	s.fs = counted
	if _, err := s.Update("agt-000000", UpdateInput{Title: &title}); !errors.Is(err, ErrNotFound) {
		t.Errorf("Update = %v, want ErrNotFound", err)
	}
	if counted.n != 0 {
		t.Errorf("%d checks of the store directory under the lock, want none", counted.n)
	}
}
