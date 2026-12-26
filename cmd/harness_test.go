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

package cmd

// harness_test.go — the shared in-process harness: the Run driver and the
// fixtures that more than one untagged cmd/ test file uses. Add new shared
// helpers here; a forked test takes its own from harness_cli_test.go. Never
// call t.Parallel in a test that uses run: Run drives package-level state.

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hk9890/task-manager/sdk/tasks"
)

// ── driving Run ──────────────────────────────────────────────────────────────

// run invokes the CLI in-process and returns stdout, stderr and the exit code.
// A successful invocation is also held to the commands catalog: what it printed
// as JSON must be the type the catalog describes for that command.
func run(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	printedType = nil
	code = Run(args, &outBuf, &errBuf)
	if code == 0 {
		assertPrintsDeclaredType(t, args, outBuf.Bytes())
	}
	return outBuf.String(), errBuf.String(), code
}

func mustRun(t *testing.T, args ...string) string {
	t.Helper()
	out, errOut, code := run(t, args...)
	if code != 0 {
		t.Fatalf("%v: exit %d, stderr %q", args, code, errOut)
	}
	return out
}

// ── store fixtures ───────────────────────────────────────────────────────────

// isolatedHome points TASKMGR_HOME at an empty temp dir for one test, so a
// --global write lands there instead of in the binary-wide home TestMain set.
func isolatedHome(t *testing.T) {
	t.Helper()
	t.Setenv("TASKMGR_HOME", t.TempDir())
}

// newStore initialises a store in a temp dir and returns its root.
func newStore(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if _, err := tasks.Init(root, "tst"); err != nil {
		t.Fatalf("Init: %v", err)
	}
	return root
}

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

// treeStore builds the store every tree test reads:
//
//	tst-0001  epic   P0  Export "v2"
//	  tst-0002  task  P1  Define schema
//	  tst-0003  task  P2  Wire up export     blocked by tst-0002 and tst-0004
//	tst-0004  task   P3  Outside blocker
//
// Priorities are distinct so the work order, and with it the output, is fixed.
func treeStore(t *testing.T) (string, *tasks.Store) {
	t.Helper()
	root := t.TempDir()
	s, err := tasks.Init(root, "tst")
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	prio := func(p int) *int { return &p }
	for _, in := range []tasks.CreateInput{
		{ID: "tst-0001", Title: `Export "v2"`, Type: tasks.TypeEpic, Priority: prio(0)},
		{ID: "tst-0002", Title: "Define schema", Priority: prio(1), Parent: "tst-0001"},
		{ID: "tst-0004", Title: "Outside blocker", Priority: prio(3)},
		{ID: "tst-0003", Title: "Wire up export", Priority: prio(2), Parent: "tst-0001", BlockedBy: []string{"tst-0002", "tst-0004"}},
	} {
		if _, err := s.Create(in); err != nil {
			t.Fatalf("Create %s: %v", in.ID, err)
		}
	}
	return root, s
}

// storeDataDir is the directory a store's own config.yaml and packages live in.
func storeDataDir(root string) string { return filepath.Join(root, ".tasks") }

// ── creating and reading issues ──────────────────────────────────────────────

// createIssue runs `create` and returns the new ID.
func createIssue(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, errOut, code := run(t, append([]string{"--dir", root, "--json", "create", "--title", "provenance"}, args...)...)
	if code != 0 {
		t.Fatalf("create: exit %d, stderr %q", code, errOut)
	}
	var dto struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatalf("parse create output: %v\n%s", err, out)
	}
	return dto.ID
}

// showInto runs `show --json` on one issue and decodes its object into v.
func showInto(t *testing.T, root, id string, v any) {
	t.Helper()
	out, errOut, code := run(t, "--dir", root, "--json", "show", id)
	if code != 0 {
		t.Fatalf("show %s: exit %d, stderr %q", id, code, errOut)
	}
	if err := json.Unmarshal([]byte(firstShown(out)), v); err != nil {
		t.Fatalf("parse show output: %v\n%s", err, out)
	}
}

// showJSON returns every key `show --json` prints for an issue.
func showJSON(t *testing.T, root, id string) map[string]any {
	t.Helper()
	var dto map[string]any
	showInto(t, root, id, &dto)
	return dto
}

type shownIssue struct {
	Title       string   `json:"title"`
	Type        string   `json:"type"`
	Priority    int      `json:"priority"`
	Parent      string   `json:"parent"`
	BlockedBy   []string `json:"blocked_by"`
	Related     []string `json:"related"`
	Labels      []string `json:"labels"`
	Description string   `json:"description"`
	Agent       string   `json:"agent"`
	Session     string   `json:"session"`
}

func showIssue(t *testing.T, root, id string) shownIssue {
	t.Helper()
	var iss shownIssue
	showInto(t, root, id, &iss)
	return iss
}

// firstShown returns the first element of the array `show --json` prints, as
// JSON, for the many tests that show one issue to read its fields. Anything that
// is not such an array comes back unchanged, so the caller's own parse reports it.
func firstShown(out string) string {
	var shown []json.RawMessage
	if json.Unmarshal([]byte(out), &shown) != nil || len(shown) == 0 {
		return out
	}
	return string(shown[0])
}

// listIDs runs a --json list-shaped command and returns the ids it printed.
func listIDs(t *testing.T, args ...string) string {
	t.Helper()
	out, errOut, code := run(t, append([]string{"--json"}, args...)...)
	if code != 0 {
		t.Fatalf("%s: exit %d, stderr %q", strings.Join(args, " "), code, errOut)
	}
	return strings.Join(issueIDsFromJSON(t, out), " ")
}

// issueIDsFromJSON returns the ids of a JSON array of issues.
func issueIDsFromJSON(t *testing.T, output string) []string {
	t.Helper()
	var issues []issueDTO
	if err := json.Unmarshal([]byte(output), &issues); err != nil {
		t.Fatalf("parse JSON array: %v\n%s", err, output)
	}
	ids := make([]string, len(issues))
	for i, iss := range issues {
		ids[i] = iss.ID
	}
	return ids
}

func openIssueCount(t *testing.T, root string) int {
	t.Helper()
	out, _, code := run(t, "--dir", root, "--json", "list", "--all")
	if code != 0 {
		t.Fatalf("list: exit %d", code)
	}
	var issues []json.RawMessage
	if err := json.Unmarshal([]byte(out), &issues); err != nil {
		t.Fatalf("parse: %v\n%s", err, out)
	}
	return len(issues)
}

func link(store, id string) string { return "taskmgr://" + store + "/issue/" + id }

// ── hook packages and git repositories ───────────────────────────────────────

// writeCmdPackage writes a package directory under dir and returns its path.
// hooksYAML is the manifest body below `version: 1`.
func writeCmdPackage(t *testing.T, dir, name, hooksYAML string) string {
	t.Helper()
	return writeCmdPackageAt(t, filepath.Join(dir, "packages", name), hooksYAML)
}

// writeCmdHomePackage writes a package into an installed repository under a
// taskmgr home — <home>/packages/<repo>/<name>, which is where a `name:` entry
// resolves (HOOK-SPEC §3.5).
func writeCmdHomePackage(t *testing.T, home, repo, name, hooksYAML string) string {
	t.Helper()
	return writeCmdPackageAt(t, filepath.Join(home, "packages", repo, name), hooksYAML)
}

func writeCmdPackageAt(t *testing.T, pkg, hooksYAML string) string {
	t.Helper()
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatalf("mkdir package: %v", err)
	}
	body := "version: 1\n" + hooksYAML
	if err := os.WriteFile(filepath.Join(pkg, "taskmgr-package.yaml"), []byte(body), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	return pkg
}

// originRepo builds a git repository whose top-level directories are packages,
// and returns a URL for it. Each package gets one pre-create hook.
func originRepo(t *testing.T, packages ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range packages {
		writeCmdPackageAt(t, filepath.Join(dir, name), `hooks:
  - id: gate
    event: pre-create
    run: ["/bin/true"]
`)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("packages\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "--quiet", "-b", "main")
	git(t, dir, "add", "-A")
	git(t, dir, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "--quiet", "-m", "packages")
	return dir
}

// git runs git in dir, fails the test on a non-zero exit, and returns the
// trimmed output.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// ── helpers ──────────────────────────────────────────────────────────────────

// tempFile writes content to a new temp file and returns its path.
func tempFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
