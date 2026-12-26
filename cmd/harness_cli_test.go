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

// harness_cli_test.go — the shared L4 harness: the binary builder, the process
// driver, and the store fixtures every cmd/*_cli_test.go file uses.
//
// These used to live in comment_cli_test.go, a file about the comment commands,
// which is why four of them ended up written twice under different names: nobody
// looking for a fixture found the existing one. Add new shared helpers here.
package cmd_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hk9890/task-manager/sdk/tasks"
)

// ── driving the binary ───────────────────────────────────────────────────────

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

// taskmgr runs the taskmgr binary (built from this module) with the given
// arguments against storeDir. It returns stdout, stderr, and the exit code.
func taskmgr(t *testing.T, storeDir string, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	bin := taskmgrBin(t)
	cmd := exec.Command(bin, append([]string{"--dir", storeDir}, args...)...)
	var outBuf, errBuf strings.Builder
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
	}
	return outBuf.String(), errBuf.String(), exitCode
}

// taskmgrBin returns the path to the taskmgr binary, building it once per test
// run. The binary is in the directory that TestMain makes for this run, so it
// survives individual test teardowns.
var (
	_taskmgrBinPath string
	_taskmgrBinErr  error
	_taskmgrBinOnce sync.Once
)

func taskmgrBin(t *testing.T) string {
	t.Helper()
	_taskmgrBinOnce.Do(func() {
		// Not in a shared place: another worktree's run would replace the binary.
		bin := filepath.Join(os.Getenv("TASKMGR_TEST_BIN_DIR"), "taskmgr")
		out, err := exec.Command("go", "build", "-o", bin,
			"github.com/hk9890/task-manager/cmd/taskmgr").CombinedOutput()
		if err != nil {
			_taskmgrBinErr = fmt.Errorf("go build failed: %v\n%s", err, out)
			return
		}
		_taskmgrBinPath = bin
	})
	if _taskmgrBinErr != nil {
		t.Fatalf("failed to build taskmgr: %v", _taskmgrBinErr)
	}
	return _taskmgrBinPath
}

// taskmgrCentral runs the binary from working dir with TASKMGR_HOME set, so the
// per-user central root is an isolated temp dir (no real ~/.taskmgr touched).
func taskmgrCentral(t *testing.T, workDir, home string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	return taskmgrCentralEnv(t, workDir, home, nil, args...)
}

// taskmgrCentralEnv is taskmgrCentral with extra environment entries appended
// after TASKMGR_HOME, for tests that need to set a variable themselves.
func taskmgrCentralEnv(t *testing.T, workDir, home string, extraEnv []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	return taskmgrCentralIn(t, "", workDir, home, extraEnv, args...)
}

// taskmgrCentralCwd runs the binary with its process working directory set to
// cwd and --dir passed verbatim, so a test can exercise a *relative* --dir.
func taskmgrCentralCwd(t *testing.T, cwd, home, dirFlag string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	return taskmgrCentralIn(t, cwd, dirFlag, home, nil, args...)
}

// taskmgrCentralIn is the shared core: cwd (empty → inherit), the --dir value,
// an isolated TASKMGR_HOME, and any extra environment.
func taskmgrCentralIn(t *testing.T, cwd, dirFlag, home string, extraEnv []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	bin := taskmgrBin(t)
	cmd := exec.Command(bin, append([]string{"--dir", dirFlag}, args...)...)
	cmd.Dir = cwd
	cmd.Env = append(append(os.Environ(), "TASKMGR_HOME="+home), extraEnv...)
	var o, e strings.Builder
	cmd.Stdout = &o
	cmd.Stderr = &e
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	return o.String(), e.String(), code
}

type whereJSON struct {
	Kind        string `json:"kind"`
	Store       string `json:"store"`
	StorePath   string `json:"store_path"`
	ProjectPath string `json:"project_path"`
}

type storeListJSON struct {
	ProjectPath string `json:"project_path"`
	Store       string `json:"store"`
	StorePath   string `json:"store_path"`
	Health      string `json:"health"`
	Detail      string `json:"detail"`
}

// ── store fixtures ───────────────────────────────────────────────────────────

// initStore creates a temp directory with an empty store using prefix, and
// returns the project root.
func initStore(t *testing.T, prefix string) string {
	t.Helper()
	root := t.TempDir()
	if _, err := tasks.Init(root, prefix); err != nil {
		t.Fatalf("Init: %v", err)
	}
	return root
}

// newTestStoreDir creates a temp store holding a single open issue, and returns
// (root, issueID).
func newTestStoreDir(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	s := initStoreAt(t, root, "tst")
	iss, err := unwrap(s.Create(tasks.CreateInput{Title: "cli test issue"}))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return root, iss.ID
}

// newStoreWithOpenAndClosed creates a temp store holding one open and one closed
// issue, and returns (root, openID, closedID).
func newStoreWithOpenAndClosed(t *testing.T, prefix string) (root, openID, closedID string) {
	t.Helper()
	root = t.TempDir()
	s := initStoreAt(t, root, prefix)
	open, err := unwrap(s.Create(tasks.CreateInput{Title: "active task"}))
	if err != nil {
		t.Fatalf("Create open: %v", err)
	}
	closed, err := unwrap(s.Create(tasks.CreateInput{Title: "done task"}))
	if err != nil {
		t.Fatalf("Create to-close: %v", err)
	}
	if _, err := s.Close(closed.ID, "done"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return root, open.ID, closed.ID
}

// initStoreAt initialises a store at root with a deterministic clock. It is the
// shared body of the fixtures above; tests that only need a path call initStore.
func initStoreAt(t *testing.T, root, prefix string) *tasks.Store {
	t.Helper()
	s, err := tasks.Init(root, prefix, tasks.WithClock(newTestClock(defaultFixtureStart).Now))
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	return s
}

// defaultFixtureStart is the instant every CLI fixture store starts its clock
// at, unless a test needs its own.
var defaultFixtureStart = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// testClock is the deterministic clock a fixture store is built with. Now
// advances one second per call so ordering is visible. A store may be used
// concurrently, so the clock is too.
type testClock struct {
	mu sync.Mutex
	at time.Time
}

func newTestClock(start time.Time) *testClock {
	return &testClock{at: start}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(time.Second)
	return c.at
}

// initStoreWithPackage creates a store, writes a package holding the given
// manifest hooks inside it, and points the store's `use:` list at that package —
// the shape a repository ships (HOOK-SPEC §3.6).
func initStoreWithPackage(t *testing.T, prefix, hooksYAML string) string {
	t.Helper()
	root := t.TempDir()
	if _, err := tasks.Init(root, prefix); err != nil {
		t.Fatalf("Init: %v", err)
	}
	pkg := filepath.Join(root, ".tasks", "packages", "test")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatalf("mkdir package: %v", err)
	}
	manifest := "version: 1\n" + hooksYAML
	if err := os.WriteFile(filepath.Join(pkg, tasks.PackageManifestName), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	cfg := filepath.Join(root, ".tasks", "config.yaml")
	body := fmt.Sprintf("prefix: %s\nuse:\n    - path: packages/test\n", prefix)
	if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return root
}

// ── helpers ──────────────────────────────────────────────────────────────────

// mkIssue creates an issue through the CLI and returns its ID.
func mkIssue(t *testing.T, root, title string) string {
	t.Helper()
	out, errs, code := taskmgr(t, root, "create", "--title", title, "--json")
	if code != 0 {
		t.Fatalf("create exit=%d stderr=%q", code, errs)
	}
	var res struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.ID == "" {
		t.Fatalf("bad create json %q: %v", out, err)
	}
	return res.ID
}

// writeTempFile writes content to a file named name in a fresh temp directory
// and returns its path. Used for the --description-file / --body-file flags.
func writeTempFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return p
}

// unwrap adapts the (*MutationResult, error) returned by the SDK's gated
// mutation methods back to (*Issue, error) for L4 CLI tests that seed fixtures
// via the SDK and only need the resulting issue.
func unwrap(r *tasks.MutationResult, err error) (*tasks.Issue, error) {
	if err != nil {
		return nil, err
	}
	return r.Issue, nil
}

// mapKeys returns the keys of a map for error messages.
func mapKeys[V any](m map[string]V) []string {
	return slices.Collect(maps.Keys(m))
}
