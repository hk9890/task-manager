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

// body_and_labels_test.go — L2, black-box: what an update stores of a body and of
// combined label changes.

import (
	"strings"
	"testing"
	"time"

	"github.com/hk9890/task-manager/sdk/tasks"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

// tickingStore is an empty store whose clock advances with each call, so that a
// write shows in Updated.
func tickingStore(t *testing.T) *tasks.Store {
	t.Helper()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	s, err := tasks.InitWithVFS("/", "agt", vfs.NewMem(), tasks.WithClock(func() time.Time {
		now = now.Add(time.Second)
		return now
	}))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func create(t *testing.T, s *tasks.Store, in tasks.CreateInput) *tasks.Issue {
	t.Helper()
	res, err := s.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	return res.Issue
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
		"  " + strings.Repeat("x", tasks.MaxInlineBody+1): "  " + strings.Repeat("x", tasks.MaxInlineBody+1),
	} {
		s := tickingStore(t)
		iss := create(t, s, tasks.CreateInput{Title: "x", Description: given})
		if got, err := s.Get(iss.ID); err != nil || got.Description != want {
			t.Errorf("body %.20q read back as %.20q, %v; want %.20q", given, got.Description, err, want)
		}
	}
}

func TestUpdate_SameBodyWithAFinalLineFeed_WritesNothing(t *testing.T) {
	s := tickingStore(t)
	iss := create(t, s, tasks.CreateInput{Title: "x", Description: "body"})
	body := "body\n"
	res, err := s.Update(iss.ID, tasks.UpdateInput{Description: &body})
	if err != nil || !res.Issue.Updated.Equal(iss.Updated) {
		t.Errorf("update = %+v, %v; want no write", res, err)
	}
}

func TestUpdate_ClearLabelsWithOthers_AppliesBoth(t *testing.T) {
	for name, tc := range map[string]struct {
		in   tasks.UpdateInput
		want string
	}{
		"add":            {tasks.UpdateInput{ClearLabels: true, AddLabels: []string{"c"}}, "c"},
		"set":            {tasks.UpdateInput{ClearLabels: true, SetLabels: []string{"c"}}, "c"},
		"clear":          {tasks.UpdateInput{ClearLabels: true}, ""},
		"add and remove": {tasks.UpdateInput{ClearLabels: true, AddLabels: []string{"c", "d"}, RemoveLabels: []string{"d"}}, "c"},
	} {
		s := tickingStore(t)
		iss := create(t, s, tasks.CreateInput{Title: "x", Labels: []string{"a", "b"}})
		if res, err := s.Update(iss.ID, tc.in); err != nil || strings.Join(res.Issue.Labels, " ") != tc.want {
			t.Errorf("%s: update = %+v, %v; want labels %q", name, res, err, tc.want)
		}
	}
}
