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

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// L4, in-process: init creates a central store unless --local asks for a
// .tasks directory (CLI-SPEC §2).

func TestInit_CreatesACentralStoreByDefault(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	root := filepath.Join(t.TempDir(), "payments-api")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	out, errOut, code := run(t, "--dir", root, "--json", "init")
	if code != 0 {
		t.Fatalf("init: exit %d, stderr %q", code, errOut)
	}
	var got initDTO
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("parse init output: %v\n%s", err, out)
	}
	if got.Store != "payments-api" {
		t.Errorf("store = %q, want the project directory name", got.Store)
	}
	if _, err := os.Stat(filepath.Join(root, ".tasks")); !os.IsNotExist(err) {
		t.Errorf("init made a local .tasks (stat err %v)", err)
	}
}

func TestInit_LocalCreatesATasksDirectory(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	root := t.TempDir()

	out, errOut, code := run(t, "--dir", root, "--json", "init", "--local")
	if code != 0 {
		t.Fatalf("init --local: exit %d, stderr %q", code, errOut)
	}
	if strings.Contains(out, `"store"`) {
		t.Errorf("a local store reports a registry name: %s", out)
	}
	if _, err := os.Stat(filepath.Join(root, ".tasks")); err != nil {
		t.Errorf("no .tasks after init --local: %v", err)
	}
}

// A local store has no registry name, so a name given for it would be dropped.
func TestInit_LocalRefusesAStoreName(t *testing.T) {
	t.Setenv("TASKMGR_HOME", t.TempDir())
	root := t.TempDir()

	_, errOut, code := run(t, "--dir", root, "--store-name", "x", "init", "--local")
	if code != 1 || !strings.Contains(errOut, "--store-name") {
		t.Errorf("init --local --store-name: exit %d, stderr %q; want 1 naming --store-name", code, errOut)
	}
}
