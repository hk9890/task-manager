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

// L4 test for the single-writer invariant across processes.
//
// ARCHITECTURE-SPEC §7 states that concurrent writers serialize on a store-wide
// advisory flock, and that this is "the precondition for validation and
// atomicity". Every other test of that invariant runs goroutines inside one
// process — but one process per invocation is the only shape the CLI actually
// produces, and flock is per-process, so the in-process tests cannot prove it.
// This file is the one that contends the lock from separate OS processes.
package cmd_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestL4_ConcurrentProcesses_NoLostUpdate has several taskmgr processes add
// labels to one issue at the same time. Every label must survive.
//
// `update --add-label` is a read-modify-write of the whole issue file: the
// process reads the issue, appends to its label set, and writes the file back.
// Two processes that overlap without the flock both read the same starting
// state and the second write erases the first one's label — the classic lost
// update. Serializing on the store lock is what makes the operation safe, and
// this is the only test that puts two real processes on either side of it.
func TestL4_ConcurrentProcesses_NoLostUpdate(t *testing.T) {
	root := initStore(t, "cxp")
	bin := taskmgrBin(t)
	issueID := mkIssue(t, root, "contended issue")

	const (
		writers         = 4
		labelsPerWriter = 12
		wantLabels      = writers * labelsPerWriter
	)

	// Each writer runs its updates back to back, so the processes keep
	// overlapping for the whole test instead of colliding once at startup: a
	// single round of concurrent spawns is dominated by process startup and
	// would pass even with no lock at all.
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make(chan error, writers)

	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			for j := 0; j < labelsPerWriter; j++ {
				label := fmt.Sprintf("w%d:l%d", i, j)
				cmd := exec.Command(bin, "--dir", root, "update", issueID, "--add-label", label)
				var out strings.Builder
				cmd.Stdout = &out
				cmd.Stderr = &out
				if err := cmd.Run(); err != nil {
					results <- fmt.Errorf("writer %d label %s: %w\noutput: %s", i, label, err, out.String())
					return
				}
			}
		}(i)
	}

	close(start)
	wg.Wait()
	close(results)

	for err := range results {
		if err != nil {
			t.Errorf("concurrent update: %v", err)
		}
	}

	out, stderr, code := taskmgr(t, root, "--json", "show", issueID)
	out = firstShown(out)
	if code != 0 {
		t.Fatalf("show failed (exit %d): %s", code, stderr)
	}
	var got struct {
		Labels []string `json:"labels"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("parse show JSON: %v\noutput: %s", err, out)
	}

	seen := make(map[string]bool, len(got.Labels))
	for _, l := range got.Labels {
		seen[l] = true
	}
	if len(seen) != wantLabels {
		t.Errorf("issue carries %d labels, want %d — a concurrent write was lost", len(seen), wantLabels)
	}
}

// slowCreate starts a create whose pre-hook holds the write lock until the
// returned release runs, and returns once the hook runs. wait returns what the
// create printed.
func slowCreate(t *testing.T, root string) (release func(), wait func() string) {
	t.Helper()
	started, end := filepath.Join(root, "started"), filepath.Join(root, "end")
	cmd := exec.Command(taskmgrBin(t), "--dir", root, "create", "--title", "slow")
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitForFile(t, started)
	release = func() {
		if err := os.WriteFile(end, nil, 0o644); err != nil {
			t.Error(err)
		}
	}
	return release, func() string { _ = cmd.Wait(); return out.String() }
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	for range 500 {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s did not appear", path)
}

// slowHook makes the create titled "slow" wait for the file end in the project.
const slowHook = `hooks:
  - id: slow
    event: pre-create
    when: 'text ~ "slow"'
    run: ["sh", "-c", "touch started; while [ ! -e end ]; do sleep 0.02; done"]
`

func initStoreWithSlowHook(t *testing.T) string {
	t.Helper()
	root := initStoreWithPackage(t, "cxp", slowHook)
	if _, stderr, code := taskmgr(t, root, "config", "set", "hook_timeout", "30s"); code != 0 {
		t.Fatalf("config set: %s", stderr)
	}
	return root
}

// `git clean -fd` deletes .lock, an untracked file, while a writer holds it.
func TestL4_LockFileDeletedWhileHeld_TheNextWriterStillWaits(t *testing.T) {
	root := initStoreWithSlowHook(t)
	release, wait := slowCreate(t, root)
	if err := os.Remove(filepath.Join(root, ".tasks", ".lock")); err != nil {
		t.Fatal(err)
	}
	second := make(chan string, 1)
	go func() {
		out, _ := exec.Command(taskmgrBin(t), "--dir", root, "create", "--title", "second").CombinedOutput()
		second <- string(out)
	}()
	select {
	case out := <-second:
		t.Errorf("the second writer did not wait: %s", out)
	case <-time.After(500 * time.Millisecond):
	}
	release()
	if out := wait(); !strings.Contains(out, "Created") {
		t.Errorf("first create: %s", out)
	}
	if t.Failed() {
		return
	}
	if out := <-second; !strings.Contains(out, "Created") {
		t.Errorf("second create: %s", out)
	}
}

// A write that waits behind a move holds the path of a directory that is gone.
func TestL4_StoreMovedDuringTheWait_TheWriteSaysSo(t *testing.T) {
	root := initStoreWithSlowHook(t)
	t.Setenv("TASKMGR_HOME", t.TempDir())
	release, wait := slowCreate(t, root)
	run := func(args ...string) <-chan string {
		done := make(chan string, 1)
		go func() {
			out, _ := exec.Command(taskmgrBin(t), append([]string{"--dir", root}, args...)...).CombinedOutput()
			done <- string(out)
		}()
		// Long enough to reach the lock, so that the two queue in this order.
		time.Sleep(300 * time.Millisecond)
		return done
	}
	moved := run("store", "move", "--central", "--to", "demo")
	late := run("create", "--title", "late")
	release()
	if out := wait(); !strings.Contains(out, "Created") {
		t.Errorf("first create: %s", out)
	}
	if out := <-moved; !strings.Contains(out, "Moved store") {
		t.Errorf("store move: %s", out)
	}
	// flock promises no order: the late create may also get the lock first.
	if out := <-late; !strings.Contains(out, "store was moved") && !strings.Contains(out, "Created") {
		t.Errorf("late create: %s; want it filed, or the move named", out)
	}
}
