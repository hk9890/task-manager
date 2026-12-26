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

// autosync.go — after a command, starting `taskmgr sync` in the background
// when one is due, and warning when the mirror is stale (CLI-SPEC §2.5,
// decision 0013). What is due, and the record that one process of a burst
// starts it, are the SDK's (tasks.CheckPublish); this file starts the process
// and words the warning.
package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hk9890/task-manager/sdk/tasks"
)

// startSync starts `taskmgr sync` and does not wait for it. An in-process test
// replaces it to count the starts instead of spawning.
var startSync = startSyncProcess

// clock is the time the check runs at, given to tasks.CheckPublish and used
// for the age the warning states. A test pins it.
var clock = time.Now

// autoSync runs the check after the command ran. Nothing it finds fails the
// command: a check or a start that fails is one warning line on stderr. A
// check that fails after it found the mirror stale still says so.
func autoSync(ran *cobra.Command) {
	if !autoSyncs(ran) {
		return
	}
	now := clock()
	check, err := tasks.CheckPublish(tasks.WithClock(func() time.Time { return now }))
	if check.Stale {
		_, _ = fmt.Fprintln(stderr, staleWarning(check, now))
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "taskmgr: warning: background sync: %v\n", err)
	}
	if check.Start {
		if err := startSync(); err != nil {
			_, _ = fmt.Fprintf(stderr, "taskmgr: warning: background sync did not start: %v\n", err)
		}
	}
}

// autoSyncs reports whether the command that ran checks for a sync: every one
// but sync and sync init themselves, which publish or set up, and help, a
// command group or the bare taskmgr, which only print help (a group's run is
// installUsageErrors' dispatcher; comment also reads the issue it is given),
// completion and version, which touch no data. A command a hook runs does not
// check either: the hook's stderr is its message, and a pre-hook runs under the
// store lock. A nil command is a failure before cobra found one.
func autoSyncs(ran *cobra.Command) bool {
	if ran == nil || getenv("TASKMGR_HOOK_EVENT") != "" {
		return false
	}
	readsAnIssue := ran == commentCmd && ran.Flags().NArg() > 0
	if ran.HasAvailableSubCommands() && !readsAnIssue {
		return false
	}
	if f := ran.Flags().Lookup("help"); f != nil && f.Changed {
		return false
	}
	for c := ran; c != nil; c = c.Parent() {
		switch c.Name() {
		case syncCmd.Name(), "help", "completion", versionCmd.Name(),
			cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
			if c.Parent() == rootCmd {
				return false
			}
		}
	}
	return true
}

// staleWarning is the line printed while the mirror is stale. When this check
// has just started a sync, a `taskmgr sync` by hand would be refused while it
// runs, so the line says it started instead.
func staleWarning(check tasks.PublishCheck, now time.Time) string {
	advice := "; run 'taskmgr sync' to see why"
	if check.Start {
		advice = "; a sync has started in the background"
	}
	switch {
	case check.LastSync.IsZero():
		return "taskmgr: warning: no successful sync of the central stores is recorded for this machine ID" + advice
	case check.LastSync.After(now):
		return "taskmgr: warning: the last sync of the central stores is recorded after the current time" + advice
	}
	return fmt.Sprintf("taskmgr: warning: the last sync of the central stores was %s ago, more than sync_warn_after %s%s",
		age(now.Sub(check.LastSync)), shortDuration(check.WarnAfter), advice)
}

// age words how long ago something was, to the second: whole days from two
// days on, hours and minutes from a minute on, else seconds.
func age(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d/(24*time.Hour)))
	case d >= time.Minute:
		return shortDuration(d.Round(time.Minute))
	default:
		return d.String()
	}
}

// shortDuration is d.String() without its zero tail: 24h, not 24h0m0s.
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// startSyncProcess starts this binary as `taskmgr sync` in a session of its
// own, with no terminal and its output discarded, and lets it run on after
// this process exits. git, ssh and the Git Credential Manager are kept from
// opening a dialog nobody asked for (git runs SSH_ASKPASS too, for HTTPS): a push that needs a passphrase fails instead, the
// stale warning reports it, and a `taskmgr sync` by hand, at a terminal, shows
// what it needs.
func startSyncProcess() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	c := exec.Command(self, "sync")
	env := slices.DeleteFunc(environ(), func(kv string) bool { return strings.HasPrefix(kv, "SSH_ASKPASS=") })
	c.Env = append(env, "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never")
	detach(c)
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}
