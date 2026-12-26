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

//go:build integration

package tasks_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
	"github.com/hk9890/task-manager/sdk/tasks/internal/storetest"
)

func TestStoreMovedOnRealFS_ReadsAndWrites_ErrStoreMoved(t *testing.T) {
	const id = "tst-0001"
	// Each entry takes the store away from project and returns the project
	// directory that holds it now, or "" when it is deleted.
	for name, vanish := range map[string]func(t *testing.T, project string) string{
		"deleted": func(t *testing.T, project string) string {
			mustDo(t, os.RemoveAll(filepath.Join(project, tasks.DataDirName)))
			return ""
		},
		"renamed": func(t *testing.T, project string) string {
			moved := t.TempDir()
			mustDo(t, os.Rename(filepath.Join(project, tasks.DataDirName), filepath.Join(moved, tasks.DataDirName)))
			return moved
		},
		"parent renamed": func(t *testing.T, project string) string {
			moved := filepath.Join(t.TempDir(), "project")
			mustDo(t, os.Rename(project, moved))
			return moved
		},
		"parent replaced by a file": func(t *testing.T, project string) string {
			moved := filepath.Join(t.TempDir(), "project")
			mustDo(t, os.Rename(project, moved))
			mustDo(t, os.WriteFile(project, nil, 0o644))
			return moved
		},
		"replaced by a file": func(t *testing.T, project string) string {
			dir := filepath.Join(project, tasks.DataDirName)
			mustDo(t, os.RemoveAll(dir))
			mustDo(t, os.WriteFile(dir, nil, 0o644))
			return ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := storetest.New(t).Issue(id).TempDir(t)
			moved := vanish(t, s.Root())

			_, getErr := s.Get(id)
			_, allErr := s.All()
			_, createErr := s.Create(tasks.CreateInput{Title: "y"})
			_, watchErr := s.Watch(context.Background())
			for call, err := range map[string]error{"Get": getErr, "All": allErr, "Create": createErr, "Watch": watchErr} {
				if !errors.Is(err, tasks.ErrStoreMoved) || errors.Is(err, tasks.ErrNotFound) {
					t.Errorf("%s = %v, want ErrStoreMoved and not ErrNotFound", call, err)
				}
			}

			if fi, err := os.Stat(s.Dir()); err == nil && fi.IsDir() {
				t.Error("the refused calls created the store directory again")
			}
			if moved == "" {
				return
			}
			reopened, err := tasks.Open(moved)
			if err != nil {
				t.Fatal(err)
			}
			if all, err := reopened.List(tasks.Filter{IncludeClosed: true}); err != nil || len(all) != 1 || all[0].ID != id {
				t.Errorf("the moved store holds %v (%v), want %s alone", all, err, id)
			}
		})
	}
}

func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
