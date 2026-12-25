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

// L4, in-process: --link prints a list's query as taskmgr://<store>/query, and
// list takes that link in place of the query flags (CLI-SPEC "Links").
package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// listIDs runs a --json list-shaped command and returns the ids it printed.
func listIDs(t *testing.T, args ...string) string {
	t.Helper()
	out, errOut, code := run(t, append([]string{"--json"}, args...)...)
	if code != 0 {
		t.Fatalf("%s: exit %d, stderr %q", strings.Join(args, " "), code, errOut)
	}
	var issues []issueDTO
	if err := json.Unmarshal([]byte(out), &issues); err != nil {
		t.Fatalf("parse %s output: %v\n%s", strings.Join(args, " "), err, out)
	}
	ids := make([]string, len(issues))
	for i, iss := range issues {
		ids[i] = iss.ID
	}
	return strings.Join(ids, " ")
}

// queryLink runs a list-shaped command with --link and returns the link.
func queryLink(t *testing.T, args ...string) string {
	t.Helper()
	out, errOut, code := run(t, append(args, "--link")...)
	if code != 0 {
		t.Fatalf("%s --link: exit %d, stderr %q", strings.Join(args, " "), code, errOut)
	}
	return strings.TrimSuffix(out, "\n")
}

func TestQueryLink_LinkFlagPrintsTheQueryInOneForm(t *testing.T) {
	root := newCentralStore(t, "links")
	for want, args := range map[string][]string{
		"taskmgr://links/query": {"list"},
		"taskmgr://links/query?all=true&limit=3&q=type+%3D%3D+%22bug%22&reverse=true&sort=id": {
			"list", "--limit", "3", "--reverse", "--sort", "id", "--all", "-q", `type == "bug"`},
		"taskmgr://links/query?q=text+~+%22login%22+%26%26+text+~+%22bug%22":        {"search", "login", "bug"},
		"taskmgr://links/query?q=%28priority+%3C%3D+1%29+%26%26+text+~+%22login%22": {"search", "login", "-q", "priority <= 1"},
		"taskmgr://links/query?q=ready":                                             {"list", "-q", "ready", "--sort", "work"},
	} {
		if got := queryLink(t, append([]string{"--dir", root}, args...)...); got != want {
			t.Errorf("%s --link = %q, want %q", strings.Join(args, " "), got, want)
		}
	}
}

// The link runs the same query from a directory that resolves no store: the
// link alone names it.
func TestQueryLink_ListOfTheLinkListsWhatTheFlagsList(t *testing.T) {
	root := newCentralStore(t, "links")
	for range 3 {
		createIssue(t, root, "--type", "bug")
	}
	createIssue(t, root, "--type", "task")
	closed := createIssue(t, root, "--type", "bug")
	if _, errOut, code := run(t, "--dir", root, "close", closed); code != 0 {
		t.Fatalf("close: exit %d, stderr %q", code, errOut)
	}
	elsewhere := t.TempDir()

	for _, flags := range [][]string{
		{"list"},
		{"list", "-q", `type == "bug"`, "--all", "--sort", "id", "--reverse", "--limit", "3"},
		{"search", "provenance", "-q", `type == "task"`},
		{"list", "-q", "type == \"bug\"\n\t&& priority <= 2"}, // the language reads a line break as white space
	} {
		want := listIDs(t, append([]string{"--dir", root}, flags...)...)
		l := queryLink(t, append([]string{"--dir", root}, flags...)...)
		if got := listIDs(t, "--dir", elsewhere, "list", l); got != want {
			t.Errorf("list %s = %q; %s = %q", l, got, strings.Join(flags, " "), want)
		}
		// --link on a link prints the link again: it is in its one form.
		if again := queryLink(t, "--dir", elsewhere, "list", l); again != l {
			t.Errorf("list %s --link = %q", l, again)
		}
	}
}

func TestQueryLink_ListRefusesALinkAndTheQueryFlags(t *testing.T) {
	root := newCentralStore(t, "links")
	l := "taskmgr://links/query?q=ready"
	for _, flag := range [][]string{{"-q", "blocked"}, {"--all"}, {"--sort", "id"}, {"--reverse"}, {"--limit", "1"}, {"--status", "open"}, {"--parent", "links-aaaaaa"}} {
		_, errOut, code := run(t, append([]string{"--dir", root, "list", l}, flag...)...)
		if code == 0 || !strings.Contains(errOut, "both give the query") {
			t.Errorf("list <link> %s: exit %d, stderr %q; want a refusal", strings.Join(flag, " "), code, errOut)
		}
	}
	// --json changes the output, not the query.
	if _, errOut, code := run(t, "--dir", root, "--json", "list", l); code != 0 {
		t.Errorf("--json list <link>: exit %d, stderr %q", code, errOut)
	}
}

func TestQueryLink_ListRefusesWhatIsNotAQueryLink(t *testing.T) {
	root := newCentralStore(t, "links")
	a := createIssue(t, root)
	for bad, want := range map[string]string{
		link("links", a):                     "is not a query link",
		"taskmgr://links/query?q=status+%3D": "invalid taskmgr link",
		"taskmgr://links/query?sort=size":    "invalid taskmgr link",
		"taskmgr://nope/query":               "no central store registered",
		"ready":                              "a filter expression goes to -q",
	} {
		_, errOut, code := run(t, "--dir", root, "list", bad)
		if code == 0 || !strings.Contains(errOut, want) {
			t.Errorf("list %s: exit %d, stderr %q; want %q", bad, code, errOut, want)
		}
	}
	_, errOut, code := run(t, "--dir", root, "--store-name", "other", "list", "taskmgr://links/query")
	if code == 0 || !strings.Contains(errOut, "--store-name") {
		t.Errorf("--store-name other with a link to links: exit %d, stderr %q", code, errOut)
	}
}

func TestQueryLink_LinkFlagRefusals(t *testing.T) {
	root := newCentralStore(t, "links")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--dir", root, "--json", "list", "--link"}, "leave out --json"},
		{[]string{"--dir", newStore(t), "list", "--link"}, "this store is local"},
		{[]string{"--dir", root, "list", "-q", "status ==", "--link"}, "parse"},
		{[]string{"--dir", root, "list", "--sort", "size", "--link"}, "invalid --sort value"},
		{[]string{"--dir", root, "list", "-q", "text ~ \"a\x1bb\"", "--link"}, "control character"},
	} {
		out, errOut, code := run(t, c.args...)
		if code == 0 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want a refusal with %q", strings.Join(c.args, " "), code, out, errOut, c.want)
		}
	}
}

// A query link is no issue: read as the empty id, it would clear a --parent.
func TestQueryLink_IssueArgumentsRefuseIt(t *testing.T) {
	root := newCentralStore(t, "links")
	parent := createIssue(t, root, "--type", "epic")
	child := createIssue(t, root, "--parent", parent)
	q := "taskmgr://links/query?q=ready"

	for _, args := range [][]string{
		{"update", child, "--parent", q},
		{"show", q},
		{"dep", "add", child, q},
		{"create", "--title", "x", "--blocked-by", q},
	} {
		_, errOut, code := run(t, append([]string{"--dir", root}, args...)...)
		if code == 0 || !strings.Contains(errOut, "is not an issue link: this argument takes an issue") {
			t.Errorf("%s: exit %d, stderr %q; want the query link refused", strings.Join(args, " "), code, errOut)
		}
	}
	if got := showIssue(t, root, child).Parent; got != parent {
		t.Errorf("parent = %q, want %q kept", got, parent)
	}
}
