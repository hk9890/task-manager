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

package storetest

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
	"github.com/hk9890/task-manager/sdk/tasks/internal/vfs"
)

// The L2 callers of AssertStoreInvariants build their store on vfs.Mem. A
// checker that read closed/ from any other filesystem would find it empty and
// could never report a split-brain there; this case requires it to.
func TestInvariants_Mem_DetectsSplitBrain(t *testing.T) {
	m := vfs.NewMem()
	s, err := tasks.InitWithVFS("/", "tst", m)
	if err != nil {
		t.Fatalf("InitWithVFS: %v", err)
	}
	for _, name := range []string{"tst-0001.md", "closed/tst-0001.md"} {
		path := filepath.Join(s.Dir(), name)
		if err := m.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		status := "open"
		if filepath.Dir(name) == "closed" {
			status = "closed"
		}
		if err := m.WriteAtomic(path, issueMD("tst-0001", status), 0o644); err != nil {
			t.Fatalf("WriteAtomic %s: %v", path, err)
		}
	}

	got, err := storeInvariantViolations(s, m)
	if err != nil {
		t.Fatalf("storeInvariantViolations: %v", err)
	}
	wantViolation(t, got, "invariant C1 violated")
}

// issueMD returns a well-formed issue .md. extra lines are appended into the
// frontmatter verbatim, so a test can add a reference the store would refuse.
func issueMD(id, status string, extra ...string) []byte {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("id: " + id + "\n")
	b.WriteString("title: " + id + "\n")
	b.WriteString("status: " + status + "\n")
	b.WriteString("type: task\n")
	b.WriteString("priority: 2\n")
	b.WriteString("created: 2026-06-01T00:00:00Z\n")
	b.WriteString("updated: 2026-06-01T00:00:00Z\n")
	if status == "closed" {
		b.WriteString("closed: 2026-06-02T00:00:00Z\n")
	}
	for _, line := range extra {
		b.WriteString(line + "\n")
	}
	b.WriteString("---\n")
	return []byte(b.String())
}

// wantViolation fails unless exactly one violation was reported and it contains
// substr. Requiring exactly one is what keeps a checker that reports everything
// from passing every case in the invariant tests.
func wantViolation(t *testing.T, got []string, substr string) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("got %d violations %q, want exactly 1 containing %q", len(got), got, substr)
	}
	if !strings.Contains(got[0], substr) {
		t.Errorf("violation = %q, want one containing %q", got[0], substr)
	}
}
