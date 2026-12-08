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
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hk9890/task-manager/sdk/tasks"
)

// startSync starts `taskmgr sync` and does not wait for it. An in-process test
// replaces it to count the starts instead of spawning.
var startSync = startSyncProcess

// autoSync runs the check after the command ran. Nothing it finds fails the
// command: a check or a start that fails is one warning line on stderr.
func autoSync(ran *cobra.Command) {
	if !autoSyncs(ran) {
		return
	}
	check, err := tasks.CheckPublish()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "taskmgr: warning: background sync: %v\n", err)
		return
	}
	if check.Stale {
		_, _ = fmt.Fprintln(stderr, staleWarning(check, time.Now()))
	}
	if check.Start {
		if err := startSync(); err != nil {
			_, _ = fmt.Fprintf(stderr, "taskmgr: warning: background sync did not start: %v\n", err)
		}
	}
}

// autoSyncs reports whether the command that ran checks for a sync: every one
// but sync and sync init themselves, which publish or set up, and help,
// completion and version, which touch no data. A nil command is a failure
// before cobra found one.
func autoSyncs(ran *cobra.Command) bool {
	if ran == nil || ran == rootCmd {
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

// staleWarning is the line printed while the mirror is stale.
func staleWarning(check tasks.PublishCheck, now time.Time) string {
	const advice = "; run 'taskmgr sync' to see why"
	if check.LastSync.IsZero() {
		return "taskmgr: warning: no sync of the central stores has succeeded on this machine yet" + advice
	}
	return fmt.Sprintf("taskmgr: warning: the last sync of the central stores was %s ago, more than sync_warn_after %s%s",
		age(now.Sub(check.LastSync)), shortDuration(check.WarnAfter), advice)
}

// age words how long ago something was: whole days from two days on, hours
// and minutes from a minute on, else seconds.
func age(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d/(24*time.Hour)))
	case d >= time.Minute:
		return shortDuration(d.Round(time.Minute))
	default:
		return d.Round(time.Second).String()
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
// this process exits. A failure is not seen here: the stale warning reports
// it, and a `taskmgr sync` by hand shows the reason.
func startSyncProcess() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	c := exec.Command(self, "sync")
	detach(c)
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}
