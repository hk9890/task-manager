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

// store_write_test.go — L2 for what a write must keep: the inline comments of an
// old file, the first line's indentation, and an issue that is closed by its
// status alone.

import (
	"errors"
	"strings"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

// Only a comment write used to move the inline comments of a pre-sidecar file;
// any other write deleted them.
func TestWrite_FileWithInlineComments_KeepsThem(t *testing.T) {
	title := "changed"
	for name, write := range map[string]func(s *Store, id, other string) error{
		"update":  func(s *Store, id, _ string) error { _, err := s.Update(id, UpdateInput{Title: &title}); return err },
		"close":   func(s *Store, id, _ string) error { _, err := s.Close(id, "done"); return err },
		"dep add": func(s *Store, id, other string) error { return s.AddDep(id, other) },
		"rel add": func(s *Store, id, other string) error { return s.AddRelated(id, other) },
		"close and reopen": func(s *Store, id, _ string) error {
			_, closeErr := s.Close(id, "")
			_, reopenErr := s.Reopen(id)
			return errors.Join(closeErr, reopenErr)
		},
	} {
		s, m := newMemStore(t)
		iss := mustCreate(t, s, CreateInput{Title: "old"})
		other := mustCreate(t, s, CreateInput{Title: "other"})
		if err := m.WriteAtomic(s.filePath(iss.ID), []byte(legacyMD(iss.ID, [][2]string{{"ann", "first"}, {"bob", "second"}})), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := write(s, iss.ID, other.ID); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := s.Comments(iss.ID)
		if err != nil || len(got) != 2 || got[0].Body != "first" || got[1].Author != "bob" {
			t.Errorf("%s: comments = %+v, %v; want both", name, got, err)
		}
	}
}

func TestBody_IndentedFirstLine_IsKept(t *testing.T) {
	const list = "  - [ ] one\n  - [ ] two"
	for given, want := range map[string]string{
		list:                          list,
		"\n \t\n" + list + "\n\n  \n": list,
		"    code\n\ntext\n":          "    code\n\ntext",
		" \n\t\n":                     "",
		"":                            "",
		"text\r\n":                    "text",
		"  " + strings.Repeat("x", MaxInlineBody+1): "  " + strings.Repeat("x", MaxInlineBody+1),
	} {
		s, _ := newMemStore(t)
		iss := mustCreate(t, s, CreateInput{Title: "x", Description: given})
		if got, err := s.Get(iss.ID); err != nil || got.Description != want {
			t.Errorf("body %.20q read back as %.20q, %v; want %.20q", given, got.Description, err, want)
		}
	}
}

func TestUpdate_SameBodyWithAFinalLineFeed_WritesNothing(t *testing.T) {
	s, _ := newMemStore(t)
	iss := mustCreate(t, s, CreateInput{Title: "x", Description: "body"})
	body := "body\n"
	got, err := unwrap(s.Update(iss.ID, UpdateInput{Description: &body}))
	if err != nil || !got.Updated.Equal(iss.Updated) {
		t.Errorf("updated went from %v to %v (%v), want no write", iss.Updated, got.Updated, err)
	}
}

// closedByHand stores an issue in the hot directory with status closed and no
// closed timestamp, which a hand edit leaves.
func closedByHand(t *testing.T) (*Store, *vfs.Mem, string) {
	t.Helper()
	s, m := newMemStore(t)
	iss := mustCreate(t, s, CreateInput{Title: "x"})
	data, err := m.ReadFile(s.filePath(iss.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.WriteAtomic(s.filePath(iss.ID), []byte(strings.Replace(string(data), "status: open", "status: closed", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	return s, m, iss.ID
}

func TestReopen_ClosedStatusInTheHotDirectory_Reopens(t *testing.T) {
	open := StatusOpen
	for name, reopen := range map[string]func(s *Store, id string) error{
		"reopen": func(s *Store, id string) error { _, err := s.Reopen(id); return err },
		"update": func(s *Store, id string) error { _, err := s.Update(id, UpdateInput{Status: &open}); return err },
	} {
		s, _, id := closedByHand(t)
		if err := reopen(s, id); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got, err := s.Get(id); err != nil || got.Status != StatusOpen {
			t.Errorf("%s: status = %v, %v; want open", name, got.Status, err)
		}
	}
}

func TestClose_ClosedStatusInTheHotDirectory_StampsTheTime(t *testing.T) {
	s, m, id := closedByHand(t)
	if _, err := s.Close(id, ""); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(id); err != nil || got.Closed.IsZero() {
		t.Errorf("closed = %v, %v; want a time", got.Closed, err)
	}
	if _, err := m.Stat(s.closedFilePath(id)); err != nil {
		t.Errorf("the issue is not in closed/: %v", err)
	}
}

func TestReopen_WriteFails_TheIssueStaysClosed(t *testing.T) {
	s, m := newMemStore(t)
	iss := mustCreate(t, s, CreateInput{Title: "x"})
	if _, err := s.Close(iss.ID, "done"); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("disk full")
	m.FailOn("WriteAtomic", s.filePath(iss.ID), boom)
	if _, err := s.Reopen(iss.ID); !errors.Is(err, boom) {
		t.Fatalf("Reopen = %v, want the write failure", err)
	}
	if got, err := s.Get(iss.ID); err != nil || got.CloseReason != "done" {
		t.Errorf("after a failed reopen: %+v, %v; want the closed issue as it was", got, err)
	}
	if _, err := m.Stat(s.closedFilePath(iss.ID)); err != nil {
		t.Errorf("the issue left closed/: %v", err)
	}
}

func TestClose_ReasonOverTheBound_IsRefused(t *testing.T) {
	s, _ := newMemStore(t)
	iss := mustCreate(t, s, CreateInput{Title: "x"})
	var ve *ValidationError
	if _, err := s.Close(iss.ID, strings.Repeat("x", maxCloseReasonLen+1)); !errors.As(err, &ve) || ve.Field != "close_reason" {
		t.Errorf("Close = %v, want the reason refused", err)
	}
	if _, err := s.Close(iss.ID, strings.Repeat("é", maxCloseReasonLen)); err != nil {
		t.Errorf("Close with a reason at the bound: %v", err)
	}
}

func TestUpdate_ClearLabelsWithOthers_AppliesBoth(t *testing.T) {
	for name, tc := range map[string]struct {
		in   UpdateInput
		want string
	}{
		"add":            {UpdateInput{ClearLabels: true, AddLabels: []string{"c"}}, "c"},
		"set":            {UpdateInput{ClearLabels: true, SetLabels: []string{"c"}}, "c"},
		"clear":          {UpdateInput{ClearLabels: true}, ""},
		"add and remove": {UpdateInput{ClearLabels: true, AddLabels: []string{"c", "d"}, RemoveLabels: []string{"d"}}, "c"},
	} {
		s, _ := newMemStore(t)
		iss := mustCreate(t, s, CreateInput{Title: "x", Labels: []string{"a", "b"}})
		if got, err := unwrap(s.Update(iss.ID, tc.in)); err != nil || strings.Join(got.Labels, " ") != tc.want {
			t.Errorf("%s: labels = %q, %v; want %q", name, got.Labels, err, tc.want)
		}
	}
}
