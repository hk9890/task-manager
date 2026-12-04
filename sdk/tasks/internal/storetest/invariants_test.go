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
	rf := RawInto(t, s, m)
	rf.WriteIssue("tst-0001.md", issueMD("tst-0001", "open"))
	rf.WriteIssue("closed/tst-0001.md", issueMD("tst-0001", "closed"))

	got, err := storeInvariantViolations(s, m)
	if err != nil {
		t.Fatalf("storeInvariantViolations: %v", err)
	}
	wantViolation(t, got, "invariant C1 violated")
}

// A split-brain ID has two copies; the closed one's references are checked
// from the closed file, not from the hot copy the API prefers.
func TestInvariants_Mem_ChecksTheClosedCopyOfASplitBrainID(t *testing.T) {
	m := vfs.NewMem()
	s, err := tasks.InitWithVFS("/", "tst", m)
	if err != nil {
		t.Fatalf("InitWithVFS: %v", err)
	}
	rf := RawInto(t, s, m)
	rf.WriteIssue("tst-0001.md", issueMD("tst-0001", "open"))
	rf.WriteIssue("closed/tst-0001.md", issueMD("tst-0001", "closed", "parent: tst-8888"))

	got, err := storeInvariantViolations(s, m)
	if err != nil {
		t.Fatalf("storeInvariantViolations: %v", err)
	}
	if len(got) != 2 || !strings.Contains(got[0], "invariant C1 violated") || !strings.Contains(got[1], `dangling parent ref "tst-8888"`) {
		t.Errorf("got %q, want the C1 violation and the closed copy's dangling parent", got)
	}
}

// A filesystem that does not hold the store would read as an empty closed/ and
// turn invariants 1 and 4 off without a sign; the checker must refuse it, also
// where another store sits at the same path on it.
func TestInvariants_WrongFS_IsAnError(t *testing.T) {
	m := vfs.NewMem()
	s, err := tasks.InitWithVFS("/", "tst", m)
	if err != nil {
		t.Fatalf("InitWithVFS: %v", err)
	}
	RawInto(t, s, m).WriteIssue("tst-0001.md", issueMD("tst-0001", "open"))

	other := vfs.NewMem()
	if _, err := tasks.InitWithVFS("/", "tst", other); err != nil {
		t.Fatalf("InitWithVFS other: %v", err)
	}
	if _, err := storeInvariantViolations(s, other); err == nil {
		t.Error("storeInvariantViolations with another store's filesystem: got nil error")
	}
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
