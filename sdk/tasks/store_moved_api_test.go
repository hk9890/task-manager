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
	"context"
	"errors"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
	"github.com/hk9890/task-manager/sdk/tasks/internal/storetest"
)

func TestWatch_RefusedInAStoreThatIsThere_KeepsItsError(t *testing.T) {
	s, m := storetest.New(t).MemFS()
	refused := errors.New("no watches left")
	m.FailOn("Watch", s.Dir(), refused)
	if _, err := s.Watch(context.Background()); !errors.Is(err, refused) || errors.Is(err, tasks.ErrStoreMoved) {
		t.Errorf("Watch = %v, want the refusal", err)
	}
}

func TestWatch_StoreMoved_ErrStoreMoved(t *testing.T) {
	s, m := storetest.New(t).MemFS()
	if err := m.RemoveAll(s.Dir()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Watch(context.Background()); !errors.Is(err, tasks.ErrStoreMoved) {
		t.Errorf("Watch = %v, want ErrStoreMoved", err)
	}
}

func TestStoreMoved_MalformedExpression_StaysAParseError(t *testing.T) {
	s, m := storetest.New(t).MemFS()
	if err := m.RemoveAll(s.Dir()); err != nil {
		t.Fatal(err)
	}
	var pe *tasks.ParseError
	if _, err := s.List(tasks.Filter{Expr: "=="}); !errors.As(err, &pe) {
		t.Errorf("List = %v, want a *ParseError", err)
	}
}
