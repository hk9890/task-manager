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

package tasks_test

import (
	"errors"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
	"github.com/hk9890/task-manager/sdk/tasks/internal/storetest"
)

// hasRef reports whether refs contains an issue with the given id.
func hasRef(refs []tasks.Ref, id string) bool {
	for _, r := range refs {
		if r.ID == id {
			return true
		}
	}
	return false
}

func relDetail(t *testing.T, s *tasks.Store, id string) *tasks.Detail {
	t.Helper()
	d, err := s.Detail(id)
	if err != nil {
		t.Fatalf("Detail(%s): %v", id, err)
	}
	return d
}

func TestAddRelated_IsSymmetricInView(t *testing.T) {
	s := storetest.New(t).Mem()
	a := create(t, s, tasks.CreateInput{Title: "a"})
	b := create(t, s, tasks.CreateInput{Title: "b"})

	if err := s.AddRelated(a.ID, b.ID); err != nil {
		t.Fatalf("AddRelated: %v", err)
	}
	// Forward: a lists b.
	if !hasRef(relDetail(t, s, a.ID).RelatedRefs, b.ID) {
		t.Errorf("a's RelatedRefs should include b")
	}
	// Inverse (derived): b shows a even though the edge is stored only on a.
	if !hasRef(relDetail(t, s, b.ID).RelatedRefs, a.ID) {
		t.Errorf("b's RelatedRefs should include a (derived inverse)")
	}
}

func TestAddRelated_NoDuplicateWhenStoredBothWays(t *testing.T) {
	s := storetest.New(t).Mem()
	a := create(t, s, tasks.CreateInput{Title: "a"})
	b := create(t, s, tasks.CreateInput{Title: "b"})
	if err := s.AddRelated(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRelated(b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	// a stores b (forward) and b stores a (inverse) → b must appear exactly once.
	refs := relDetail(t, s, a.ID).RelatedRefs
	n := 0
	for _, r := range refs {
		if r.ID == b.ID {
			n++
		}
	}
	if n != 1 {
		t.Errorf("b should appear once in a's RelatedRefs, got %d", n)
	}
}

func TestAddRelated_IdempotentAndRejectsSelf(t *testing.T) {
	s := storetest.New(t).Mem()
	a := create(t, s, tasks.CreateInput{Title: "a"})
	b := create(t, s, tasks.CreateInput{Title: "b"})
	if err := s.AddRelated(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRelated(a.ID, b.ID); err != nil { // idempotent
		t.Fatalf("second AddRelated should be a no-op: %v", err)
	}
	got, _ := s.Get(a.ID)
	if len(got.Related) != 1 {
		t.Errorf("want 1 related, got %d", len(got.Related))
	}
	if err := s.AddRelated(a.ID, a.ID); err == nil {
		t.Errorf("self-relation should be rejected")
	}
}

func TestAddRelated_RejectsDangling(t *testing.T) {
	s := storetest.New(t).Mem()
	a := create(t, s, tasks.CreateInput{Title: "a"})
	err := s.AddRelated(a.ID, "agt-nope")
	var ve *tasks.ValidationError
	if !errors.As(err, &ve) || ve.Field != "related" {
		t.Errorf("want related ValidationError, got %v", err)
	}
}

func TestRemoveRelated_ClearsBothSides(t *testing.T) {
	s := storetest.New(t).Mem()
	a := create(t, s, tasks.CreateInput{Title: "a"})
	b := create(t, s, tasks.CreateInput{Title: "b"})
	// Edge stored on BOTH sides.
	if err := s.AddRelated(a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRelated(b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveRelated(a.ID, b.ID); err != nil {
		t.Fatalf("RemoveRelated: %v", err)
	}
	ga, _ := s.Get(a.ID)
	gb, _ := s.Get(b.ID)
	if len(ga.Related) != 0 || len(gb.Related) != 0 {
		t.Errorf("both sides should be cleared: a=%v b=%v", ga.Related, gb.Related)
	}
	if hasRef(relDetail(t, s, a.ID).RelatedRefs, b.ID) {
		t.Errorf("link should be fully severed in the view")
	}
}

func TestRelated_WriteToClosedIsImmutable(t *testing.T) {
	s := storetest.New(t).Mem()
	a := create(t, s, tasks.CreateInput{Title: "a"})
	b := create(t, s, tasks.CreateInput{Title: "b"})
	if _, err := s.Close(a.ID, "done"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRelated(a.ID, b.ID); !errors.Is(err, tasks.ErrImmutable) {
		t.Errorf("AddRelated on closed primary should be ErrImmutable, got %v", err)
	}
	if err := s.RemoveRelated(a.ID, b.ID); !errors.Is(err, tasks.ErrImmutable) {
		t.Errorf("RemoveRelated on closed primary should be ErrImmutable, got %v", err)
	}
}
