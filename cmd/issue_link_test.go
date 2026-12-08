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

// L4, in-process: an issue-id argument or edge flag takes the issue link form
// taskmgr://<id> as well as the bare id (CLI-SPEC "Issue links").
package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

func link(id string) string { return "taskmgr://" + id }

func TestIssueLink_EveryIDArgumentAcceptsIt(t *testing.T) {
	root := newStore(t)
	a := createIssue(t, root)
	b := createIssue(t, root)

	out, errOut, code := run(t, "--dir", root, "--json", "comment", "add", link(a), "first")
	if code != 0 {
		t.Fatalf("comment add: exit %d, stderr %q", code, errOut)
	}
	var comment struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &comment); err != nil {
		t.Fatalf("parse comment add output: %v\n%s", err, out)
	}

	for _, args := range [][]string{
		{"show", link(a), link(b)},
		{"update", link(a), "--priority", "1"},
		{"dep", "add", link(a), link(b)},
		{"dep", "rm", link(a), link(b)},
		{"rel", "add", link(a), link(b)},
		{"rel", "rm", link(a), link(b)},
		{"comment", "edit", link(a), comment.ID, "second"},
		{"comment", "rm", link(a), comment.ID},
		{"tree", link(a)},
		{"close", link(a)},
		{"reopen", link(a)},
	} {
		if _, errOut, code := run(t, append([]string{"--dir", root}, args...)...); code != 0 {
			t.Errorf("%s: exit %d, stderr %q", strings.Join(args, " "), code, errOut)
		}
	}
}

func TestIssueLink_OutputNamesTheBareID(t *testing.T) {
	root := newStore(t)
	a := createIssue(t, root)
	b := createIssue(t, root)

	out, errOut, code := run(t, "--dir", root, "--json", "dep", "add", link(a), link(b))
	if code != 0 {
		t.Fatalf("dep add: exit %d, stderr %q", code, errOut)
	}
	var edge edgeResultDTO
	if err := json.Unmarshal([]byte(out), &edge); err != nil {
		t.Fatalf("parse dep add output: %v\n%s", err, out)
	}
	if edge.From != a || edge.To != b {
		t.Errorf("from %q to %q, want the bare ids %q and %q", edge.From, edge.To, a, b)
	}
}

func TestIssueLink_EdgeFlagsStoreTheBareID(t *testing.T) {
	root := newStore(t)
	parent := createIssue(t, root, "--type", "epic")
	blocker := createIssue(t, root)

	created := createIssue(t, root, "--parent", link(parent), "--blocked-by", link(blocker), "--related", link(blocker))
	got := showIssue(t, root, created)
	if got.Parent != parent {
		t.Errorf("parent = %q, want %q", got.Parent, parent)
	}
	if len(got.BlockedBy) != 1 || got.BlockedBy[0] != blocker {
		t.Errorf("blocked_by = %v, want [%s]", got.BlockedBy, blocker)
	}
	if len(got.Related) != 1 || got.Related[0] != blocker {
		t.Errorf("related = %v, want [%s]", got.Related, blocker)
	}

	other := createIssue(t, root, "--type", "epic")
	if _, errOut, code := run(t, "--dir", root, "update", created, "--parent", link(other)); code != 0 {
		t.Fatalf("update --parent: exit %d, stderr %q", code, errOut)
	}
	if got := showIssue(t, root, created).Parent; got != other {
		t.Errorf("parent after update = %q, want %q", got, other)
	}
}

// Only the official form is accepted: taskmgr:<id> names no issue.
func TestIssueLink_SingleColonFormIsNotFound(t *testing.T) {
	root := newStore(t)
	a := createIssue(t, root)

	_, errOut, code := run(t, "--dir", root, "show", "taskmgr:"+a)
	if code != 1 || !strings.Contains(errOut, "issue not found") {
		t.Errorf("show taskmgr:%s: exit %d, stderr %q; want 1 and issue not found", a, code, errOut)
	}
}

// A launcher may upper-case the scheme or add a trailing slash to the link it
// hands to a click handler.
func TestIssueLink_NormalisedLinkIsAccepted(t *testing.T) {
	root := newStore(t)
	a := createIssue(t, root)

	for _, arg := range []string{"TASKMGR://" + a, link(a) + "/"} {
		if _, errOut, code := run(t, "--dir", root, "show", arg); code != 0 {
			t.Errorf("show %s: exit %d, stderr %q", arg, code, errOut)
		}
	}
}

// A link with no id is an invalid id, as it was before links were accepted: read
// as "", it would clear the parent that update --parent "" clears.
func TestIssueLink_EmptyLinkIsRefused(t *testing.T) {
	root := newStore(t)
	parent := createIssue(t, root, "--type", "epic")
	child := createIssue(t, root, "--parent", parent)

	_, errOut, code := run(t, "--dir", root, "update", child, "--parent", "taskmgr://")
	if code != 1 || !strings.Contains(errOut, "not a valid issue ID") {
		t.Errorf("update --parent taskmgr://: exit %d, stderr %q; want 1 and not a valid issue ID", code, errOut)
	}
	if got := showIssue(t, root, child).Parent; got != parent {
		t.Errorf("parent = %q, want %q kept", got, parent)
	}
}
