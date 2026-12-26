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
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hk9890/task-manager/sdk/tasks/internal/exec"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

var (
	tCreated = time.Date(2025, 1, 2, 10, 0, 0, 0, time.UTC)
	tUpdated = time.Date(2025, 3, 1, 9, 0, 0, 0, time.UTC)
	tClosed  = time.Date(2025, 3, 1, 9, 0, 0, 0, time.UTC)
	tComment = time.Date(2025, 2, 1, 12, 0, 0, 0, time.UTC)
)

func TestImport_OpenPreservesTimestamps(t *testing.T) {
	s, _ := newMemStore(t)
	iss, err := unwrap(s.Import(ImportInput{
		Title: "an imported task", Type: TypeBug, Priority: ptr(1),
		Status: StatusOpen, Created: tCreated, Updated: tUpdated,
		Labels: []string{"ext:ext-1"},
	}))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	got, err := s.Get(iss.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !got.Created.Equal(tCreated) || !got.Updated.Equal(tUpdated) {
		t.Errorf("timestamps not preserved: created=%v updated=%v", got.Created, got.Updated)
	}
	if got.Status != StatusOpen || got.Type != TypeBug || got.Priority != 1 {
		t.Errorf("fields wrong: %+v", got)
	}
	if inClosed, _ := s.isInClosed(iss.ID); inClosed {
		t.Errorf("open issue must not be in closed/")
	}
}

func TestImport_ClosedLandsInClosedPartition(t *testing.T) {
	s, _ := newMemStore(t)
	iss, err := unwrap(s.Import(ImportInput{
		Title: "old closed task", Status: StatusClosed,
		Created: tCreated, Updated: tUpdated, Closed: tClosed, CloseReason: "fixed",
	}))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	inClosed, err := s.isInClosed(iss.ID)
	if err != nil || !inClosed {
		t.Fatalf("closed issue must live in closed/ (inClosed=%v err=%v)", inClosed, err)
	}
	got, _ := s.Get(iss.ID)
	if !got.Closed.Equal(tClosed) {
		t.Errorf("closed timestamp not preserved: %v", got.Closed)
	}
	if !got.Updated.Equal(tUpdated) {
		t.Errorf("updated timestamp should be preserved (not now()): %v", got.Updated)
	}
	if got.CloseReason != "fixed" {
		t.Errorf("close reason = %q", got.CloseReason)
	}
}

func TestImport_ClosedDefaultsClosedTimestamp(t *testing.T) {
	s, _ := newMemStore(t)
	// No Closed provided → defaults to Updated so the closed invariant holds.
	iss, err := unwrap(s.Import(ImportInput{
		Title: "closed no ts", Status: StatusClosed, Created: tCreated, Updated: tUpdated,
	}))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	got, _ := s.Get(iss.ID)
	if got.Closed.IsZero() || !got.Closed.Equal(tUpdated) {
		t.Errorf("expected closed defaulted to updated, got %v", got.Closed)
	}
}

func TestImport_Comments(t *testing.T) {
	s, _ := newMemStore(t)
	iss, err := unwrap(s.Import(ImportInput{
		Title: "with comments", Status: StatusOpen, Created: tCreated,
		Comments: []ImportComment{
			{Author: "alice", Created: tComment, Body: "first note"},
			{Author: "bob", Body: "second note"}, // Created zero → defaults to issue Created
		},
	}))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	cs, err := s.Comments(iss.ID)
	if err != nil {
		t.Fatalf("Comments: %v", err)
	}
	if len(cs) != 2 {
		t.Fatalf("want 2 comments, got %d", len(cs))
	}
	if cs[0].Author != "alice" || cs[0].Body != "first note" || !cs[0].Created.Equal(tComment) {
		t.Errorf("comment 0 wrong: %+v", cs[0])
	}
	if cs[1].Author != "bob" || !cs[1].Created.Equal(tCreated) {
		t.Errorf("comment 1 should default created to issue created: %+v", cs[1])
	}
}

func TestImport_EdgesResolveInDependencyOrder(t *testing.T) {
	s, _ := newMemStore(t)
	parent, err := unwrap(s.Import(ImportInput{ID: "agt-epic1", Title: "epic", Type: TypeEpic, Status: StatusOpen}))
	if err != nil {
		t.Fatalf("import parent: %v", err)
	}
	blocker, err := unwrap(s.Import(ImportInput{Title: "blocker", Status: StatusOpen}))
	if err != nil {
		t.Fatalf("import blocker: %v", err)
	}
	child, err := unwrap(s.Import(ImportInput{
		Title: "child", Status: StatusInProgress,
		Parent: parent.ID, BlockedBy: []string{blocker.ID}, Related: []string{blocker.ID},
	}))
	if err != nil {
		t.Fatalf("import child: %v", err)
	}
	got, _ := s.Get(child.ID)
	if got.Parent != parent.ID || len(got.BlockedBy) != 1 || len(got.Related) != 1 {
		t.Errorf("edges not set: %+v", got)
	}
}

func TestImport_MissingRefRejected(t *testing.T) {
	s, _ := newMemStore(t)
	_, err := s.Import(ImportInput{Title: "child", Status: StatusOpen, Parent: "agt-nope"})
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Field != "parent" {
		t.Errorf("want parent ValidationError, got %v", err)
	}
}

func TestImport_CallerSuppliedID(t *testing.T) {
	s, _ := newMemStore(t)
	iss, err := unwrap(s.Import(ImportInput{ID: "agt-keepme", Title: "x", Status: StatusOpen}))
	if err != nil || iss.ID != "agt-keepme" {
		t.Fatalf("want id agt-keepme, got %q err=%v", iss.ID, err)
	}
	// Re-importing the same ID must be rejected.
	_, err = s.Import(ImportInput{ID: "agt-keepme", Title: "dup", Status: StatusOpen})
	if !errors.Is(err, ErrAlreadyExists) {
		t.Errorf("want ErrAlreadyExists, got %v", err)
	}
}

func TestImport_ControlCharCommentRejectedAtomically(t *testing.T) {
	s, _ := newMemStore(t)
	before, _ := s.All()
	_, err := s.Import(ImportInput{
		Title: "x", Status: StatusOpen,
		Comments: []ImportComment{{Author: "a", Body: "bad \x1b[31m esc"}},
	})
	if err == nil {
		t.Fatal("expected control-char comment to be rejected")
	}
	// Atomic: a rejected comment must leave NO issue behind.
	after, _ := s.All()
	if len(after) != len(before) {
		t.Errorf("import should not have written an issue: before=%d after=%d", len(before), len(after))
	}
}

func TestImport_RejectsUnknownStatus(t *testing.T) {
	s, _ := newMemStore(t)
	// An unrecognized status is rejected; the model stays strict.
	_, err := s.Import(ImportInput{Title: "x", Status: Status("wontfix"), Created: tCreated})
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Field != "status" {
		t.Errorf("want status ValidationError, got %v", err)
	}
}

var errDiskFull = errors.New("simulated disk full")

func assertFiles(t *testing.T, s *Store, want map[string]string) {
	t.Helper()
	got := filesUnder(t, s.fs, s.dir)
	for path := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("%s was left behind", path)
		}
	}
	for path, data := range want {
		if got[path] != data {
			t.Errorf("%s was changed or removed", path)
		}
	}
}

func filesUnder(t *testing.T, fs vfs.FS, dir string) map[string]string {
	t.Helper()
	entries, err := fs.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if e.IsDir() {
			maps.Copy(files, filesUnder(t, fs, path))
			continue
		}
		data, err := fs.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files[path] = string(data)
	}
	return files
}

func importWithComments(id string) ImportInput {
	return ImportInput{
		ID: id, Title: "imported", Created: tCreated,
		Comments: []ImportComment{{Author: "a", Body: "first"}, {Author: "b", Body: "second"}},
	}
}

func TestImport_FailedWrite_LeavesTheStoreUnchangedAndCanBeRetried(t *testing.T) {
	const id = "agt-import"
	open := importWithComments(id)
	closed := importWithComments(id)
	closed.Status = StatusClosed
	overflowed := importWithComments(id)
	overflowed.Description = strings.Repeat("x", MaxInlineBody+1)
	overflowedClosed := overflowed
	overflowedClosed.Status = StatusClosed

	for _, tc := range []struct {
		name       string
		in         ImportInput
		failOp     string
		failedPath func(*Store) string
	}{
		{"comment log of an open issue", open, "Append", func(s *Store) string { return s.commentsPath(id) }},
		{"comment log of a closed issue", closed, "Append", func(s *Store) string { return s.commentsPath(id) }},
		{"comment log of an overflowed issue", overflowed, "Append", func(s *Store) string { return s.commentsPath(id) }},
		{"comment log of an overflowed closed issue", overflowedClosed, "Append", func(s *Store) string { return s.commentsPath(id) }},
		{"issue file after its content sidecar", overflowed, "WriteAtomic", func(s *Store) string { return s.filePath(id) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, m := newMemStore(t)
			mustCreate(t, s, CreateInput{Title: "bystander"})
			before := filesUnder(t, m, s.dir)
			m.FailOn(tc.failOp, tc.failedPath(s), errDiskFull)

			if _, err := s.Import(tc.in); !errors.Is(err, errDiskFull) {
				t.Fatalf("want the disk error, got %v", err)
			}
			assertFiles(t, s, before)

			if _, err := s.Import(tc.in); err != nil {
				t.Fatalf("retry: %v", err)
			}
			got, err := s.Get(id)
			if err != nil {
				t.Fatal(err)
			}
			if got.Description != tc.in.Description || got.Status.IsClosed() != tc.in.Status.IsClosed() {
				t.Errorf("the retry landed status %s with a body of %d bytes", got.Status, len(got.Description))
			}
			if cs, err := s.Comments(id); err != nil || len(cs) != 2 {
				t.Errorf("the retry landed %d comments (err %v), want 2", len(cs), err)
			}
		})
	}
}

// A file at a path the import would use, left by an earlier crash or a hand edit,
// is not the import's to remove.
func TestImport_FailedWrite_KeepsTheFilesThatExistedBefore(t *testing.T) {
	const id = "agt-import"
	for _, tc := range []struct {
		failOp     string
		failedPath func(*Store) string
	}{
		{"Append", func(s *Store) string { return s.commentsPath(id) }},
		{"WriteAtomic", func(s *Store) string { return s.filePath(id) }},
	} {
		t.Run(tc.failOp, func(t *testing.T) {
			s, m := newMemStore(t)
			if err := appendCommentDocs(m, s.commentsPath(id), Comment{ID: "aaaaaaaa", Created: tComment, Body: "earlier"}); err != nil {
				t.Fatal(err)
			}
			if err := m.MkdirAll(s.contentDir(), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := m.WriteAtomic(s.contentPath(id), []byte("orphan"), 0o644); err != nil {
				t.Fatal(err)
			}
			before := filesUnder(t, m, s.dir)
			m.FailOn(tc.failOp, tc.failedPath(s), errDiskFull)

			if _, err := s.Import(importWithComments(id)); !errors.Is(err, errDiskFull) {
				t.Fatalf("want the disk error, got %v", err)
			}
			assertFiles(t, s, before)
		})
	}
}

func TestImport_WithoutComments_WritesNoCommentSidecar(t *testing.T) {
	s, m := newMemStore(t)
	iss, err := unwrap(s.Import(ImportInput{Title: "quiet"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := filesUnder(t, m, s.dir)[s.commentsPath(iss.ID)]; ok {
		t.Error("an import without comments wrote a comment sidecar")
	}
}

// appendFS counts the appends, and returns err from each one after it landed,
// as a failed fsync of the parent directory does.
type appendFS struct {
	*vfs.Mem
	appends int
	err     error
}

func (f *appendFS) Append(name string, data []byte, perm os.FileMode) error {
	f.appends++
	return errors.Join(f.Mem.Append(name, data, perm), f.err)
}

func TestImport_AppendFailsAfterItLanded_RemovesTheCommentSidecar(t *testing.T) {
	s, m := newMemStore(t)
	before := filesUnder(t, m, s.dir)
	s.fs = &appendFS{Mem: m, err: errDiskFull}

	if _, err := s.Import(importWithComments("")); !errors.Is(err, errDiskFull) {
		t.Fatalf("want the disk error, got %v", err)
	}
	assertFiles(t, s, before)
}

// One append is all or nothing. With one for each comment, a later failure would
// leave the earlier comments in a sidecar that existed before the import.
func TestImport_CommentLog_IsOneAppend(t *testing.T) {
	s, m := newMemStore(t)
	fs := &appendFS{Mem: m}
	s.fs = fs
	if _, err := s.Import(importWithComments("")); err != nil {
		t.Fatal(err)
	}
	if fs.appends != 1 {
		t.Errorf("the comment log took %d appends, want 1", fs.appends)
	}
}

func TestImport_FailedUndo_NamesTheIssueLeftBehind(t *testing.T) {
	const id = "agt-import"
	s, m := newMemStore(t)
	readOnly := errors.New("simulated read-only directory")
	m.FailOn("Append", s.commentsPath(id), errDiskFull)
	m.FailOn("Remove", s.filePath(id), readOnly)

	_, err := s.Import(importWithComments(id))
	if !errors.Is(err, errDiskFull) || !errors.Is(err, readOnly) || !strings.Contains(err.Error(), id) {
		t.Errorf("want both errors and the ID, got %v", err)
	}
}

func TestImport_FailedWrite_LogsNoWriteAndRunsNoPostHook(t *testing.T) {
	const id = "agt-import"
	postRuns := 0
	fake := &exec.Fake{Func: func(exec.Spec) exec.Result {
		postRuns++
		return exec.Allow("")
	}}
	s, _ := hookTestStore(t, fake, []Hook{{ID: "notify", Event: "post-create", Run: []string{"n"}}})
	var buf bytes.Buffer
	s.logger = slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s.fs.(*vfs.Mem).FailOn("Append", s.commentsPath(id), errDiskFull)
	in := importWithComments(id)
	in.RunHooks = true

	if _, err := s.Import(in); !errors.Is(err, errDiskFull) {
		t.Fatalf("want the disk error, got %v", err)
	}
	recs := records(t, &buf)
	if find(recs, "write") != nil {
		t.Error("a failed import must not log a write record")
	}
	if rec := find(recs, "io_error"); rec == nil || rec["op"] != "create" || rec["issue"] != id {
		t.Errorf("io_error record = %v, want op create on %s", rec, id)
	}
	if postRuns != 0 {
		t.Errorf("a failed import ran %d post-create hooks", postRuns)
	}

	if _, err := s.Import(in); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if postRuns != 1 {
		t.Errorf("the import that landed ran %d post-create hooks, want 1", postRuns)
	}
}
