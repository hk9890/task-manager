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

// In-process CLI tests for:
//
//	taskmgr list --all       → includes closed issues
//	taskmgr search --all     → includes closed issues
//	taskmgr list (default)   → hot-only (no closed issues)
//	taskmgr search (default) → hot-only
//	taskmgr list -q <expr>   → filtered subset, closed scope auto-detected
package cmd

import (
	"testing"
)

// newStoreWithOpenAndClosed creates a store holding one open and one closed
// issue. Both titles hold the word "task", so a text search can match both.
func newStoreWithOpenAndClosed(t *testing.T) (root, openID, closedID string) {
	t.Helper()
	root = newStore(t)
	openID = createIssue(t, root, "--title", "active task")
	closedID = createIssue(t, root, "--title", "done task")
	mustRun(t, "--dir", root, "close", closedID)
	return root, openID, closedID
}

// ── taskmgr list ────────────────────────────────────────────────────────────────

// TestListDefault_HotOnly verifies that `taskmgr list` without --all excludes
// closed issues (hot-only).
func TestListDefault_HotOnly(t *testing.T) {
	root, openID, closedID := newStoreWithOpenAndClosed(t)

	out, _, code := run(t, "--dir", root, "--json", "list")
	if code != 0 {
		t.Fatalf("list failed (exit %d): %s", code, out)
	}
	ids := issueIDsFromJSON(t, out)
	for _, id := range ids {
		if id == closedID {
			t.Errorf("list (hot-only) returned closed issue %s — expected hot-only", closedID)
		}
	}
	found := false
	for _, id := range ids {
		if id == openID {
			found = true
		}
	}
	if !found {
		t.Errorf("list (hot-only) missing open issue %s; got: %v", openID, ids)
	}
}

// TestListAll_IncludesClosed verifies that `taskmgr list --all` returns both
// hot and cold issues.
func TestListAll_IncludesClosed(t *testing.T) {
	root, openID, closedID := newStoreWithOpenAndClosed(t)

	out, _, code := run(t, "--dir", root, "--json", "list", "--all")
	if code != 0 {
		t.Fatalf("list --all failed (exit %d): %s", code, out)
	}
	ids := issueIDsFromJSON(t, out)
	have := map[string]bool{}
	for _, id := range ids {
		have[id] = true
	}
	if !have[openID] {
		t.Errorf("list --all missing open issue %s; got: %v", openID, ids)
	}
	if !have[closedID] {
		t.Errorf("list --all missing closed issue %s; got: %v", closedID, ids)
	}
}

// TestListQuery_ClosedStatus verifies that `taskmgr list -q 'status == "closed"'`
// auto-includes the closed partition so closed issues are returned.
func TestListQuery_ClosedStatus(t *testing.T) {
	root, _, closedID := newStoreWithOpenAndClosed(t)

	out, _, code := run(t, "--dir", root, "--json", "list", "-q", `status == "closed"`)
	if code != 0 {
		t.Fatalf("list -q closed failed (exit %d): %s", code, out)
	}
	ids := issueIDsFromJSON(t, out)
	found := false
	for _, id := range ids {
		if id == closedID {
			found = true
		}
	}
	if !found {
		t.Errorf("list -q 'status==\"closed\"' missing closed issue %s; got: %v", closedID, ids)
	}
}

// TestListQuery_OpenStatus verifies that `taskmgr list -q 'status == "open"'`
// stays hot-only (no closed-referencing expression).
func TestListQuery_OpenStatus(t *testing.T) {
	root, _, closedID := newStoreWithOpenAndClosed(t)

	out, _, code := run(t, "--dir", root, "--json", "list", "-q", `status == "open"`)
	if code != 0 {
		t.Fatalf("list -q open failed (exit %d): %s", code, out)
	}
	ids := issueIDsFromJSON(t, out)
	for _, id := range ids {
		if id == closedID {
			t.Errorf("list -q 'status==\"open\"' returned closed issue %s — must be hot-only", closedID)
		}
	}
}

// ── taskmgr search ──────────────────────────────────────────────────────────────

// TestSearchDefault_HotOnly verifies that `taskmgr search <text>` without
// --all excludes closed issues.
func TestSearchDefault_HotOnly(t *testing.T) {
	root, _, closedID := newStoreWithOpenAndClosed(t)

	// "done" is in the closed issue's title; without --all it must not appear.
	out, _, code := run(t, "--dir", root, "--json", "search", "done")
	if code != 0 {
		t.Fatalf("search failed (exit %d): %s", code, out)
	}
	ids := issueIDsFromJSON(t, out)
	for _, id := range ids {
		if id == closedID {
			t.Errorf("search (hot-only) returned closed issue %s — expected hot-only", closedID)
		}
	}
}

// TestSearchAll_IncludesClosed verifies that `taskmgr search <text> --all`
// searches the cold partition too.
func TestSearchAll_IncludesClosed(t *testing.T) {
	root, _, closedID := newStoreWithOpenAndClosed(t)

	// "done" is in the closed issue's title; with --all it must appear.
	out, _, code := run(t, "--dir", root, "--json", "search", "done", "--all")
	if code != 0 {
		t.Fatalf("search --all failed (exit %d): %s", code, out)
	}
	ids := issueIDsFromJSON(t, out)
	found := false
	for _, id := range ids {
		if id == closedID {
			found = true
		}
	}
	if !found {
		t.Errorf("search --all missing closed issue %s (title contains 'done'); got: %v", closedID, ids)
	}
}

// TestSearchAll_OpenIssueAlsoReturned verifies that search --all returns both
// hot and cold issues that match.
func TestSearchAll_OpenIssueAlsoReturned(t *testing.T) {
	root, openID, closedID := newStoreWithOpenAndClosed(t)

	// "task" is in both the open issue's title ("active task") and not in the closed
	// one; use "a" to match both. Or use "task" which matches "active task".
	out, _, code := run(t, "--dir", root, "--json", "search", "task", "--all")
	if code != 0 {
		t.Fatalf("search --all failed (exit %d): %s", code, out)
	}
	ids := issueIDsFromJSON(t, out)
	have := map[string]bool{}
	for _, id := range ids {
		have[id] = true
	}
	if !have[openID] {
		t.Errorf("search --all 'task' missing open issue %s; got: %v", openID, ids)
	}
	// closed issue has "done task" title — also matches "task"
	if !have[closedID] {
		t.Errorf("search --all 'task' missing closed issue %s; got: %v", closedID, ids)
	}
}
