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

// autosync_test.go — L4 in-process: the background sync a command starts
// after `sync init`, and the stale warning (CLI-SPEC §2.5). startSync is
// replaced, so no process is spawned, and the clock is pinned at testNow;
// what the SDK decides is its own L2's.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

var testNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

// syncedHome points TASKMGR_HOME at a home set up for sync, with config added
// to its config.yaml, and pins the clock at testNow. A zero lastSync records
// no successful sync. It counts the background syncs started instead of
// spawning them.
func syncedHome(t *testing.T, lastSync time.Time, config string) (starts *int) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "stores", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	state := "remote: /remote.git\nbranch: machine/testbox\n"
	if !lastSync.IsZero() {
		state += "last_sync: " + lastSync.UTC().Format(time.RFC3339) + "\n"
	}
	writeTestFile(t, filepath.Join(home, ".publish.state"), state)
	writeTestFile(t, filepath.Join(home, "config.yaml"), "version: 1\nmachine_id: testbox\n"+config)
	pinClock(t, testNow)
	starts = new(int)
	replaceStartSync(t, func() error { *starts++; return nil })
	return starts
}

func pinClock(t *testing.T, at time.Time) {
	t.Helper()
	prev := clock
	clock = func() time.Time { return at }
	t.Cleanup(func() { clock = prev })
}

func replaceStartSync(t *testing.T, start func() error) {
	t.Helper()
	prev := startSync
	startSync = start
	t.Cleanup(func() { startSync = prev })
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAutoSync_Due_StartsOnceAndWarnsOnStderrOnly(t *testing.T) {
	starts := syncedHome(t, testNow.Add(-72*time.Hour), "")

	stdout, stderr, code := run(t, "config", "keys", "--json")
	if code != 0 || *starts != 1 {
		t.Fatalf("exit %d with %d syncs started, want 0 and 1", code, *starts)
	}
	if !json.Valid([]byte(stdout)) {
		t.Errorf("stdout is not JSON with the warning on: %q", stdout)
	}
	if want := "taskmgr: warning: the last sync of the central stores was 3 days ago, more than sync_warn_after 24h; a sync has started in the background\n"; stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}

	_, stderr, _ = run(t, "config", "keys")
	if *starts != 1 {
		t.Errorf("second command started another sync: %d in all", *starts)
	}
	if want := "taskmgr: warning: the last sync of the central stores was 3 days ago, more than sync_warn_after 24h; run 'taskmgr sync' to see why\n"; stderr != want {
		t.Errorf("second stderr = %q, want %q", stderr, want)
	}
}

func TestAutoSync_BeforeSyncInit_StartsNothingWritesNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TASKMGR_HOME", home)
	replaceStartSync(t, func() error { t.Error("a sync started before sync init"); return nil })

	if _, stderr, _ := run(t, "config", "keys"); stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Errorf("the check wrote %d entries into the home", len(entries))
	}
}

func TestAutoSync_IntervalBoundary(t *testing.T) {
	starts := syncedHome(t, testNow.Add(-2*time.Hour+time.Second), "")
	if run(t, "config", "keys"); *starts != 0 {
		t.Fatalf("a second before sync_interval: %d started, want 0", *starts)
	}
	pinClock(t, testNow.Add(time.Second))
	if run(t, "config", "keys"); *starts != 1 {
		t.Errorf("at sync_interval: %d started, want 1", *starts)
	}
}

func TestAutoSync_ConfiguredInterval_StartsEarlier(t *testing.T) {
	starts := syncedHome(t, testNow.Add(-30*time.Minute), "sync_interval: 30m\n")

	if _, stderr, _ := run(t, "config", "keys"); *starts != 1 || stderr != "" {
		t.Errorf("sync_interval 30m, 30m after the last sync: starts, stderr = %d, %q, want 1 and nothing", *starts, stderr)
	}
}

func TestAutoSync_BothKeysZero_NoStartNoWarning(t *testing.T) {
	starts := syncedHome(t, testNow.Add(-1000*time.Hour), "sync_interval: \"0\"\nsync_warn_after: \"0\"\n")

	if _, stderr, _ := run(t, "config", "keys"); *starts != 0 || stderr != "" {
		t.Errorf("starts, stderr = %d, %q, want 0 and nothing", *starts, stderr)
	}
}

func TestAutoSync_NeverSynced_SaysSo(t *testing.T) {
	syncedHome(t, time.Time{}, "")

	_, stderr, _ := run(t, "config", "keys")
	if want := "taskmgr: warning: no successful sync of the central stores is recorded for this machine ID; a sync has started in the background\n"; stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

func TestAutoSync_LastSyncAfterNow_StartsAndSaysSo(t *testing.T) {
	starts := syncedHome(t, testNow.Add(time.Hour), "")

	_, stderr, _ := run(t, "config", "keys")
	if want := "taskmgr: warning: the last sync of the central stores is recorded after the current time; a sync has started in the background\n"; *starts != 1 || stderr != want {
		t.Errorf("starts, stderr = %d, %q, want 1, %q", *starts, stderr, want)
	}
}

func TestAutoSync_CommandsThatDoNotCheck(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"version"},
		{"help"},
		{"help", "list"},
		{"completion", "bash"},
		{"__complete", "li"},
		{"list", "--help"},
		{"config"},
		{"comment"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			starts := syncedHome(t, testNow.Add(-72*time.Hour), "")
			var stdout, stderr strings.Builder
			Run(args, &stdout, &stderr)
			if *starts != 0 || strings.Contains(stderr.String(), "warning") {
				t.Errorf("starts, stderr = %d, %q, want 0 and no warning", *starts, stderr.String())
			}
		})
	}
	for _, c := range []*cobra.Command{syncCmd, syncInitCmd} {
		if autoSyncs(c) {
			t.Errorf("%s checks for a sync", c.CommandPath())
		}
	}
}

func TestAutoSync_CommentWithAnID_ChecksAsCommentListDoes(t *testing.T) {
	root := newStore(t)
	id := createIssue(t, root)
	for _, args := range [][]string{{"comment", "list", id}, {"comment", id}} {
		starts := syncedHome(t, testNow.Add(-72*time.Hour), "")
		if _, stderr, code := run(t, append([]string{"--dir", root}, args...)...); code != 0 || *starts != 1 || !strings.Contains(stderr, "warning") {
			t.Errorf("%v: exit, starts, stderr = %d, %d, %q, want 0, 1 and the warning", args, code, *starts, stderr)
		}
	}
}

// A command a hook runs writes to the hook's stderr, which the engine shows as
// the hook's message, and a pre-hook holds the store lock.
func TestAutoSync_InsideAHook_NoCheck(t *testing.T) {
	starts := syncedHome(t, testNow.Add(-72*time.Hour), "")
	t.Setenv("TASKMGR_HOOK_EVENT", "pre-close")

	if _, stderr, _ := run(t, "config", "keys"); *starts != 0 || stderr != "" {
		t.Errorf("starts, stderr = %d, %q, want 0 and nothing", *starts, stderr)
	}
}

// A command that fails still checks, and its own error comes first.
func TestAutoSync_FailedCommand_WarnsAfterItsError(t *testing.T) {
	starts := syncedHome(t, testNow.Add(-72*time.Hour), "")

	_, stderr, code := run(t, "config", "get", "no_such_key", "--global")
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if code != 1 || *starts != 1 || len(lines) != 2 || !strings.HasPrefix(lines[0], "taskmgr: ") ||
		!strings.HasPrefix(lines[1], "taskmgr: warning: the last sync") {
		t.Errorf("exit, starts, stderr = %d, %d, %q, want 1, 1, the error, then the warning", code, *starts, stderr)
	}
}

// The last line of a misuse is the error, for a caller that keeps only the tail.
func TestAutoSync_Misuse_WarnsBeforeTheHelpBlock(t *testing.T) {
	for _, args := range [][]string{
		{"list", "--nosuch"},
		{"create"},
	} {
		starts := syncedHome(t, testNow.Add(-72*time.Hour), "")

		_, stderr, code := run(t, args...)
		lines := strings.Split(strings.TrimSpace(stderr), "\n")
		if last := lines[len(lines)-1]; code != 1 || *starts != 1 || !strings.HasPrefix(lines[0], "taskmgr: warning: the last sync") ||
			!strings.HasSuffix(last, "for the full help.") || strings.Count(stderr, "warning") != 1 {
			t.Errorf("%v: exit, starts, stderr = %d, %d, %q, want 1, 1, one warning, then the help block", args, code, *starts, stderr)
		}
	}
}

func TestAutoSync_StartFails_WarnsAndTheCommandSucceeds(t *testing.T) {
	syncedHome(t, testNow.Add(-3*time.Hour), "")
	replaceStartSync(t, func() error { return errors.New("no such file") })

	_, stderr, code := run(t, "config", "keys")
	if want := "taskmgr: warning: background sync did not start: no such file\n"; code != 0 || stderr != want {
		t.Errorf("exit, stderr = %d, %q, want 0, %q", code, stderr, want)
	}
}

func TestAutoSync_CheckFails_WarnsAndTheCommandSucceeds(t *testing.T) {
	syncedHome(t, testNow, "sync_interval: often\n")

	_, stderr, code := run(t, "config", "keys")
	if code != 0 || !strings.HasPrefix(stderr, "taskmgr: warning: background sync: ") || !strings.Contains(stderr, "sync_interval") {
		t.Errorf("exit, stderr = %d, %q, want 0 and one warning naming sync_interval", code, stderr)
	}
}

func TestAge_DaysThenHoursAndMinutesThenSeconds(t *testing.T) {
	for d, want := range map[time.Duration]string{
		77 * time.Hour:                        "3 days",
		48 * time.Hour:                        "2 days",
		48*time.Hour - 10*time.Second:         "48h",
		90*time.Minute + 20*time.Second:       "1h30m",
		time.Minute:                           "1m",
		time.Minute - 300*time.Millisecond:    "1m",
		12*time.Second + 400*time.Millisecond: "12s",
	} {
		if got := age(d); got != want {
			t.Errorf("age(%s) = %q, want %q", d, got, want)
		}
	}
}

func TestShortDuration_DropsTheZeroTail(t *testing.T) {
	for d, want := range map[time.Duration]string{
		24 * time.Hour:               "24h",
		90 * time.Minute:             "1h30m",
		30 * time.Minute:             "30m",
		10 * time.Second:             "10s",
		26*time.Hour + 5*time.Minute: "26h5m",
		2*time.Hour + 30*time.Second: "2h0m30s",
	} {
		if got := shortDuration(d); got != want {
			t.Errorf("shortDuration(%s) = %q, want %q", d, got, want)
		}
	}
}
