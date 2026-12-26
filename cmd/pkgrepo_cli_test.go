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

//go:build integration && unix

package cmd_test

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// packageRepoWithFakeGit is a `package repo` command without a terminal, as an
// agent runs it, with a shell script in the place of git.
func packageRepoWithFakeGit(t *testing.T, home, script string, args ...string) *exec.Cmd {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(taskmgrBin(t), append([]string{"package", "repo"}, args...)...)
	cmd.Env = append(os.Environ(), "TASKMGR_HOME="+home, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

func TestL4_PackageRepoAdd_Terminated_EndsGitAndItsChild(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			fifo := filepath.Join(t.TempDir(), "held-open")
			if err := syscall.Mkfifo(fifo, 0o600); err != nil {
				t.Fatal(err)
			}
			add := packageRepoWithFakeGit(t, t.TempDir(), "exec >'"+fifo+"'; sleep 30 & wait", "add", "https://host/pkgs.git")
			if err := add.Start(); err != nil {
				t.Fatal(err)
			}
			// Opening waits for git to open the other end, and reading waits for git
			// and its child to end.
			held, err := os.Open(fifo)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = held.Close() }()

			start := time.Now()
			if err := add.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadAll(held); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(start); took > 20*time.Second {
				t.Errorf("the child of git ran on for %v after taskmgr was told to end", took)
			}
			err = add.Wait()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != sig {
				t.Errorf("taskmgr ended with %v, want it ended by the signal", err)
			}
		})
	}
}

func TestL4_PackageRepoUpdate_GitLeavesAProcessBehind_Succeeds(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "packages", "pkgs"), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, err := packageRepoWithFakeGit(t, home, `[ "$1" = pull ] && sleep 30 & exit 0`, "update").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Updated pkgs") {
		t.Errorf("repo update: %v, %q; want the pull to succeed", err, out)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("the update took %v: it waited for the process git left behind", took)
	}
}
