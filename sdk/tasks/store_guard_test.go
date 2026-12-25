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

// store_guard_test.go — L2 for what the store refuses instead of writing or
// answering wrongly: a file that holds another issue, a prefix and a timestamp
// no read would accept, and a closed/ that cannot be read.

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/hk9890/task-manager/sdk/tasks/internal/env"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

// A file copied to a new name still holds the id of the original, and a write
// takes its path from that id.
func TestStore_CopiedFile_NoWriteReachesTheOriginal(t *testing.T) {
	s, m := newMemStore(t)
	orig := mustCreate(t, s, CreateInput{Title: "original", Description: "the only text"})
	before, err := m.ReadFile(s.filePath(orig.ID))
	if err != nil {
		t.Fatal(err)
	}
	const copied = "agt-copy01"
	if err := m.WriteAtomic(s.filePath(copied), []byte(strings.ReplaceAll(string(before), "the only text", "new text")), 0o644); err != nil {
		t.Fatal(err)
	}
	title := "changed"
	for name, write := range map[string]func() error{
		"update":  func() error { _, err := s.Update(copied, UpdateInput{Title: &title}); return err },
		"close":   func() error { _, err := s.Close(copied, ""); return err },
		"add dep": func() error { return s.AddDep(copied, orig.ID) },
	} {
		if err := write(); err == nil || !strings.Contains(err.Error(), copied) || !strings.Contains(err.Error(), orig.ID) {
			t.Errorf("%s on the copy = %v, want an error that names the file and the id it holds", name, err)
		}
	}
	if after, err := m.ReadFile(s.filePath(orig.ID)); err != nil || string(after) != string(before) {
		t.Errorf("the original changed: %v\n%s", err, after)
	}

	// A scan keys issues by the id in the file, so it would answer for the
	// original from the copy.
	_, detailErr := s.Detail(orig.ID)
	_, readyErr := s.Ready()
	_, listErr := s.List(Filter{})
	for name, err := range map[string]error{"Detail": detailErr, "Ready": readyErr, "List": listErr} {
		if err == nil || !strings.Contains(err.Error(), copied) {
			t.Errorf("%s beside a copied file = %v, want an error that names the copy", name, err)
		}
	}
	if err := m.Remove(s.filePath(copied)); err != nil {
		t.Fatal(err)
	}
	if d, err := s.Detail(orig.ID); err != nil || d.Description != "the only text" {
		t.Errorf("Detail without the copy = %+v, %v", d, err)
	}
}

// Versions before the bound on the prefix made stores with a longer one.
func TestStore_LongPrefixOfAnOlderVersion_StaysWritable(t *testing.T) {
	_, m := newMemStore(t)
	prefix := strings.Repeat("a", maxPrefixLen+8)
	if err := m.WriteAtomic("/.tasks/config.yaml", []byte("prefix: "+prefix+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := openData("/", "/.tasks", m, env.NewOS(), nil)
	if err != nil {
		t.Fatal(err)
	}
	mustCreate(t, s, CreateInput{Title: "x"})
}

func TestStore_InvalidConfiguredPrefix_AllocatesNoID(t *testing.T) {
	for _, prefix := range []string{"my-app", "../../x/planted", "Up", strings.Repeat("a", maxIDLen-idTokenLen)} {
		_, m := newMemStore(t)
		if err := m.WriteAtomic("/.tasks/config.yaml", []byte("prefix: "+prefix+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		s, err := openData("/", "/.tasks", m, env.NewOS(), nil)
		if err != nil {
			t.Fatalf("a store with prefix %q does not open for reading: %v", prefix, err)
		}
		_, createErr := s.Create(CreateInput{Title: "x"})
		_, importErr := s.Import(ImportInput{Title: "x"})
		for name, err := range map[string]error{"Create": createErr, "Import": importErr} {
			if err == nil || !strings.Contains(err.Error(), "invalid prefix") {
				t.Errorf("%s with prefix %q = %v, want the prefix refused", name, prefix, err)
			}
		}
		if all, err := s.List(Filter{IncludeClosed: true}); err != nil || len(all) != 0 {
			t.Errorf("prefix %q: the store holds %d issues (%v), want none", prefix, len(all), err)
		}
	}
}

func TestImport_TimestampPastYear9999InUTC_IsRefused(t *testing.T) {
	// A valid RFC 3339 time whose offset carries it into the year 10000.
	late := time.Date(9999, 12, 31, 23, 0, 0, 0, time.FixedZone("", -2*60*60))
	for field, in := range map[string]ImportInput{
		"created": {Title: "x", Created: late},
		"updated": {Title: "x", Updated: late},
		"closed":  {Title: "x", Status: StatusClosed, Closed: late},
		"comment": {Title: "x", Comments: []ImportComment{{Body: "hi", Created: late}}},
	} {
		s, _ := newMemStore(t)
		var ve *ValidationError
		if _, err := s.Import(in); !errors.As(err, &ve) {
			t.Errorf("%s in the year 10000 = %v, want a validation error", field, err)
		}
		if _, err := s.List(Filter{IncludeClosed: true}); err != nil {
			t.Errorf("%s: the store does not read after the refusal: %v", field, err)
		}
	}
}

// unreadableClosed is a closed/ that the process may not search.
type unreadableClosed struct{ *vfs.Mem }

func (f unreadableClosed) Stat(name string) (fs.FileInfo, error) {
	if strings.Contains(name, "/"+closedDirName+"/") {
		return nil, fs.ErrPermission
	}
	return f.Mem.Stat(name)
}

func TestStore_UnreadableClosedPartition_IsAnErrorNotAnOpenBlocker(t *testing.T) {
	s, m := newMemStore(t)
	blocker := mustCreate(t, s, CreateInput{Title: "blocker"})
	work := mustCreate(t, s, CreateInput{Title: "work", BlockedBy: []string{blocker.ID}})
	if _, err := s.Close(blocker.ID, ""); err != nil {
		t.Fatal(err)
	}
	s.fs = unreadableClosed{m}
	_, readyErr := s.Ready()
	_, blockedErr := s.Blocked()
	_, listErr := s.List(Filter{Expr: "ready"})
	depErr := s.AddDep(mustCreate(t, s, CreateInput{Title: "other"}).ID, blocker.ID)
	for name, err := range map[string]error{"Ready": readyErr, "Blocked": blockedErr, "List ready": listErr, "AddDep": depErr} {
		if !errors.Is(err, fs.ErrPermission) {
			t.Errorf("%s = %v, want the permission error (work %s has one closed blocker)", name, err, work.ID)
		}
	}
}

// dirMoved is a store directory that another process moved during the wait.
type dirMoved struct{ *vfs.Mem }

func (dirMoved) LockDir(string, string) (func() error, error) { return nil, vfs.ErrDirMoved }

func TestStore_MovedDuringTheWaitForTheLock_ErrStoreMoved(t *testing.T) {
	s, m := newMemStore(t)
	s.fs = dirMoved{m}
	if _, err := s.Create(CreateInput{Title: "x"}); !errors.Is(err, ErrStoreMoved) {
		t.Errorf("Create = %v, want ErrStoreMoved", err)
	}
}

// Two issues that block each other are a fault of those two: work that waits
// for one of them can still be filed.
func TestCreate_BlockedByAnIssueOnAStoredCycle_IsAllowed(t *testing.T) {
	s, _ := newMemStore(t)
	a := mustCreate(t, s, CreateInput{Title: "a"})
	b := mustCreate(t, s, CreateInput{Title: "b", BlockedBy: []string{a.ID}})
	if _, err := s.Close(b.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.AddDep(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reopen(b.ID); err != nil {
		t.Fatal(err)
	}
	x := mustCreate(t, s, CreateInput{Title: "x", BlockedBy: []string{a.ID}})
	if err := s.AddDep(b.ID, x.ID); err == nil {
		t.Error("an edge that closes a new cycle was accepted")
	}
}
