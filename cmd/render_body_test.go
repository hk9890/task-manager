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

// In-process tests for the `show` body-truncation boundary.
//
// The tests land on showBodyLimit itself, because the comparison can drift either
// way: one step tighter and a body of exactly the limit gains a notice telling the reader
// that complete output is incomplete; one step looser and an over-limit body
// prints in full.
package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
)

// showBody creates an issue with the given body and returns what `show` printed.
func showBody(t *testing.T, root, body string) string {
	t.Helper()
	out, stderr, code := run(t, "--dir", root, "--json", "create", "--title", "boundary", "--description", body)
	if code != 0 {
		t.Fatalf("create: exit %d, stderr %s", code, stderr)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil {
		t.Fatalf("parse create JSON: %v", err)
	}

	human, stderr, code := run(t, "--dir", root, "show", created.ID)
	if code != 0 {
		t.Fatalf("show: exit %d, stderr %s", code, stderr)
	}
	return human
}

// TestShow_BodyExactlyAtTheLimitIsNotTruncated pins the boundary from below.
func TestShow_BodyExactlyAtTheLimitIsNotTruncated(t *testing.T) {
	atTerminal(t)
	root := newStore(t)
	// No leading or trailing space, so nothing trims the length out from under
	// the assertion.
	body := strings.Repeat("a", showBodyLimit)

	human := showBody(t, root, body)
	if strings.Contains(human, "body is") {
		t.Errorf("a body of exactly %d bytes got a truncation notice:\n%s", showBodyLimit, human)
	}
	if !strings.Contains(human, body) {
		t.Errorf("a body of exactly %d bytes was not printed in full", showBodyLimit)
	}
}

// TestShow_BodyOneByteOverTheLimitIsTruncated pins it from above.
func TestShow_BodyOneByteOverTheLimitIsTruncated(t *testing.T) {
	atTerminal(t)
	root := newStore(t)
	body := strings.Repeat("a", showBodyLimit+1)

	human := showBody(t, root, body)
	if !strings.Contains(human, "body is") {
		t.Errorf("a body of %d bytes got no truncation notice:\n%s", showBodyLimit+1, human)
	}
	if strings.Contains(human, body) {
		t.Errorf("a body of %d bytes was printed in full despite the notice", showBodyLimit+1)
	}
}

func TestShow_OverflowedBodyAtATerminal_NoticeNamesTheContentFile(t *testing.T) {
	atTerminal(t)
	human := showBody(t, newStore(t), strings.Repeat("a", tasks.MaxInlineBody+1))
	if !strings.Contains(human, "full content in content/tst-") {
		t.Errorf("the notice does not name the content file:\n%.300s", human[max(0, len(human)-300):])
	}
}

// A coding agent can run its commands in a pseudo-terminal.
func TestShow_LongBody_IsCompleteForAPipeAndForAnAgent(t *testing.T) {
	body := strings.Repeat("a", showBodyLimit+1)
	for name, reader := range map[string]func(*testing.T){
		"pipe": func(t *testing.T) {
			atTerminal(t)
			notAtTerminal(t)
		},
		"agent at a terminal": func(t *testing.T) {
			atTerminal(t)
			t.Setenv(codingAgents[0].marker, "1")
		},
	} {
		t.Run(name, func(t *testing.T) {
			reader(t)
			human := showBody(t, newStore(t), body)
			if !strings.Contains(human, body) || strings.Contains(human, "body is") {
				t.Errorf("the body is not complete: got %d bytes for a body of %d", len(human), len(body))
			}
		})
	}
}
