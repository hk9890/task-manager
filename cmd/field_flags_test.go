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

// L4, in-process: --status, --type, --label and --parent of list and search
// select what the same -q expression selects (CLI-SPEC §3.1).
package cmd

import (
	"slices"
	"strings"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
)

func TestFieldFlags_SelectWhatTheExpressionSelects(t *testing.T) {
	root := newCentralStore(t, "links")
	epic := createIssue(t, root, "--type", "epic")
	createIssue(t, root, "--type", "bug", "--label", "a", "--label", "b", "--parent", epic)
	createIssue(t, root, "--type", "task", "--label", "a", "--priority", "0")
	started := createIssue(t, root, "--type", "bug")
	closed := createIssue(t, root, "--type", "bug")
	for _, args := range [][]string{{"update", started, "--status", "in_progress"}, {"close", closed}} {
		if _, errOut, code := run(t, append([]string{"--dir", root}, args...)...); code != 0 {
			t.Fatalf("%v: exit %d, stderr %q", args, code, errOut)
		}
	}

	for _, tc := range []struct{ flags, query []string }{
		{[]string{"list", "--status", "in_progress"}, []string{"list", "-q", `status == "in_progress"`}},
		{[]string{"list", "--status=closed"}, []string{"list", "-q", `status == "closed"`}},
		{[]string{"list", "--status", "open,in_progress"}, []string{"list", "-q", `status == "open" || status == "in_progress"`}},
		{[]string{"list", "--type", "bug", "--type", "epic"}, []string{"list", "-q", `type == "bug" || type == "epic"`}},
		{[]string{"list", "--label", "a", "--label", "b"}, []string{"list", "-q", `label == "a" && label == "b"`}},
		{[]string{"list", "--parent", epic}, []string{"list", "-q", `parent == "` + epic + `"`}},
		{[]string{"list", "--parent", "taskmgr://links/issue/" + epic}, []string{"list", "-q", `parent == "` + epic + `"`}},
		{[]string{"list", "--type", "bug", "-q", "priority == 0 || ready", "--all"}, []string{"list", "--all", "-q", `(priority == 0 || ready) && type == "bug"`}},
		{[]string{"search", "provenance", "--type", "epic"}, []string{"search", "provenance", "-q", `type == "epic"`}},
	} {
		want := listIDs(t, append([]string{"--dir", root}, tc.query...)...)
		if want == "" {
			t.Errorf("%v selects nothing, so it proves nothing", tc.query)
		}
		if got := listIDs(t, append([]string{"--dir", root}, tc.flags...)...); got != want {
			t.Errorf("%v = %q; %v = %q", tc.flags, got, tc.query, want)
		}
	}
}

func TestFieldFlags_RefuseAValueThatSelectsNoField(t *testing.T) {
	root := newStore(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--status", "all"}, `unknown status "all" (want: open, in_progress, blocked, deferred, closed)`},
		{[]string{"--type", "story"}, `unknown type "story" (want: `},
		{[]string{"--status", ""}, "--status needs a value"},
		{[]string{"--type", ""}, "--type needs a value"},
		{[]string{"--label", ""}, "--label needs a value"},
		{[]string{"--parent", ""}, "--parent needs a value"},
		{[]string{"--parent", "demo-aaaaaa,demo-bbbbbb"}, "--parent takes one issue ID"},
		{[]string{"--parent", "demo-aaaaaa", "--parent", "demo-bbbbbb"}, "--parent takes one issue ID"},
	} {
		stdout, stderr, code := run(t, append([]string{"--dir", root, "list"}, tc.args...)...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("list %q: exit %d, stdout %q, stderr %q; want %q", tc.args, code, stdout, stderr, tc.want)
		}
	}
}

func TestFieldFlagNames_AreEngineFields(t *testing.T) {
	for _, name := range fieldFlagNames {
		if !slices.Contains(tasks.QueryFields(), name) {
			t.Errorf("field flag --%s names no field of the query engine (want one of %v)", name, tasks.QueryFields())
		}
	}
}
