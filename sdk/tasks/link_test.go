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

package tasks_test

import (
	"errors"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
)

// L1: the link grammar of CLI-SPEC "Links", with no store at all.

func TestParseLink_ReadsAnIssueLink(t *testing.T) {
	want := tasks.Link{Store: "task-manager", Kind: tasks.LinkIssue, ID: "taskmana-4x2kd4"}
	for _, s := range []string{
		"taskmgr://task-manager/issue/taskmana-4x2kd4",
		"TASKMGR://task-manager/issue/taskmana-4x2kd4",  // a launcher may upper-case the scheme
		"taskmgr://task-manager/issue/taskmana-4x2kd4/", // or add a trailing slash
	} {
		got, err := tasks.ParseLink(s)
		if err != nil {
			t.Errorf("ParseLink(%q): %v", s, err)
			continue
		}
		if got != want {
			t.Errorf("ParseLink(%q) = %+v, want %+v", s, got, want)
		}
	}
}

func TestLink_StringRoundTrips(t *testing.T) {
	l := tasks.Link{Store: "My.Store_1", Kind: tasks.LinkIssue, ID: "abc-y9gcem"}
	if got := l.String(); got != "taskmgr://My.Store_1/issue/abc-y9gcem" {
		t.Fatalf("String() = %q", got)
	}
	back, err := tasks.ParseLink(l.String())
	if err != nil || back != l {
		t.Errorf("ParseLink(String()) = %+v, %v; want %+v", back, err, l)
	}
}

func TestParseLink_RefusesWhatIsNotAnIssueLink(t *testing.T) {
	for _, s := range []string{
		"",
		"abc-y9gcem",
		"taskmgr:abc-y9gcem",
		"taskmgr://",
		"taskmgr://abc-y9gcem",                      // the old form without a store
		"taskmgr://store/abc-y9gcem",                // no kind
		"taskmgr://store/issue/",                    // no id
		"taskmgr://store/issue/abc-y9gcem/extra",    // a segment too many
		"taskmgr://store/issue/abc-y9gcem?x=1",      // an issue link takes no query
		"taskmgr://store/query?q=status%3Dopen",     // a kind this version does not know
		"taskmgr://store/Issue/abc-y9gcem",          // kinds match exactly
		"taskmgr://-store/issue/abc-y9gcem",         // an invalid store name
		"taskmgr://store/issue/ABC-Y9GCEM",          // an invalid issue ID
		"taskmgr://store/issue/abc-y9gcem%2F..%2Fx", // no percent-decoding
	} {
		if l, err := tasks.ParseLink(s); !errors.Is(err, tasks.ErrInvalidLink) {
			t.Errorf("ParseLink(%q) = %+v, %v; want ErrInvalidLink", s, l, err)
		}
	}
}
