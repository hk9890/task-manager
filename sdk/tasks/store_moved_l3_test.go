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
)

func TestStoreMovedOnRealFS_ReadsAndWrites_ErrStoreMoved(t *testing.T) {
	for name, vanish := range map[string]func(project string) error{
		"deleted": func(p string) error { return os.RemoveAll(filepath.Join(p, tasks.DataDirName)) },
		"renamed": func(p string) error {
			return os.Rename(filepath.Join(p, tasks.DataDirName), filepath.Join(p, "elsewhere"))
		},
		"parent renamed": func(p string) error { return os.Rename(p, p+"-new") },
	} {
		t.Run(name, func(t *testing.T) {
			project := filepath.Join(t.TempDir(), "project")
			if err := os.Mkdir(project, 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := tasks.Init(project, "tst"); err != nil {
				t.Fatal(err)
			}
			s, err := tasks.Open(project)
			if err != nil {
				t.Fatal(err)
			}
			iss, err := unwrap(s.Create(tasks.CreateInput{Title: "x"}))
			if err != nil {
				t.Fatal(err)
			}
			if err := vanish(project); err != nil {
				t.Fatal(err)
			}

			_, getErr := s.Get(iss.ID)
			_, allErr := s.All()
			_, createErr := s.Create(tasks.CreateInput{Title: "y"})
			_, watchErr := s.Watch(context.Background())
			for call, err := range map[string]error{"Get": getErr, "All": allErr, "Create": createErr, "Watch": watchErr} {
				if !errors.Is(err, tasks.ErrStoreMoved) || errors.Is(err, tasks.ErrNotFound) {
					t.Errorf("%s = %v, want ErrStoreMoved and not ErrNotFound", call, err)
				}
			}
		})
	}
}
