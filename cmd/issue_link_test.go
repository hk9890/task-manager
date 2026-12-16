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
// taskmgr://<store>/issue/<id> as well as the bare id, and the link chooses the
// store (CLI-SPEC "Links").
package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// newCentralStore creates a central store named name in a TASKMGR_HOME of the
// test's own, and returns the project directory it is registered for.
func newCentralStore(t *testing.T, name string) string {
	t.Helper()
	t.Setenv("TASKMGR_HOME", t.TempDir())
	root := t.TempDir()
	if _, errOut, code := run(t, "--dir", root, "--store-name", name, "init", "--prefix", "tst"); code != 0 {
		t.Fatalf("init %s: exit %d, stderr %q", name, code, errOut)
	}
	return root
}

func link(store, id string) string { return "taskmgr://" + store + "/issue/" + id }

// Every command runs from a directory that resolves no store: the link alone
// names it.
func TestIssueLink_EveryIDArgumentAcceptsIt(t *testing.T) {
	root := newCentralStore(t, "links")
	a := createIssue(t, root)
	b := createIssue(t, root)
	elsewhere := t.TempDir()

	out, errOut, code := run(t, "--dir", elsewhere, "--json", "comment", "add", link("links", a), "first")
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
		{"show", link("links", a), link("links", b)},
		{"update", link("links", a), "--priority", "1"},
		{"dep", "add", link("links", a), link("links", b)},
		{"dep", "rm", link("links", a), link("links", b)},
		{"rel", "add", link("links", a), link("links", b)},
		{"rel", "rm", link("links", a), link("links", b)},
		{"comment", "edit", link("links", a), comment.ID, "second"},
		{"comment", "rm", link("links", a), comment.ID},
		{"tree", link("links", a)},
		{"close", link("links", a)},
		{"reopen", link("links", a)},
	} {
		if _, errOut, code := run(t, append([]string{"--dir", elsewhere}, args...)...); code != 0 {
			t.Errorf("%s: exit %d, stderr %q", strings.Join(args, " "), code, errOut)
		}
	}
}

func TestIssueLink_OutputNamesTheBareID(t *testing.T) {
	root := newCentralStore(t, "links")
	a := createIssue(t, root)
	b := createIssue(t, root)

	out, errOut, code := run(t, "--dir", root, "--json", "dep", "add", link("links", a), link("links", b))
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
	root := newCentralStore(t, "links")
	parent := createIssue(t, root, "--type", "epic")
	blocker := createIssue(t, root)

	// The link in a flag chooses the store too: create runs from elsewhere.
	out, errOut, code := run(t, "--dir", t.TempDir(), "--json", "create", "--title", "linked",
		"--parent", link("links", parent), "--blocked-by", link("links", blocker), "--related", link("links", blocker))
	if code != 0 {
		t.Fatalf("create: exit %d, stderr %q", code, errOut)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil {
		t.Fatalf("parse create output: %v\n%s", err, out)
	}
	got := showIssue(t, root, created.ID)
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
	if _, errOut, code := run(t, "--dir", root, "update", created.ID, "--parent", link("links", other)); code != 0 {
		t.Fatalf("update --parent: exit %d, stderr %q", code, errOut)
	}
	if got := showIssue(t, root, created.ID).Parent; got != other {
		t.Errorf("parent after update = %q, want %q", got, other)
	}
}

// Only the official form is accepted: taskmgr:<id> names no issue.
func TestIssueLink_SingleColonFormIsNotFound(t *testing.T) {
	root := newCentralStore(t, "links")
	a := createIssue(t, root)

	_, errOut, code := run(t, "--dir", root, "show", "taskmgr:"+a)
	if code != 1 || !strings.Contains(errOut, "issue not found") {
		t.Errorf("show taskmgr:%s: exit %d, stderr %q; want 1 and issue not found", a, code, errOut)
	}
}

// A launcher may upper-case the scheme, lower-case the store name as it would a
// URL host, or add a trailing slash to the link it hands to a click handler.
func TestIssueLink_NormalisedLinkIsAccepted(t *testing.T) {
	root := newCentralStore(t, "Links")
	a := createIssue(t, root)

	for _, arg := range []string{"TASKMGR://Links/issue/" + a, link("links", a), link("Links", a) + "/"} {
		if _, errOut, code := run(t, "--dir", t.TempDir(), "show", arg); code != 0 {
			t.Errorf("show %s: exit %d, stderr %q", arg, code, errOut)
		}
	}
}

// A link that is not a valid issue link is refused before any store is touched:
// the old store-less form, and a link with no id, which read as "" would clear
// the parent that update --parent "" clears.
func TestIssueLink_InvalidLinkIsRefused(t *testing.T) {
	root := newCentralStore(t, "links")
	parent := createIssue(t, root, "--type", "epic")
	child := createIssue(t, root, "--parent", parent)

	for _, bad := range []string{"taskmgr://", "taskmgr://" + parent, "taskmgr://links/issue/"} {
		_, errOut, code := run(t, "--dir", root, "update", child, "--parent", bad)
		if code != 1 || !strings.Contains(errOut, "invalid taskmgr link") {
			t.Errorf("update --parent %s: exit %d, stderr %q; want 1 and invalid taskmgr link", bad, code, errOut)
		}
	}
	if got := showIssue(t, root, child).Parent; got != parent {
		t.Errorf("parent = %q, want %q kept", got, parent)
	}
}

func TestIssueLink_OneCommandRunsAgainstOneStore(t *testing.T) {
	root := newCentralStore(t, "links")
	a := createIssue(t, root)

	_, errOut, code := run(t, "--dir", root, "show", link("links", a), link("other", a))
	if code != 1 || !strings.Contains(errOut, "two stores") {
		t.Errorf("show with links to two stores: exit %d, stderr %q; want 1 and two stores", code, errOut)
	}
	_, errOut, code = run(t, "--dir", root, "--store-name", "other", "show", link("links", a))
	if code != 1 || !strings.Contains(errOut, "--store-name") {
		t.Errorf("--store-name other with a link to links: exit %d, stderr %q; want 1 naming --store-name", code, errOut)
	}
	if _, errOut, code := run(t, "--store-name", "links", "show", link("links", a)); code != 0 {
		t.Errorf("--store-name naming the link's store: exit %d, stderr %q", code, errOut)
	}
}

func TestIssueLink_UnregisteredStoreIsRefused(t *testing.T) {
	root := newCentralStore(t, "links")
	a := createIssue(t, root)

	_, errOut, code := run(t, "show", link("nope", a))
	if code != 1 || !strings.Contains(errOut, "no central store registered") {
		t.Errorf("show link to an unregistered store: exit %d, stderr %q", code, errOut)
	}
}
