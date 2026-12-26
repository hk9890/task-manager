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

// L4 CLI test for a comment write that the operating system cuts short. The
// other comment tests run in-process, in comment_test.go.
package cmd_test

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A comment that does not fit on the disk leaves the log as it was, and the next
// one reads back. A file size limit stands in for the full disk.
func TestL4_CommentAdd_WriteCutShort_LeavesTheLogReadable(t *testing.T) {
	root, issID := newTestStoreDir(t)
	big := writeTempFile(t, "big.md", strings.Repeat("a line of the comment\n", 500))
	addOverTheLimit := func() {
		t.Helper()
		out, err := exec.Command("sh", "-c", `ulimit -f 2; exec "$0" --dir "$1" comment add "$2" --file "$3"`,
			taskmgrBin(t), root, issID, big).CombinedOutput()
		if err == nil {
			t.Fatalf("comment add over the size limit succeeded: %s", out)
		}
	}
	addOverTheLimit()
	if logs, err := filepath.Glob(filepath.Join(root, ".tasks", "comments", "*")); err != nil || len(logs) != 0 {
		t.Errorf("a first comment that failed left %v (%v), want no file", logs, err)
	}
	if _, stderr, code := taskmgr(t, root, "comment", "add", issID, "first"); code != 0 {
		t.Fatalf("comment add: exit %d, %s", code, stderr)
	}
	addOverTheLimit()
	if _, stderr, code := taskmgr(t, root, "comment", "add", issID, "last"); code != 0 {
		t.Fatalf("comment add after the failure: exit %d, %s", code, stderr)
	}
	out, stderr, code := taskmgr(t, root, "--json", "show", issID)
	if code != 0 {
		t.Fatalf("show: exit %d, %s", code, stderr)
	}
	var shown struct {
		Comments []json.RawMessage `json:"comments"`
	}
	if err := json.Unmarshal([]byte(firstShown(out)), &shown); err != nil {
		t.Fatalf("parse show: %v\n%s", err, out)
	}
	if len(shown.Comments) != 2 {
		t.Errorf("show: want 2 comments, got %d", len(shown.Comments))
	}
}
