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

// L3 for a promote between two real filesystems (CONFIG-SPEC §5). The order of
// its steps and their failures are L2 (store_move_test.go).
package tasks_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
)

// A read-only store directory can be renamed but not emptied: the promote must
// still leave one whole store, at the central root.
func TestMoveToCentral_L3_CrossDevice_ReadOnlySource_LosesNothing(t *testing.T) {
	project, err := os.MkdirTemp("/dev/shm", "taskmgr-promote-*")
	if err != nil {
		t.Skipf("no second filesystem: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(project) })
	home := t.TempDir()
	if err := os.Symlink(home, filepath.Join(project, "probe")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(project, "probe"), filepath.Join(home, "probe")); err == nil {
		t.Skip("/dev/shm and the temp dir share a filesystem")
	}
	t.Setenv("TASKMGR_HOME", home)

	s, err := tasks.Init(project, "prj")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for range 3 {
		res, err := s.Create(tasks.CreateInput{Title: "an issue"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.Issue.ID)
	}
	if err := os.Chmod(s.Dir(), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(s.Dir()+".moved", 0o755)
		_ = os.Chmod(filepath.Join(home, "stores", "demo"), 0o755)
	})

	if _, err := tasks.MoveToCentral(project, "demo"); err != nil {
		t.Fatalf("MoveToCentral: %v", err)
	}
	moved, info, err := tasks.Resolve(tasks.ResolveOptions{WorkDir: project})
	if err != nil || info.Kind != tasks.ResolvedCentral {
		t.Fatalf("resolve = %+v, %v; want the central store", info, err)
	}
	for _, id := range ids {
		if _, err := moved.Get(id); err != nil {
			t.Errorf("%s after the promote: %v", id, err)
		}
	}
}
