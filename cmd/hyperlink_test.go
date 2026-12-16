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

// L4, in-process: at a terminal, the human output writes each issue id of a
// central store as an OSC 8 hyperlink to its issue link; everywhere else it
// writes the bare id (CLI-SPEC "Terminal links").
package cmd

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// osc8 is the hyperlink the human output writes for id in store, spelled out
// here rather than built by the code under test.
func osc8(store, id string) string {
	return "\x1b]8;;taskmgr://" + store + "/issue/" + id + "\x1b\\" + id + "\x1b]8;;\x1b\\"
}

var osc8Open = regexp.MustCompile("\x1b\\]8;;[^\x1b]*\x1b\\\\")

// stripLinks removes every OSC 8 sequence and keeps the text it wraps: what a
// terminal shows.
func stripLinks(s string) string { return osc8Open.ReplaceAllString(s, "") }

// atTerminal makes stdout count as a terminal for the rest of the test, with
// no opt-out and no agent marker set.
func atTerminal(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows gets no terminal links")
	}
	for _, a := range codingAgents {
		t.Setenv(a.marker, "")
	}
	prev := isTerminal
	isTerminal = func(io.Writer) bool { return true }
	t.Cleanup(func() { isTerminal = prev })
	t.Setenv("NO_COLOR", "")
	t.Setenv("TASKMGR_NO_LINKS", "")
	t.Setenv("TERM", "xterm-256color")
}

// notAtTerminal restores the real check, which a test buffer fails.
func notAtTerminal(t *testing.T) {
	t.Helper()
	prev := isTerminal
	isTerminal = terminalFile
	t.Cleanup(func() { isTerminal = prev })
}

func TestHyperlinksWanted_DecidesFromTerminalPlatformAndEnv(t *testing.T) {
	for _, c := range []struct {
		name     string
		terminal bool
		goos     string
		env      map[string]string
		want     bool
	}{
		{"a terminal", true, "linux", nil, true},
		{"not a terminal", false, "linux", nil, false},
		{"NO_COLOR set", true, "linux", map[string]string{"NO_COLOR": "1"}, false},
		{"NO_COLOR set to anything", true, "linux", map[string]string{"NO_COLOR": "false"}, false},
		{"TASKMGR_NO_LINKS set", true, "linux", map[string]string{"TASKMGR_NO_LINKS": "1"}, false},
		{"TASKMGR_NO_LINKS=0 reads as unset", true, "linux", map[string]string{"TASKMGR_NO_LINKS": "0"}, true},
		{"TASKMGR_NO_LINKS=false reads as unset", true, "linux", map[string]string{"TASKMGR_NO_LINKS": "false"}, true},
		{"TERM=dumb", true, "darwin", map[string]string{"TERM": "dumb"}, false},
		{"Windows", true, "windows", map[string]string{"WT_SESSION": "abc"}, false},
		{"a coding agent", true, "linux", map[string]string{"CLAUDECODE": "1"}, false},
		{"a coding agent with detection off", true, "linux", map[string]string{"AGENT_CONTEXT_OUT": "x", "TASKMGR_NO_AGENT": "1"}, false},
		{"an agent marker set to 0", true, "linux", map[string]string{"CLAUDECODE": "0"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			getenv := func(k string) string { return c.env[k] }
			if got := hyperlinksWanted(c.terminal, c.goos, getenv); got != c.want {
				t.Errorf("hyperlinksWanted = %v, want %v", got, c.want)
			}
		})
	}
}

func TestTerminalFile_IsFalseForAPipeAndAFile(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for name, wr := range map[string]io.Writer{"pipe": w, "file": f, "buffer": &strings.Builder{}} {
		if terminalFile(wr) {
			t.Errorf("%s counts as a terminal", name)
		}
	}
}

// Every read command: the links change nothing a terminal shows, the table
// columns included, and every issue id is a link. The imported id is shorter
// than the generated ones, so a link that tabwriter counted would shift the
// columns.
func TestTerminalLinks_ReadCommandsLinkEveryIssueID(t *testing.T) {
	root := newCentralStore(t, "links")
	epic := createIssue(t, root, "--type", "epic")
	child := createIssue(t, root, "--parent", epic)
	blocker := createIssue(t, root)
	if _, errOut, code := run(t, "--dir", root, "dep", "add", child, blocker); code != 0 {
		t.Fatalf("dep add: exit %d, stderr %q", code, errOut)
	}
	if _, errOut, code := run(t, "--dir", root, "rel", "add", child, epic); code != 0 {
		t.Fatalf("rel add: exit %d, stderr %q", code, errOut)
	}
	short := "tst-x1"
	envelope := filepath.Join(t.TempDir(), "envelope.json")
	if err := os.WriteFile(envelope, []byte(`{"id":"`+short+`","title":"short id","status":"open","created_at":"2025-01-01T00:00:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := run(t, "--dir", root, "import", "--file", envelope); code != 0 {
		t.Fatalf("import: exit %d, stderr %q", code, errOut)
	}

	for _, c := range []struct {
		args []string
		ids  []string
	}{
		{[]string{"list"}, []string{epic, child, blocker, short}},
		{[]string{"ready"}, []string{epic, blocker, short}},
		{[]string{"search", "provenance"}, []string{epic, child, blocker}},
		{[]string{"show", child}, []string{child, epic, blocker}},
		{[]string{"show", epic}, []string{epic, child}},
		{[]string{"show", blocker}, []string{blocker, child}},
		{[]string{"tree"}, []string{epic, child, blocker, short}},
		{[]string{"blocked"}, []string{child, blocker}},
	} {
		name := strings.Join(c.args, " ")
		args := append([]string{"--dir", root}, c.args...)
		notAtTerminal(t)
		plain, errOut, code := run(t, args...)
		if code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", name, code, errOut)
		}
		if strings.Contains(plain, "\x1b") {
			t.Errorf("%s: escape bytes without a terminal:\n%q", name, plain)
		}
		atTerminal(t)
		linked, _, _ := run(t, args...)
		if got := stripLinks(linked); got != plain {
			t.Errorf("%s: the terminal shows other text with links:\n%s\nwant:\n%s", name, got, plain)
		}
		for _, id := range c.ids {
			if !strings.Contains(linked, osc8("links", id)) {
				t.Errorf("%s: no link for %s in:\n%q", name, id, linked)
			}
		}
	}
}

// What a write prints names the issue ids as links, and a comment id stays
// plain: it is no issue.
func TestTerminalLinks_WritesLinkTheIssueIDs(t *testing.T) {
	root := newCentralStore(t, "links")
	a := createIssue(t, root)
	b := createIssue(t, root)
	commentOut, _, _ := run(t, "--dir", root, "--json", "comment", "add", a, "first")
	var comment struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(commentOut), &comment); err != nil {
		t.Fatalf("parse comment add output: %v\n%s", err, commentOut)
	}
	commentID := comment.ID
	atTerminal(t)
	A, B := osc8("links", a), osc8("links", b)

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"update", a, "--priority", "1"}, "Updated " + A + "\n"},
		{[]string{"close", a}, "Closed " + A + "\n"},
		{[]string{"reopen", a}, "Reopened " + A + "\n"},
		{[]string{"dep", "add", a, b}, A + " now blocked by " + B + "\n"},
		{[]string{"dep", "rm", a, b}, A + " no longer blocked by " + B + "\n"},
		{[]string{"rel", "add", a, b}, A + " related to " + B + "\n"},
		{[]string{"rel", "rm", a, b}, A + " no longer related to " + B + "\n"},
		{[]string{"comment", "rm", a, commentID}, "Deleted comment " + commentID + " from " + A + "\n"},
	} {
		out, errOut, code := run(t, append([]string{"--dir", root}, c.args...)...)
		if code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", strings.Join(c.args, " "), code, errOut)
		}
		if out != c.want {
			t.Errorf("%s:\n got %q\nwant %q", strings.Join(c.args, " "), out, c.want)
		}
	}

	out, _, _ := run(t, "--dir", root, "comment", "add", a, "second")
	if !strings.HasPrefix(out, "Commented on "+A+" (comment ") || strings.Count(out, "\x1b]8;;taskmgr") != 1 {
		t.Errorf("comment add: %q", out)
	}
	second := strings.TrimSuffix(strings.TrimPrefix(out, "Commented on "+A+" (comment "), ")\n")
	out, _, _ = run(t, "--dir", root, "comment", "edit", a, second, "third")
	if !strings.HasPrefix(out, "Edited comment "+second+" on "+A+" (new revision ") || strings.Count(out, "\x1b]8;;taskmgr") != 1 {
		t.Errorf("comment edit: %q", out)
	}

	out, _, _ = run(t, "--dir", root, "create", "--title", "linked")
	if !regexp.MustCompile("^Created \x1b\\]8;;taskmgr://links/issue/(tst-[0-9a-z]+)\x1b\\\\tst-[0-9a-z]+\x1b\\]8;;\x1b\\\\\n$").MatchString(out) {
		t.Errorf("create: %q", out)
	}
	out, _, _ = run(t, "--dir", root, "create", "--from", writeSetFile(t, "- ref: r1\n  title: from a file\n"))
	if !strings.HasPrefix(out, "Created \x1b]8;;taskmgr://links/issue/") || !strings.HasSuffix(out, "\x1b]8;;\x1b\\  (r1)\n") {
		t.Errorf("create --from: %q", out)
	}
	envelope := filepath.Join(t.TempDir(), "envelope.json")
	if err := os.WriteFile(envelope, []byte(`{"id":"tst-imp1","title":"imported","status":"open","created_at":"2025-01-01T00:00:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, _ = run(t, "--dir", root, "import", "--file", envelope); out != "Imported "+osc8("links", "tst-imp1")+"\n" {
		t.Errorf("import: %q", out)
	}
}

// At a terminal, the output a program or Mermaid reads stays plain, and so does
// a store with no registry name to link to.
func TestTerminalLinks_PlainWhereNoLinkBelongs(t *testing.T) {
	central := newCentralStore(t, "links")
	a := createIssue(t, central)
	local := newStore(t)
	l := createIssue(t, local)
	atTerminal(t)

	for _, args := range [][]string{
		{"--dir", central, "--json", "list"},
		{"--dir", central, "--json", "show", a},
		{"--dir", central, "tree", "--format", "mermaid"},
		{"--dir", local, "list"},
		{"--dir", local, "show", l},
		{"--dir", local, "update", l, "--priority", "1"},
	} {
		out, errOut, code := run(t, args...)
		if code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", strings.Join(args, " "), code, errOut)
		}
		if strings.Contains(out, "\x1b") {
			t.Errorf("%s: escape bytes in %q", strings.Join(args, " "), out)
		}
	}
}

// The opt-outs reach a real run through the environment.
func TestTerminalLinks_OptOutsTurnThemOff(t *testing.T) {
	root := newCentralStore(t, "links")
	createIssue(t, root)
	for _, env := range [][2]string{{"NO_COLOR", "1"}, {"TASKMGR_NO_LINKS", "1"}, {"TERM", "dumb"}, {"CLAUDECODE", "1"}} {
		atTerminal(t)
		t.Setenv(env[0], env[1])
		out, _, code := run(t, "--dir", root, "list")
		if code != 0 || strings.Contains(out, "\x1b") {
			t.Errorf("%s=%s: exit %d, output %q", env[0], env[1], code, out)
		}
	}
}
